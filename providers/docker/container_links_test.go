package docker

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestContainerLinks(t *testing.T) {
	assert.Nil(t, containerLinks(nil))
	assert.Equal(t, []string{"db-1:database", "web-1:web"}, containerLinks(map[string]string{"web": "web-1", "database": "db-1"}))
	assert.Equal(t, map[string]string{"database": "db-1", "web": "web-1"},
		liveLinks([]string{"/db-1:/app-1/database", "/web-1:/app-1/web", "bad"}))
}
