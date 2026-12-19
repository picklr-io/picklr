package aws

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type BucketConfig struct {
	Bucket       string            `json:"bucket"`
	ACL          string            `json:"acl"`
	ForceDestroy bool              `json:"force_destroy"`
	Versioning   bool              `json:"versioning"`
	Tags         map[string]string `json:"tags"`
}

type BucketState struct {
	Name         string `json:"name"`
	ARN          string `json:"arn"`
	ForceDestroy bool   `json:"force_destroy,omitempty"`
}

func (p *Provider) planBucket(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	if req.DesiredConfigJson == nil && req.PriorStateJson != nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_DELETE}, nil
	}
	if req.PriorStateJson == nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}

	var prior BucketState
	if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
		return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
	}
	if prior.Name != "" {
		_, err := p.s3Client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &prior.Name})
		if exists, err := found(err); err != nil {
			return nil, fmt.Errorf("failed to check bucket %s: %w", prior.Name, err)
		} else if !exists {
			return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
		}
	}
	return planByAttributes(req)
}

func (p *Provider) applyBucket(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior BucketState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		return &pb.ApplyResponse{}, p.deleteBucket(ctx, prior)
	}

	var desired BucketConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired config: %w", err)
	}
	name := desired.Bucket
	if name == "" {
		name = "picklr-" + randomSuffix()
	}

	input := &s3.CreateBucketInput{Bucket: aws.String(name)}
	if p.region != "" && p.region != "us-east-1" {
		input.CreateBucketConfiguration = &types.CreateBucketConfiguration{
			LocationConstraint: types.BucketLocationConstraint(p.region),
		}
	}
	if acl := desired.ACL; acl != "" && acl != "private" {
		// New buckets disable ACLs (BucketOwnerEnforced); keep them usable.
		input.ObjectOwnership = types.ObjectOwnershipBucketOwnerPreferred
		input.ACL = types.BucketCannedACL(acl)
	}
	if _, err := p.s3Client.CreateBucket(ctx, input); err != nil {
		var ae smithy.APIError
		if !errors.As(err, &ae) || ae.ErrorCode() != "BucketAlreadyOwnedByYou" {
			return nil, fmt.Errorf("failed to create bucket: %w", err)
		}
	}

	if desired.Versioning {
		if err := p.setBucketVersioning(ctx, name, true); err != nil {
			return nil, err
		}
	}
	if len(desired.Tags) > 0 {
		if err := p.setBucketTags(ctx, name, desired.Tags); err != nil {
			return nil, err
		}
	}

	return bucketStateResponse(name, desired)
}

func bucketStateResponse(name string, desired BucketConfig) (*pb.ApplyResponse, error) {
	stateJSON, err := json.Marshal(BucketState{
		Name:         name,
		ARN:          fmt.Sprintf("arn:aws:s3:::%s", name),
		ForceDestroy: desired.ForceDestroy,
	})
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// updateBucket changes a bucket's ACL, versioning, tags and force_destroy in
// place.
func (p *Provider) updateBucket(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired BucketConfig
	var state BucketState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	name := state.Name

	if orDefault(prior.ACL, "private") != orDefault(desired.ACL, "private") {
		if desired.ACL != "" && desired.ACL != "private" {
			if _, err := p.s3Client.PutBucketOwnershipControls(ctx, &s3.PutBucketOwnershipControlsInput{
				Bucket: aws.String(name),
				OwnershipControls: &types.OwnershipControls{Rules: []types.OwnershipControlsRule{
					{ObjectOwnership: types.ObjectOwnershipBucketOwnerPreferred},
				}},
			}); err != nil {
				return nil, fmt.Errorf("failed to enable ACLs on bucket %s: %w", name, err)
			}
		}
		if _, err := p.s3Client.PutBucketAcl(ctx, &s3.PutBucketAclInput{
			Bucket: aws.String(name),
			ACL:    types.BucketCannedACL(orDefault(desired.ACL, "private")),
		}); err != nil {
			return nil, fmt.Errorf("failed to set ACL on bucket %s: %w", name, err)
		}
	}
	if prior.Versioning != desired.Versioning {
		if err := p.setBucketVersioning(ctx, name, desired.Versioning); err != nil {
			return nil, err
		}
	}
	if !maps.Equal(prior.Tags, desired.Tags) {
		if err := p.setBucketTags(ctx, name, desired.Tags); err != nil {
			return nil, err
		}
	}
	return bucketStateResponse(name, desired)
}

func (p *Provider) setBucketVersioning(ctx context.Context, name string, enabled bool) error {
	status := types.BucketVersioningStatusSuspended
	if enabled {
		status = types.BucketVersioningStatusEnabled
	}
	_, err := p.s3Client.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{
		Bucket:                  aws.String(name),
		VersioningConfiguration: &types.VersioningConfiguration{Status: status},
	})
	if err != nil {
		return fmt.Errorf("failed to set versioning on bucket %s: %w", name, err)
	}
	return nil
}

