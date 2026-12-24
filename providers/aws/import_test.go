package aws

import (
	"context"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadImportRefusesTypesWithoutIDLookup(t *testing.T) {
	p := &Provider{}
	_, err := p.Read(context.Background(), &pb.ReadRequest{Type: "aws:WAFv2.WebACL", Id: "some-id"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't be imported by ID")

	_, err = p.Read(context.Background(), &pb.ReadRequest{Type: "aws:Nope.Thing", Id: "x"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "can't be imported")

	assert.Equal(t, "name", ImportKey("aws:S3.Bucket"))
	assert.Empty(t, ImportKey("aws:WAFv2.WebACL"))
}
