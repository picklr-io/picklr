package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// liveAddress reads an Elastic IP; nil when it has been released.
func (p *Provider) liveAddress(ctx context.Context, allocationID string) (*types.Address, error) {
	out, err := p.ec2Client.DescribeAddresses(ctx, &ec2.DescribeAddressesInput{AllocationIds: []string{allocationID}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Addresses) == 0 {
		return nil, nil
	}
	return &out.Addresses[0], nil
}

// associateAddress points an Elastic IP at the configured instance or
// network interface, moving it from wherever it is (AllowReassociation),
// or disassociates it when neither is set.
func (p *Provider) associateAddress(ctx context.Context, allocationID string, c ElasticIPConfig) error {
	if c.InstanceID == "" && c.NetworkInterfaceID == "" {
		live, err := p.liveAddress(ctx, allocationID)
		if err != nil {
			return fmt.Errorf("failed to read address: %w", err)
		}
		if live == nil || live.AssociationId == nil {
			return nil
		}
		if _, err := p.ec2Client.DisassociateAddress(ctx, &ec2.DisassociateAddressInput{AssociationId: live.AssociationId}); err != nil {
			return fmt.Errorf("failed to disassociate address: %w", err)
		}
		return nil
	}
	input := &ec2.AssociateAddressInput{AllocationId: aws.String(allocationID), AllowReassociation: aws.Bool(true)}
	if c.InstanceID != "" {
		input.InstanceId = aws.String(c.InstanceID)
	} else {
		input.NetworkInterfaceId = aws.String(c.NetworkInterfaceID)
	}
	if _, err := p.ec2Client.AssociateAddress(ctx, input); err != nil {
		return fmt.Errorf("failed to associate address: %w", err)
	}
	return nil
}

// updateElasticIP moves an Elastic IP to its new instance or network
// interface (or disassociates it), keeping the address. Tags change
// through the EC2 tag updater. State records the applied association.
func (p *Provider) updateElasticIP(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ElasticIPConfig
	var state ElasticIPState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if err := p.associateAddress(ctx, state.AllocationID, desired); err != nil {
		return nil, err
	}
	state.InstanceID, state.NetworkInterfaceID = desired.InstanceID, desired.NetworkInterfaceID
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readElasticIPInputs reads what an Elastic IP is associated with. The
// configured target (an instance, else a network interface) is compared
// with the applied one in state when it is a reference.
func readElasticIPInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	live, err := p.liveAddress(ctx, id)
	if err != nil || live == nil {
		return nil, err
	}
	key, stateKey, liveID := "instance_id", "instanceId", aws.ToString(live.InstanceId)
	if inputs["instance_id"] == nil && inputs["network_interface_id"] != nil {
		key, stateKey, liveID = "network_interface_id", "networkInterfaceId", aws.ToString(live.NetworkInterfaceId)
	}
	recorded, _ := inputs[key].(string)
	want := recorded
	if hasReference(recorded) {
		want = stateAttrs(state).get(stateKey)
	}
	if liveID == want {
		return map[string]any{}, nil
	}
	if liveID == "" {
		return map[string]any{key: nil}, nil
	}
	return map[string]any{key: liveID}, nil
}
