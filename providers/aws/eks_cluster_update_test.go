package aws

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/eks/types"
	"github.com/stretchr/testify/assert"
)

func TestClusterLogging(t *testing.T) {
	l := clusterLogging([]string{"audit", "api"})
	assert.Len(t, l.ClusterLogging, 2)
	assert.Equal(t, []types.LogType{types.LogTypeApi, types.LogTypeAudit}, l.ClusterLogging[0].Types)
	assert.True(t, *l.ClusterLogging[0].Enabled)
	assert.Len(t, l.ClusterLogging[1].Types, 3)
	assert.False(t, *l.ClusterLogging[1].Enabled)

	off := clusterLogging(nil)
	assert.Len(t, off.ClusterLogging, 1)
	assert.False(t, *off.ClusterLogging[0].Enabled)
}

func TestEKSClusterNetworkChanges(t *testing.T) {
	base := `{"vpc_config":{"subnet_ids":["a"],"security_group_ids":["s"],"endpoint_public_access":true}}`
	assert.Empty(t, eksClusterNetworkChanges([]byte(base), []byte(`{"vpc_config":{"subnet_ids":["a"],"security_group_ids":["s"],"endpoint_private_access":true}}`)))
	assert.Equal(t, []string{"vpc_config"}, eksClusterNetworkChanges([]byte(base), []byte(`{"vpc_config":{"subnet_ids":["b"],"security_group_ids":["s"]}}`)))
}
