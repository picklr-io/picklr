package docker

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRepository(t *testing.T) {
	for in, want := range map[string]string{
		"nginx":                                "nginx",
		"nginx:1.27":                           "nginx",
		"localhost:5000/app:1":                 "localhost:5000/app",
		"localhost:5000/app":                   "localhost:5000/app",
		"registry.example.com/t/app@sha256:ab": "registry.example.com/t/app",
	} {
		assert.Equal(t, want, repository(in), in)
	}
}

func TestScalarMap(t *testing.T) {
	var m scalarMap
	assert.NoError(t, json.Unmarshal([]byte(`{"a":"x","port":32768,"big":1000000,"f":1.5,"on":true,"n":null}`), &m))
	assert.Equal(t, scalarMap{"a": "x", "port": "32768", "big": "1000000", "f": "1.5", "on": "true", "n": ""}, m)
	assert.Error(t, json.Unmarshal([]byte(`{"a":[1]}`), &m))
}
