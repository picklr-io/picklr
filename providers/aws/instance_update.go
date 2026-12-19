package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// instanceResizeTimeout bounds each wait for the instance to stop or start.
const instanceResizeTimeout = 10 * time.Minute

// updateInstanceType changes an instance's type, which AWS only allows while
// it is stopped: a running instance is stopped, resized and started again,
// keeping its ID, volumes and private address. Its tags change through the
// EC2 tag updater (see withTags).
func (p *Provider) updateInstanceType(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired InstanceConfig
	var state InstanceState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if prior.InstanceType == desired.InstanceType {
		return unchanged(req)
	}
	out, err := p.ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{state.ID}})
	if err != nil {
		return nil, fmt.Errorf("failed to describe instance: %w", err)
	}
	if len(out.Reservations) == 0 || len(out.Reservations[0].Instances) == 0 {
		return nil, fmt.Errorf("instance %s not found", state.ID)
	}
	running := out.Reservations[0].Instances[0].State.Name != ec2types.InstanceStateNameStopped
	ids := []string{state.ID}
	if running {
		if _, err := p.ec2Client.StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: ids}); err != nil {
			return nil, fmt.Errorf("failed to stop instance for resize: %w", err)
		}
		if err := ec2.NewInstanceStoppedWaiter(p.ec2Client).Wait(ctx, &ec2.DescribeInstancesInput{InstanceIds: ids}, instanceResizeTimeout); err != nil {
			return nil, fmt.Errorf("failed to wait for instance to stop: %w", err)
		}
	}
	_, err = p.ec2Client.ModifyInstanceAttribute(ctx, &ec2.ModifyInstanceAttributeInput{
		InstanceId:   &state.ID,
		InstanceType: &ec2types.AttributeValue{Value: aws.String(desired.InstanceType)},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to change instance type: %w", err)
	}
	if running {
		if _, err := p.ec2Client.StartInstances(ctx, &ec2.StartInstancesInput{InstanceIds: ids}); err != nil {
			return nil, fmt.Errorf("failed to start resized instance: %w", err)
		}
		if err := ec2.NewInstanceRunningWaiter(p.ec2Client).Wait(ctx, &ec2.DescribeInstancesInput{InstanceIds: ids}, instanceResizeTimeout); err != nil {
			return nil, fmt.Errorf("failed to wait for resized instance: %w", err)
		}
	}
	return unchanged(req)
}

// readInstanceInputs reads an instance's live type.
func readInstanceInputs(p *Provider, ctx context.Context, id string, _, _ map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{id}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Reservations) == 0 || len(out.Reservations[0].Instances) == 0 {
		return nil, nil
	}
	return map[string]any{"instance_type": string(out.Reservations[0].Instances[0].InstanceType)}, nil
}