// setBucketTags replaces the bucket's tags (S3 has no per-key tagging).
func (p *Provider) setBucketTags(ctx context.Context, name string, tags map[string]string) error {
	if len(tags) == 0 {
		if _, err := p.s3Client.DeleteBucketTagging(ctx, &s3.DeleteBucketTaggingInput{Bucket: aws.String(name)}); err != nil {
			return fmt.Errorf("failed to remove tags from bucket %s: %w", name, err)
		}
		return nil
	}
	var tagSet []types.Tag
	for _, k := range slices.Sorted(maps.Keys(tags)) {
		tagSet = append(tagSet, types.Tag{Key: aws.String(k), Value: aws.String(tags[k])})
	}
	if _, err := p.s3Client.PutBucketTagging(ctx, &s3.PutBucketTaggingInput{
		Bucket:  aws.String(name),
		Tagging: &types.Tagging{TagSet: tagSet},
	}); err != nil {
		return fmt.Errorf("failed to tag bucket %s: %w", name, err)
	}
	return nil
}

// deleteBucket deletes a bucket, first removing every object version and
// delete marker when force_destroy is set.
func (p *Provider) deleteBucket(ctx context.Context, prior BucketState) error {
	if prior.Name == "" {
		return nil
	}
	if prior.ForceDestroy {
		if err := p.emptyBucket(ctx, prior.Name); err != nil {
			return err
		}
	}
	if _, err := p.s3Client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: aws.String(prior.Name)}); err != nil {
		if exists, ferr := found(err); ferr == nil && !exists {
			return nil
		}
		var ae smithy.APIError
		if errors.As(err, &ae) && ae.ErrorCode() == "BucketNotEmpty" {
			return fmt.Errorf("failed to delete bucket %s: it still has objects (set forceDestroy = true to delete them with the bucket): %w", prior.Name, err)
		}
		return fmt.Errorf("failed to delete bucket %s: %w", prior.Name, err)
	}
	return nil
}

func (p *Provider) emptyBucket(ctx context.Context, name string) error {
	pager := s3.NewListObjectVersionsPaginator(p.s3Client, &s3.ListObjectVersionsInput{Bucket: aws.String(name)})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			if exists, ferr := found(err); ferr == nil && !exists {
				return nil
			}
			return fmt.Errorf("failed to list objects in bucket %s: %w", name, err)
		}
		var ids []types.ObjectIdentifier
		for _, v := range page.Versions {
			ids = append(ids, types.ObjectIdentifier{Key: v.Key, VersionId: v.VersionId})
		}
		for _, m := range page.DeleteMarkers {
			ids = append(ids, types.ObjectIdentifier{Key: m.Key, VersionId: m.VersionId})
		}
		if len(ids) == 0 {
			continue
		}
		out, err := p.s3Client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: aws.String(name),
			Delete: &types.Delete{Objects: ids, Quiet: aws.Bool(true)},
		})
		if err != nil {
			return fmt.Errorf("failed to delete objects in bucket %s: %w", name, err)
		}
		if len(out.Errors) > 0 {
			e := out.Errors[0]
			return fmt.Errorf("failed to delete %s from bucket %s: %s", aws.ToString(e.Key), name, aws.ToString(e.Message))
		}
	}
	return nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func randomSuffix() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

type BucketPolicyConfig struct {
	Bucket string `json:"bucket"`
	Policy string `json:"policy"`
}

type BucketPolicyState struct {
	Bucket string `json:"bucket"`
}

