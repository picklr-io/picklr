package local

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unicode/utf8"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// FileConfig is a local_file's configuration.
type FileConfig struct {
	Path          string `json:"path"`
	Content       string `json:"content"`
	ContentBase64 string `json:"contentBase64"`
	Source        string `json:"source"`
	Mode          int64  `json:"mode"`
	DirectoryMode int64  `json:"directoryMode"`
}

// FileState records what was written.
type FileState struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int    `json:"size"`
	Hashes
}

func (c FileConfig) data() ([]byte, error) {
	if c.ContentBase64 != "" {
		b, err := base64.StdEncoding.DecodeString(c.ContentBase64)
		if err != nil {
			return nil, fmt.Errorf("contentBase64: %w", err)
		}
		return b, nil
	}
	if c.Source != "" {
		b, err := os.ReadFile(c.Source)
		if err != nil {
			return nil, fmt.Errorf("source: %w", err)
		}
		return b, nil
	}
	return []byte(c.Content), nil
}

func (c FileConfig) perm() fs.FileMode {
	if c.Mode == 0 {
		return 0o644
	}
	return fs.FileMode(c.Mode) & fs.ModePerm
}

// sourceChanged reports whether a file copied from `source` would be
// written with other content than state records: the source was edited
// since the last apply.
func sourceChanged(desiredJSON, priorStateJSON []byte) (bool, error) {
	var desired FileConfig
	if err := json.Unmarshal(desiredJSON, &desired); err != nil {
		return false, fmt.Errorf("failed to parse config: %w", err)
	}
	if desired.Source == "" {
		return false, nil
	}
	var prior FileState
	if err := json.Unmarshal(priorStateJSON, &prior); err != nil {
		return false, fmt.Errorf("failed to parse state: %w", err)
	}
	data, err := desired.data()
	if err != nil {
		return false, fmt.Errorf("%s: %w", desired.Path, err)
	}
	return digest(data) != prior.SHA256, nil
}

func (c FileConfig) dirPerm() fs.FileMode {
	if c.DirectoryMode == 0 {
		return 0o755
	}
	return fs.FileMode(c.DirectoryMode) & fs.ModePerm
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func applyFile(req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior FileState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Path != "" {
			if err := os.Remove(prior.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil, fmt.Errorf("removing %s: %w", prior.Path, err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}
	var desired FileConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	data, err := desired.data()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", desired.Path, err)
	}
	if err := writeFile(desired.Path, data, desired.perm(), desired.dirPerm()); err != nil {
		return nil, err
	}
	state, _ := json.Marshal(fileState(desired.Path, data))
	return &pb.ApplyResponse{NewStateJson: state}, nil
}

func fileState(path string, data []byte) FileState {
	return FileState{Path: path, SHA256: digest(data), Size: len(data), Hashes: contentHashes(data)}
}

// writeFile writes data to path atomically (a temporary file renamed over
// it), creating missing directories with dirPerm, and sets its mode.
func writeFile(path string, data []byte, perm, dirPerm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := mkdirAll(dir, dirPerm); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// mkdirAll creates dir and its missing parents with exactly perm (MkdirAll
// alone would apply the umask), leaving existing directories alone.
func mkdirAll(dir string, perm fs.FileMode) error {
	if _, err := os.Stat(dir); err == nil {
		return nil
	}
	if parent := filepath.Dir(dir); parent != dir {
		if err := mkdirAll(parent, perm); err != nil {
			return err
		}
	}
	if err := os.Mkdir(dir, perm); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil
		}
		return err
	}
	return os.Chmod(dir, perm)
}

// readFile reports a deleted file as missing, and a file whose content or
// mode changed as drift: the recorded inputs with the live content and
// mode, so the next plan writes the configured file again.
func readFile(req *pb.ReadRequest) (*pb.ReadResponse, error) {
	unchanged := &pb.ReadResponse{Exists: true, NewStateJson: req.CurrentStateJson}
	var st FileState
	if err := json.Unmarshal(req.CurrentStateJson, &st); err != nil || st.Path == "" {
		return unchanged, nil
	}
	info, err := os.Stat(st.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return &pb.ReadResponse{Exists: false}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", st.Path, err)
	}
	data, err := os.ReadFile(st.Path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", st.Path, err)
	}
	var inputs map[string]any
	if len(req.CurrentInputsJson) == 0 || json.Unmarshal(req.CurrentInputsJson, &inputs) != nil {
		return unchanged, nil
	}
	if digest(data) == st.SHA256 && st.MD5 == "" {
		// Recorded before the content hashes were: add them.
		unchanged.NewStateJson, _ = json.Marshal(fileState(st.Path, data))
	}
	drifted := false
	if digest(data) != st.SHA256 {
		drifted = true
		delete(inputs, "content")
		delete(inputs, "contentBase64")
		if utf8.Valid(data) {
			inputs["content"] = string(data)
		} else {
			inputs["contentBase64"] = base64.StdEncoding.EncodeToString(data)
		}
	}
	if mode, ok := inputs["mode"].(float64); ok && fs.FileMode(mode)&fs.ModePerm != info.Mode().Perm() {
		drifted = true
		inputs["mode"] = int64(info.Mode().Perm())
	}
	if drifted {
		b, err := json.Marshal(inputs)
		if err != nil {
			return nil, err
		}
		unchanged.NewInputsJson = b
	}
	return unchanged, nil
}
