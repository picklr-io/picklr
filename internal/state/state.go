package state

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
)

// Manager handles reading and writing of state.
type Manager struct {
	path      string
	evaluator *eval.Evaluator
	lockID    string // set while this manager holds the lock
}

func NewManager(path string, evaluator *eval.Evaluator) *Manager {
	return &Manager{
		path:      path,
		evaluator: evaluator,
	}
}

// Read loads the state from the configured path.
// If the state file is encrypted, it is transparently decrypted before loading.
func (m *Manager) Read(ctx context.Context) (*ir.State, error) {
	// If state file doesn't exist, return empty state
	if _, err := os.Stat(m.path); os.IsNotExist(err) {
		return &ir.State{
			Version: 1,
			Serial:  0,
		}, nil
	}

	// Check if file is encrypted and decrypt if needed
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return nil, fmt.Errorf("failed to read state file %s: %w", m.path, err)
	}

	if IsEncrypted(raw) {
		decrypted, err := DecryptState(raw)
		if err != nil {
			return nil, fmt.Errorf("failed to decrypt state: %w", err)
		}
		// The plaintext is evaluated from memory, never written out.
		state, err := m.evaluator.LoadStateText(ctx, string(decrypted))
		if err != nil {
			return nil, fmt.Errorf("failed to load decrypted state: %w", err)
		}
		return state, nil
	}

	state, err := m.evaluator.LoadState(ctx, m.path)
	if err != nil {
		return nil, fmt.Errorf("failed to load state from %s: %w", m.path, err)
	}

	return state, nil
}

// ReadRaw returns the state file as it is, encrypted or not; nil when it
// doesn't exist.
func (m *Manager) ReadRaw(_ context.Context) ([]byte, error) {
	data, err := os.ReadFile(m.path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read state file %s: %w", m.path, err)
	}
	return data, nil
}

// Write saves the state to the configured path.
// If PICKLR_STATE_ENCRYPTION_KEY is set, the file is transparently encrypted.
func (m *Manager) Write(ctx context.Context, state *ir.State) error {
	// Ensure directory exists
	if err := os.MkdirAll(filepath.Dir(m.path), 0755); err != nil {
		return fmt.Errorf("failed to create state directory: %w", err)
	}

	if state.Lineage == "" {
		state.Lineage = NewLineage()
	}

	content := []byte(SerializeState(state))

	// Encrypt if encryption key is configured
	encrypted, err := EncryptState(content)
	if err != nil {
		return fmt.Errorf("failed to encrypt state: %w", err)
	}

	if err := WritePrivateFile(m.path, encrypted); err != nil {
		return fmt.Errorf("failed to write state file %s: %w", m.path, err)
	}

	return nil
}

// StateSchemaURI is the module every serialized state file amends. It resolves
// against the schemas embedded in the picklr binary, so state files can be
// read from any directory.
const StateSchemaURI = "picklr:/State.pkl"

// SerializeState converts a State to its PKL text representation.
// Map keys are written in sorted order so the file diffs cleanly in Git.
func SerializeState(state *ir.State) string {
	var b strings.Builder

	b.WriteString("// Picklr state file - managed by picklr, do not edit by hand\n")
	fmt.Fprintf(&b, "amends %s\n\n", pklString(StateSchemaURI))
	version := state.Version
	if version == 0 {
		version = 1
	}
	fmt.Fprintf(&b, "version = %d\n", version)
	fmt.Fprintf(&b, "serial = %d\n", state.Serial)
	fmt.Fprintf(&b, "lineage = %s\n\n", pklString(state.Lineage))

	if len(state.Outputs) > 0 {
		b.WriteString("outputs {\n")
		writeEntries(&b, state.Outputs, 1)
		b.WriteString("}\n\n")
	} else {
		b.WriteString("outputs {}\n\n")
	}

	if len(state.SensitiveOutputs) > 0 {
		b.WriteString("sensitiveOutputs {\n")
		for _, k := range state.SensitiveOutputs {
			fmt.Fprintf(&b, "  %s\n", pklString(k))
		}
		b.WriteString("}\n\n")
	}

	if len(state.Providers) > 0 {
		b.WriteString("providers {\n")
		writeEntries(&b, state.Providers, 1)
		b.WriteString("}\n\n")
	}

	writeResourceStates(&b, "resources", state.Resources)
	if len(state.Data) > 0 {
		b.WriteString("\n")
		writeResourceStates(&b, "data", state.Data)
	}

	return b.String()
}

