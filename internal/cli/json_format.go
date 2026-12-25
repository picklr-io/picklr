package cli

import (
	"bytes"
	"encoding/json"
)

// jsonFormatVersion is the format_version of every JSON object document the
// CLI prints (and of saved plan files). The major number changes when a
// field is removed or changes meaning; the minor number when fields are
// added. Documented in docs/json-output.md.
const jsonFormatVersion = "1.2"

// marshalVersioned marshals v as indented JSON. An object gets
// format_version as its first field; arrays and other values are left as
// they are.
func marshalVersioned(v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(data) > 0 && data[0] == '{' {
		head := []byte(`{"format_version":"` + jsonFormatVersion + `"`)
		if !bytes.Equal(data, []byte("{}")) {
			head = append(head, ',')
		}
		data = append(head, data[1:]...)
	}
	var out bytes.Buffer
	if err := json.Indent(&out, data, "", "  "); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
