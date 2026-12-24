package eval

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"testing/fstest"

	"github.com/picklr-io/picklr/pkg/schemas"
)

// PluginSchema returns the Pkl schema provider plugin name serves (its
// GetSchema response). The CLI sets it; while it is nil, plugin schemas
// can't be imported.
var PluginSchema func(name string) (string, error)

// pluginSchemaDir is where plugin schemas appear under the picklr: scheme:
// `import "picklr:/plugins/file.pkl"` is the schema of the file provider's
// plugin.
const pluginSchemaDir = "plugins"

// schemaFS serves the embedded schemas, plus plugins/<name>.pkl from the
// plugin's GetSchema.
type schemaFS struct{}

func (schemaFS) Open(name string) (fs.File, error) {
	dir, file := path.Split(name)
	if dir != pluginSchemaDir+"/" || !strings.HasSuffix(file, ".pkl") {
		return schemas.FS.Open(name)
	}
	provider := strings.TrimSuffix(file, ".pkl")
	if PluginSchema == nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errors.New("provider plugins aren't available here")}
	}
	text, err := PluginSchema(provider)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: err}
	}
	if strings.TrimSpace(text) == "" {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fmt.Errorf("provider plugin %s serves no schema", provider)}
	}
	return fstest.MapFS{name: {Data: []byte(text), Mode: 0o444}}.Open(name)
}
