package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestResolveColor(t *testing.T) {
	env := func(vars map[string]string) func(string) string {
		return func(k string) string { return vars[k] }
	}
	defer func(v bool) { noColor = v }(noColor)

	cases := []struct {
		name     string
		flag     bool
		vars     map[string]string
		terminal bool
		want     bool // noColor
	}{
		{"terminal", false, nil, true, false},
		{"piped", false, nil, false, true},
		{"flag", true, nil, true, true},
		{"NO_COLOR", false, map[string]string{"NO_COLOR": "1"}, true, true},
		{"empty NO_COLOR", false, map[string]string{"NO_COLOR": ""}, true, false},
		{"FORCE_COLOR piped", false, map[string]string{"FORCE_COLOR": "1"}, false, false},
		{"NO_COLOR beats FORCE_COLOR", false, map[string]string{"NO_COLOR": "1", "FORCE_COLOR": "1"}, true, true},
		{"flag beats FORCE_COLOR", true, map[string]string{"FORCE_COLOR": "1"}, true, true},
	}
	for _, c := range cases {
		noColor = c.flag
		assert.Equal(t, c.want, resolveColor(env(c.vars), c.terminal), c.name)
	}
}
