package aws

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	kinesistypes "github.com/aws/aws-sdk-go-v2/service/kinesis/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// streamUpdateTimeout bounds each wait for a stream to become ACTIVE; Kinesis
// rejects changes while a stream is creating or updating.
const streamUpdateTimeout = 15 * time.Minute

func (p *Provider) waitStreamActive(ctx context.Context, name string) error {
	err := kinesis.NewStreamExistsWaiter(p.kinesisClient).Wait(ctx,
		&kinesis.DescribeStreamInput{StreamName: &name}, streamUpdateTimeout)
	if err != nil {
		return fmt.Errorf("failed to wait for stream %s to become active: %w", name, err)
	}
	return nil
}

// setStreamRetention moves a stream's retention period from one value to
// another; Kinesis has separate calls to increase and decrease it.
func (p *Provider) setStreamRetention(ctx context.Context, name string, from, to int32) error {
	var err error
	switch {
	case to > from:
		_, err = p.kinesisClient.IncreaseStreamRetentionPeriod(ctx, &kinesis.IncreaseStreamRetentionPeriodInput{
			StreamName: &name, RetentionPeriodHours: &to,
		})
	case to < from:
		_, err = p.kinesisClient.DecreaseStreamRetentionPeriod(ctx, &kinesis.DecreaseStreamRetentionPeriodInput{
			StreamName: &name, RetentionPeriodHours: &to,
		})
	}
	if err != nil {
		return fmt.Errorf("failed to set stream retention to %d hours: %w", to, err)
	}
	return nil
}

func streamMode(details map[string]string) kinesistypes.StreamMode {
	if m := details["StreamMode"]; m != "" {
		return kinesistypes.StreamMode(m)
	}
	return kinesistypes.StreamModeProvisioned
}

// updateStream changes a stream's capacity mode, shard count and retention
// period, waiting for the stream to be ACTIVE before each change. Resharding
// is uniform; Kinesis limits a single change to between half and double the
// open shards. Tags change through the stream's tagger (see withTags).
func (p *Provider) updateStream(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired StreamConfig
	var state StreamState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	name := state.Name
	mode := streamMode(desired.StreamModeDetails)
	if streamMode(prior.StreamModeDetails) != mode {
		if err := p.waitStreamActive(ctx, name); err != nil {
			return nil, err
		}
		arn := state.ARN
		if arn == "" {
			out, err := p.kinesisClient.DescribeStreamSummary(ctx, &kinesis.DescribeStreamSummaryInput{StreamName: &name})
			if err != nil {
				return nil, fmt.Errorf("failed to describe stream: %w", err)
			}
			arn = aws.ToString(out.StreamDescriptionSummary.StreamARN)
		}
		_, err := p.kinesisClient.UpdateStreamMode(ctx, &kinesis.UpdateStreamModeInput{
			StreamARN:         &arn,
			StreamModeDetails: &kinesistypes.StreamModeDetails{StreamMode: mode},
		})
		if err != nil {
			return nil, fmt.Errorf("failed to change stream mode: %w", err)
		}
	}
	if mode == kinesistypes.StreamModeProvisioned && desired.ShardCount != nil &&
		aws.ToInt32(prior.ShardCount) != *desired.ShardCount {
		if err := p.waitStreamActive(ctx, name); err != nil {
			return nil, err
		}
		_, err := p.kinesisClient.UpdateShardCount(ctx, &kinesis.UpdateShardCountInput{
			StreamName:       &name,
			TargetShardCount: desired.ShardCount,
			ScalingType:      kinesistypes.ScalingTypeUniformScaling,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to change shard count: %w", err)
		}
	}
	if prior.RetentionPeriodHours != desired.RetentionPeriodHours {
		if err := p.waitStreamActive(ctx, name); err != nil {
			return nil, err
		}
		from := prior.RetentionPeriodHours
		if from == 0 {
			from = 24
		}
		if err := p.setStreamRetention(ctx, name, from, desired.RetentionPeriodHours); err != nil {
			return nil, err
		}
	}
	return unchanged(req)
}

// readStreamInputs reads a stream's live retention period, and its mode and
// open shard count where the configuration sets them.
func readStreamInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.kinesisClient.DescribeStreamSummary(ctx, &kinesis.DescribeStreamSummaryInput{StreamName: &name})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	s := out.StreamDescriptionSummary
	live := map[string]any{"retention_period_hours": aws.ToInt32(s.RetentionPeriodHours)}
	mode := kinesistypes.StreamModeProvisioned
	if s.StreamModeDetails != nil {
		mode = s.StreamModeDetails.StreamMode
	}
	if inputs["stream_mode_details"] != nil {
		live["stream_mode_details"] = map[string]any{"StreamMode": string(mode)}
	}
	if inputs["shard_count"] != nil && mode == kinesistypes.StreamModeProvisioned {
		live["shard_count"] = aws.ToInt32(s.OpenShardCount)
	}
	return live, nil
}