func (p *Provider) applyBucketPolicy(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior BucketPolicyState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.Bucket != "" {
			_, err := p.s3Client.DeleteBucketPolicy(ctx, &s3.DeleteBucketPolicyInput{
				Bucket: &prior.Bucket,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete bucket policy: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired BucketPolicyConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	_, err := p.s3Client.PutBucketPolicy(ctx, &s3.PutBucketPolicyInput{
		Bucket: &desired.Bucket,
		Policy: &desired.Policy,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to put bucket policy: %w", err)
	}

	newState := BucketPolicyState{Bucket: desired.Bucket}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// BucketLifecycle
type LifecycleRuleConfig struct {
	ID         string            `json:"id"`
	Status     string            `json:"status"`
	Expiration *ExpirationConfig `json:"expiration"`
}

type ExpirationConfig struct {
	Days int `json:"days"`
}

type BucketLifecycleConfig struct {
	Bucket string                `json:"bucket"`
	Rules  []LifecycleRuleConfig `json:"rules"`
}

type BucketLifecycleState struct {
	Bucket string `json:"bucket"`
}

func (p *Provider) applyBucketLifecycle(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior BucketLifecycleState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.Bucket != "" {
			_, err := p.s3Client.DeleteBucketLifecycle(ctx, &s3.DeleteBucketLifecycleInput{Bucket: &prior.Bucket})
			if err != nil {
				return nil, fmt.Errorf("failed to delete bucket lifecycle: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired BucketLifecycleConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	var rules []types.LifecycleRule
	for _, r := range desired.Rules {
		rule := types.LifecycleRule{
			ID:     &r.ID,
			Status: types.ExpirationStatus(r.Status),
			Filter: &types.LifecycleRuleFilter{Prefix: func(s string) *string { return &s }("")}, // Applies to all if not specified, simplistic
		}
		if r.Expiration != nil {
			rule.Expiration = &types.LifecycleExpiration{
				Days: func(i int32) *int32 { return &i }(int32(r.Expiration.Days)),
			}
		}
		rules = append(rules, rule)
	}

	_, err := p.s3Client.PutBucketLifecycleConfiguration(ctx, &s3.PutBucketLifecycleConfigurationInput{
		Bucket:                 &desired.Bucket,
		LifecycleConfiguration: &types.BucketLifecycleConfiguration{Rules: rules},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to put bucket lifecycle: %w", err)
	}

	newState := BucketLifecycleState{Bucket: desired.Bucket}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// BucketNotification
type LambdaFunctionConfigurationConfig struct {
	LambdaFunctionArn string   `json:"lambdaFunctionArn"`
	Events            []string `json:"events"`
}

type BucketNotificationConfig struct {
	Bucket                       string                              `json:"bucket"`
	LambdaFunctionConfigurations []LambdaFunctionConfigurationConfig `json:"lambda_function_configurations"`
}

type BucketNotificationState struct {
	Bucket string `json:"bucket"`
}

func (p *Provider) applyBucketNotification(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		// S3 Notification configuration can be cleared by putting empty config.
		var prior BucketNotificationState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err == nil && prior.Bucket != "" {
			_, err := p.s3Client.PutBucketNotificationConfiguration(ctx, &s3.PutBucketNotificationConfigurationInput{
				Bucket:                    &prior.Bucket,
				NotificationConfiguration: &types.NotificationConfiguration{},
			})
			if err != nil {
				return nil, fmt.Errorf("failed to clear bucket notification: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired BucketNotificationConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	nc := &types.NotificationConfiguration{}

	for _, l := range desired.LambdaFunctionConfigurations {
		var events []types.Event
		for _, e := range l.Events {
			events = append(events, types.Event(e))
		}
		nc.LambdaFunctionConfigurations = append(nc.LambdaFunctionConfigurations, types.LambdaFunctionConfiguration{
			LambdaFunctionArn: &l.LambdaFunctionArn,
			Events:            events,
		})
	}

	_, err := p.s3Client.PutBucketNotificationConfiguration(ctx, &s3.PutBucketNotificationConfigurationInput{
		Bucket:                    &desired.Bucket,
		NotificationConfiguration: nc,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to put bucket notification: %w", err)
	}

	newState := BucketNotificationState{Bucket: desired.Bucket}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type BucketObjectConfig struct {
	Bucket       string `json:"bucket"`
	Key          string `json:"key"`
	Source       string `json:"source"`
	SourceSHA256 string `json:"source_sha256"`
	Content      string `json:"content"`
	ContentType  string `json:"content_type"`
}

type BucketObjectState struct {
	Bucket string `json:"bucket"`
	Key    string `json:"key"`
	ETag   string `json:"etag"`
}

func (p *Provider) applyBucketObject(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior BucketObjectState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Bucket != "" && prior.Key != "" {
			_, err := p.s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &prior.Bucket, Key: &prior.Key})
			if _, err := found(err); err != nil { // a missing bucket means the object is gone
				return nil, fmt.Errorf("failed to delete object: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired BucketObjectConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}
	return p.putBucketObject(ctx, desired)
}

// putBucketObject uploads the object; it creates and updates alike.
func (p *Provider) putBucketObject(ctx context.Context, desired BucketObjectConfig) (*pb.ApplyResponse, error) {
	var body []byte
	switch {
	case desired.Source != "" && desired.Content != "":
		return nil, fmt.Errorf("set either source or content for s3://%s/%s, not both", desired.Bucket, desired.Key)
	case desired.Source != "":
		data, err := readCode(desired.Source)
		if err != nil {
			return nil, fmt.Errorf("failed to read source: %w", err)
		}
		body = data
	default:
		body = []byte(desired.Content)
	}
	input := &s3.PutObjectInput{Bucket: &desired.Bucket, Key: &desired.Key, Body: bytes.NewReader(body)}
	if desired.ContentType != "" {
		input.ContentType = &desired.ContentType
	}
	out, err := p.s3Client.PutObject(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to put object: %w", err)
	}
	stateJSON, _ := json.Marshal(BucketObjectState{Bucket: desired.Bucket, Key: desired.Key, ETag: aws.ToString(out.ETag)})
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
