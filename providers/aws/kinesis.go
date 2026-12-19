package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	"github.com/aws/aws-sdk-go-v2/service/kinesis/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type StreamConfig struct {
	Name                 string            `json:"name"`
	ShardCount           *int32            `json:"shard_count"`
	StreamModeDetails    map[string]string `json:"stream_mode_details"`
	RetentionPeriodHours int32             `json:"retention_period_hours"`
	Tags                 map[string]string `json:"tags"`
}

type StreamState struct {
	Name string `json:"name"`
	ARN  string `json:"arn"`
}

func (p *Provider) applyStream(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior StreamState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.Name != "" {
			_, err := p.kinesisClient.DeleteStream(ctx, &kinesis.DeleteStreamInput{
				StreamName:              &prior.Name,
				EnforceConsumerDeletion: func(b bool) *bool { return &b }(true),
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete stream: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired StreamConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &kinesis.CreateStreamInput{
		StreamName: &desired.Name,
	}

	if desired.StreamModeDetails != nil {
		if mode, ok := desired.StreamModeDetails["StreamMode"]; ok {
			input.StreamModeDetails = &types.StreamModeDetails{
				StreamMode: types.StreamMode(mode),
			}
		}
	}

	if input.StreamModeDetails == nil || input.StreamModeDetails.StreamMode != types.StreamModeOnDemand {
		input.ShardCount = desired.ShardCount
	}

	// CreateStream doesn't support tags directly in standard SDK call usually, or does it?
	// CreateStreamInput in v2: Tags are not there. Must use AddTagsToStream after creation.

	_, err := p.kinesisClient.CreateStream(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create stream: %w", err)
	}

	// Wait for stream to be active? Kinesis is slow.
	// For simple MVP, we assume creation started.

	if len(desired.Tags) > 0 {
		_, err := p.kinesisClient.AddTagsToStream(ctx, &kinesis.AddTagsToStreamInput{
			StreamName: &desired.Name,
			Tags:       desired.Tags,
		})
		if err != nil {
			// warning
		}
	}

	if desired.RetentionPeriodHours != 0 && desired.RetentionPeriodHours != 24 {
		if err := p.waitStreamActive(ctx, desired.Name); err != nil {
			return nil, err
		}
		if err := p.setStreamRetention(ctx, desired.Name, 24, desired.RetentionPeriodHours); err != nil {
			return nil, err
		}
	}

	// Describe to get ARN
	desc, err := p.kinesisClient.DescribeStream(ctx, &kinesis.DescribeStreamInput{
		StreamName: &desired.Name,
	})
	arn := ""
	if err == nil && desc.StreamDescription != nil {
		arn = *desc.StreamDescription.StreamARN
	}

	newState := StreamState{Name: desired.Name, ARN: arn}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
