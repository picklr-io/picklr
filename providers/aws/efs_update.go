package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/efs"
	"github.com/aws/aws-sdk-go-v2/service/efs/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// fileSystemAvailableTimeout bounds the wait for a new file system to become
// available before its lifecycle policies are set.
const fileSystemAvailableTimeout = 5 * time.Minute

// lifecyclePolicies returns the configured lifecycle policies, one per
// transition, as PutLifecycleConfiguration takes them.
func (c FileSystemConfig) lifecyclePolicies() []types.LifecyclePolicy {
	var policies []types.LifecyclePolicy
	if c.TransitionToIA != "" {
		policies = append(policies, types.LifecyclePolicy{TransitionToIA: types.TransitionToIARules(c.TransitionToIA)})
	}
	if c.TransitionToArchive != "" {
		policies = append(policies, types.LifecyclePolicy{TransitionToArchive: types.TransitionToArchiveRules(c.TransitionToArchive)})
	}
	if c.TransitionToPrimaryStorageClass != "" {
		policies = append(policies, types.LifecyclePolicy{
			TransitionToPrimaryStorageClass: types.TransitionToPrimaryStorageClassRules(c.TransitionToPrimaryStorageClass),
		})
	}
	return policies
}

// putLifecyclePolicies replaces a file system's lifecycle policies, waiting
// for a new file system to become available first. No policies removes them.
func (p *Provider) putLifecyclePolicies(ctx context.Context, id string, policies []types.LifecyclePolicy) error {
	deadline := time.Now().Add(fileSystemAvailableTimeout)
	for {
		out, err := p.efsClient.DescribeFileSystems(ctx, &efs.DescribeFileSystemsInput{FileSystemId: &id})
		if err != nil {
			return fmt.Errorf("failed to describe file system: %w", err)
		}
		if len(out.FileSystems) == 0 || out.FileSystems[0].LifeCycleState != types.LifeCycleStateCreating {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("file system %s is still creating after %s", id, fileSystemAvailableTimeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	if policies == nil {
		policies = []types.LifecyclePolicy{}
	}
	_, err := p.efsClient.PutLifecycleConfiguration(ctx, &efs.PutLifecycleConfigurationInput{
		FileSystemId: &id, LifecyclePolicies: policies,
	})
	if err != nil {
		return fmt.Errorf("failed to set lifecycle policies: %w", err)
	}
	return nil
}

// updateFileSystem changes a file system's lifecycle policies, keeping its
// data and mount targets. Tags change through the file system's tagger (see
// withTags).
func (p *Provider) updateFileSystem(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired FileSystemConfig
	var state FileSystemState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if err := p.putLifecyclePolicies(ctx, state.ID, desired.lifecyclePolicies()); err != nil {
		return nil, err
	}
	return unchanged(req)
}

// readFileSystemInputs reads a file system's live lifecycle policies.
func readFileSystemInputs(p *Provider, ctx context.Context, id string, _, _ map[string]any) (map[string]any, error) {
	out, err := p.efsClient.DescribeLifecycleConfiguration(ctx, &efs.DescribeLifecycleConfigurationInput{FileSystemId: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{
		"transition_to_ia":                    nil,
		"transition_to_archive":               nil,
		"transition_to_primary_storage_class": nil,
	}
	for _, policy := range out.LifecyclePolicies {
		if v := string(policy.TransitionToIA); v != "" {
			live["transition_to_ia"] = v
		}
		if v := string(policy.TransitionToArchive); v != "" {
			live["transition_to_archive"] = v
		}
		if v := string(policy.TransitionToPrimaryStorageClass); v != "" {
			live["transition_to_primary_storage_class"] = v
		}
	}
	return live, nil
}
