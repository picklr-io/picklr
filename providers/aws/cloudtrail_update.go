package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// trailSettings are the trail attributes UpdateTrail changes.
var trailSettings = []string{"s3_bucket_name", "s3_key_prefix", "include_global_service_events",
	"is_multi_region_trail", "enable_log_file_validation", "cloud_watch_logs_log_group_arn",
	"cloud_watch_logs_role_arn", "kms_key_id", "is_organization_trail"}

// logging reports whether the trail should record events; unset means yes.
func (c TrailConfig) logging() bool {
	return c.EnableLogging == nil || *c.EnableLogging
}

// updateTrail changes a trail's settings with UpdateTrail and starts or stops
// logging, keeping its ARN and the logs it already delivered. A setting
// removed from the configuration is cleared with an empty string. Tags change
// through the trail's tagger (see withTags).
func (p *Provider) updateTrail(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TrailConfig
	var state TrailState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	name := state.Name
	if name == "" {
		name = desired.TrailName
	}
	// cleared returns the desired value, or an empty string that clears a
	// value set before; nil leaves an unset value unset.
	cleared := func(before, after string) *string {
		if after == "" && before == "" {
			return nil
		}
		return aws.String(after)
	}
	settingsChanged := prior.S3BucketName != desired.S3BucketName || prior.S3KeyPrefix != desired.S3KeyPrefix ||
		prior.IncludeGlobalServiceEvents != desired.IncludeGlobalServiceEvents ||
		prior.IsMultiRegionTrail != desired.IsMultiRegionTrail ||
		prior.EnableLogFileValidation != desired.EnableLogFileValidation ||
		prior.CloudWatchLogsLogGroupArn != desired.CloudWatchLogsLogGroupArn ||
		prior.CloudWatchLogsRoleArn != desired.CloudWatchLogsRoleArn ||
		prior.KmsKeyId != desired.KmsKeyId || prior.IsOrganizationTrail != desired.IsOrganizationTrail
	if settingsChanged {
		_, err := p.cloudtrailClient.UpdateTrail(ctx, &cloudtrail.UpdateTrailInput{
			Name:                       &name,
			S3BucketName:               aws.String(desired.S3BucketName),
			S3KeyPrefix:                cleared(prior.S3KeyPrefix, desired.S3KeyPrefix),
			IncludeGlobalServiceEvents: aws.Bool(desired.IncludeGlobalServiceEvents),
			IsMultiRegionTrail:         aws.Bool(desired.IsMultiRegionTrail),
			EnableLogFileValidation:    aws.Bool(desired.EnableLogFileValidation),
			CloudWatchLogsLogGroupArn:  cleared(prior.CloudWatchLogsLogGroupArn, desired.CloudWatchLogsLogGroupArn),
			CloudWatchLogsRoleArn:      cleared(prior.CloudWatchLogsRoleArn, desired.CloudWatchLogsRoleArn),
			KmsKeyId:                   cleared(prior.KmsKeyId, desired.KmsKeyId),
			IsOrganizationTrail:        aws.Bool(desired.IsOrganizationTrail),
		})
		if err != nil {
			return nil, fmt.Errorf("failed to update trail: %w", err)
		}
	}
	if prior.logging() != desired.logging() {
		var err error
		if desired.logging() {
			_, err = p.cloudtrailClient.StartLogging(ctx, &cloudtrail.StartLoggingInput{Name: &name})
		} else {
			_, err = p.cloudtrailClient.StopLogging(ctx, &cloudtrail.StopLoggingInput{Name: &name})
		}
		if err != nil {
			return nil, fmt.Errorf("failed to change logging: %w", err)
		}
	}
	return unchanged(req)
}

// readTrailInputs reads a trail's live settings and whether it is logging.
// The KMS key isn't read: CloudTrail reports a key ARN whatever form of key
// ID the configuration used.
func readTrailInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.cloudtrailClient.GetTrail(ctx, &cloudtrail.GetTrailInput{Name: &name})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	t := out.Trail
	if t == nil {
		return nil, nil
	}
	status, err := p.cloudtrailClient.GetTrailStatus(ctx, &cloudtrail.GetTrailStatusInput{Name: &name})
	if err != nil {
		return nil, err
	}
	live := map[string]any{
		"include_global_service_events": aws.ToBool(t.IncludeGlobalServiceEvents),
		"is_multi_region_trail":         aws.ToBool(t.IsMultiRegionTrail),
		"enable_log_file_validation":    aws.ToBool(t.LogFileValidationEnabled),
		"is_organization_trail":         aws.ToBool(t.IsOrganizationTrail),
		"enable_logging":                aws.ToBool(status.IsLogging),
	}
	for key, v := range map[string]string{
		"s3_bucket_name":                 aws.ToString(t.S3BucketName),
		"s3_key_prefix":                  aws.ToString(t.S3KeyPrefix),
		"cloud_watch_logs_log_group_arn": aws.ToString(t.CloudWatchLogsLogGroupArn),
		"cloud_watch_logs_role_arn":      aws.ToString(t.CloudWatchLogsRoleArn),
	} {
		if !hasReference(inputs[key]) {
			live[key] = unlessDefault(v, "", inputs[key])
		}
	}
	return live, nil
}
