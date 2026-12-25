package docker

import (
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