// writeResourceStates writes a listing of resource states (resources, or
// data source results) under field.
func writeResourceStates(b *strings.Builder, field string, list []*ir.ResourceState) {
	fmt.Fprintf(b, "%s {\n", field)
	for _, res := range list {
		b.WriteString("  new {\n")
		fmt.Fprintf(b, "    type = %s\n", pklString(res.Type))
		fmt.Fprintf(b, "    name = %s\n", pklString(res.Name))
		fmt.Fprintf(b, "    provider = %s\n", pklString(res.Provider))
		writeDynamic(b, "inputs", res.Inputs, 2)
		hash := res.InputsHash
		if hash == "" {
			hash = HashInputs(res.Inputs)
		}
		fmt.Fprintf(b, "    inputsHash = %s\n", pklString(hash))
		writeDynamic(b, "outputs", res.Outputs, 2)
		if len(res.Dependencies) > 0 {
			b.WriteString("    dependencies {\n")
			for _, d := range res.Dependencies {
				fmt.Fprintf(b, "      %s\n", pklString(d))
			}
			b.WriteString("    }\n")
		}
		if len(res.Sensitive) > 0 {
			b.WriteString("    sensitive {\n")
			for _, k := range res.Sensitive {
				fmt.Fprintf(b, "      %s\n", pklString(k))
			}
			b.WriteString("    }\n")
		}
		if res.PreventDestroy {
			b.WriteString("    preventDestroy = true\n")
		}
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")

}

// NewLineage returns a random v4 UUID identifying a state's lineage.
func NewLineage() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40 // Version 4
	b[8] = (b[8] & 0x3f) | 0x80 // Variant 10
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%12x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// HashInputs returns a stable SHA-256 of a resource's inputs.
func HashInputs(inputs map[string]any) string {
	data, err := json.Marshal(normalize(inputs))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeDynamic(b *strings.Builder, field string, m map[string]any, indentLevel int) {
	indent := strings.Repeat("  ", indentLevel)
	if len(m) == 0 {
		fmt.Fprintf(b, "%s%s {}\n", indent, field)
		return
	}
	fmt.Fprintf(b, "%s%s {\n", indent, field)
	writeEntries(b, m, indentLevel+1)
	fmt.Fprintf(b, "%s}\n", indent)
}

func writeEntries(b *strings.Builder, m map[string]any, indentLevel int) {
	indent := strings.Repeat("  ", indentLevel)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(b, "%s[%s] = %s\n", indent, pklString(k), serializePklValue(m[k], indentLevel))
	}
}

// serializePklValue recursively serializes a Go value to PKL syntax.
func serializePklValue(v any, indentLevel int) string {
	indent := strings.Repeat("  ", indentLevel)

	switch val := v.(type) {
	case nil:
		return "null"
	case string:
		return pklString(val)
	case bool:
		return strconv.FormatBool(val)
	case int:
		return strconv.Itoa(val)
	case int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("%d", val)
	case float32:
		return formatFloat(float64(val))
	case float64:
		return formatFloat(val)
	case map[string]any:
		if len(val) == 0 {
			return "new Mapping {}"
		}
		var b strings.Builder
		b.WriteString("new Mapping {\n")
		writeEntries(&b, val, indentLevel+1)
		b.WriteString(indent + "}")
		return b.String()
	case map[any]any:
		return serializePklValue(normalize(val), indentLevel)
	case []any:
		if len(val) == 0 {
			return "new Listing {}"
		}
		var b strings.Builder
		b.WriteString("new Listing {\n")
		for _, item := range val {
			fmt.Fprintf(&b, "%s  %s\n", indent, serializePklValue(item, indentLevel+1))
		}
		b.WriteString(indent + "}")
		return b.String()
	default:
		// Fall back to the JSON shape of the value (structs, typed slices, ...).
		data, err := json.Marshal(val)
		if err != nil {
			return pklString(fmt.Sprintf("%v", val))
		}
		var generic any
		if err := json.Unmarshal(data, &generic); err != nil {
			return pklString(string(data))
		}
		return serializePklValue(generic, indentLevel)
	}
}

func formatFloat(f float64) string {
	if math.IsNaN(f) {
		return "NaN"
	}
	if math.IsInf(f, 1) {
		return "Infinity"
	}
	if math.IsInf(f, -1) {
		return "-Infinity"
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'g', -1, 64)
}

// pklString renders s as a PKL string literal. PKL escapes differ from Go's
// (e.g. `\u{...}` instead of `\uXXXX`, and `\(` starts interpolation), so
// Go's %q cannot be used.
func pklString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 || r == 0x7f || r == utf8.RuneError {
				fmt.Fprintf(&b, `\u{%x}`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// normalize converts PKL-decoded map[any]any values into JSON-friendly maps.
func normalize(v any) any {
	switch val := v.(type) {
	case map[any]any:
		m := make(map[string]any, len(val))
		for k, item := range val {
			m[fmt.Sprintf("%v", k)] = normalize(item)
		}
		return m
	case map[string]any:
		m := make(map[string]any, len(val))
		for k, item := range val {
			m[k] = normalize(item)
		}
		return m
	case []any:
		out := make([]any, len(val))
		for i, item := range val {
			out[i] = normalize(item)
		}
		return out
	default:
		return val
	}
}
