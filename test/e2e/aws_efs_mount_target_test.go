package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// efsMountTargetConfig is an EFS file system with a mount target: %[1]s is
// the emulator endpoint and %[2]s the mount target's security groups.
const efsMountTargetConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/EFS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "main"; cidrBlock = "10.0.0.0/16" }
  }
  subnets {
    new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.1.0/24" }
  }
  securityGroups {
    for (g in List("nfs", "admin")) {
      new EC2.SecurityGroup { name = g; description = g; vpcId = "ptr://aws:EC2.Vpc/main/id" }
    }
  }
  fileSystems {
    new EFS.FileSystem { name = "shared"; creationToken = "shared" }
  }
  mountTargets {
    new EFS.MountTarget {
      name = "a"
      fileSystemId = "ptr://aws:EFS.FileSystem/shared/id"
      subnetId = "ptr://aws:EC2.Subnet/a/id"
      securityGroups { %[2]s }
    }
  }
}
`

// TestEFSMountTargetSecurityGroups_AWS changes a mount target's security
// groups in place, and checks a change made outside Picklr is drift that
// apply undoes, though the groups are references.
func TestEFSMountTargetSecurityGroups_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	efsClient := efs.NewFromConfig(cfg)
	ec2Client := ec2.NewFromConfig(cfg)
	mountTarget := func() (string, []string) {
		fs, err := efsClient.DescribeFileSystems(ctx, &efs.DescribeFileSystemsInput{CreationToken: aws.String("shared")})
		require.NoError(t, err)
		require.Len(t, fs.FileSystems, 1)
		mts, err := efsClient.DescribeMountTargets(ctx, &efs.DescribeMountTargetsInput{FileSystemId: fs.FileSystems[0].FileSystemId})
		require.NoError(t, err)
		require.Len(t, mts.MountTargets, 1)
		id := aws.ToString(mts.MountTargets[0].MountTargetId)
		sgs, err := efsClient.DescribeMountTargetSecurityGroups(ctx, &efs.DescribeMountTargetSecurityGroupsInput{MountTargetId: aws.String(id)})
		require.NoError(t, err)
		return id, sgs.SecurityGroups
	}
	group := func(name string) string {
		out, err := ec2Client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{Filters: []ec2types.Filter{{Name: aws.String("group-name"), Values: []string{name}}}})
		require.NoError(t, err)
		require.Len(t, out.SecurityGroups, 1)
		return aws.ToString(out.SecurityGroups[0].GroupId)
	}
	const nfs, admin = `"ptr://aws:EC2.SecurityGroup/nfs/id"`, `"ptr://aws:EC2.SecurityGroup/admin/id"`

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(efsMountTargetConfig, endpoint, nfs))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id, sgs := mountTarget()
	assert.Equal(t, []string{group("nfs")}, sgs)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Another group updates the mount target in place.
	writeConfig(t, dir, fmt.Sprintf(efsMountTargetConfig, endpoint, nfs+"; "+admin))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EFS.MountTarget.a will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	gotID, sgs := mountTarget()
	assert.Equal(t, id, gotID, "same mount target")
	assert.ElementsMatch(t, []string{group("nfs"), group("admin")}, sgs)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A change made outside Picklr is drift, and apply restores it.
	_, err = efsClient.ModifyMountTargetSecurityGroups(ctx, &efs.ModifyMountTargetSecurityGroupsInput{MountTargetId: aws.String(id), SecurityGroups: []string{group("admin")}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EFS.MountTarget.a: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, sgs = mountTarget()
	assert.ElementsMatch(t, []string{group("nfs"), group("admin")}, sgs)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
