package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// dataReaders reads each AWS data source type from its configuration.
var dataReaders = map[string]func(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error){
	"aws:Data.CallerIdentity":    readCallerIdentity,
	"aws:Data.AvailabilityZones": readAvailabilityZones,
	"aws:Data.Vpc":               readVpcData,
	"aws:Data.Subnets":           readSubnetsData,
	"aws:Data.Ami":               readAmiData,
	"aws:Data.SsmParameter":      readSsmParameterData,
	"aws:Data.Bucket":            readBucketData,
}

// ReadData reads an AWS data source.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	read, ok := dataReaders[req.Type]
	if !ok {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	if err := p.ensureClient(ctx); err != nil {
		return nil, err
	}
	cfg := json.RawMessage(req.ConfigJson)
	if len(cfg) == 0 {
		cfg = json.RawMessage("{}")
	}
	out, err := read(p, ctx, cfg)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: data}, nil
}

// decodeData decodes a data source's configuration, rejecting unknown
// keys under PICKLR_STRICT_DECODE like resource configurations.
func decodeData(cfg json.RawMessage, v any) error {
	if err := decodeDesired(cfg, v); err != nil {
		return fmt.Errorf("invalid data source configuration: %w", err)
	}
	return nil
}

func readCallerIdentity(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error) {
	if err := decodeData(cfg, &struct{}{}); err != nil {
		return nil, err
	}
	out, err := p.stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return nil, fmt.Errorf("failed to get caller identity: %w", err)
	}
	return map[string]any{
		"account_id": aws.ToString(out.Account),
		"arn":        aws.ToString(out.Arn),
		"user_id":    aws.ToString(out.UserId),
		"region":     p.region,
	}, nil
}

func readAvailabilityZones(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error) {
	var c struct {
		State *string `json:"state"`
	}
	if err := decodeData(cfg, &c); err != nil {
		return nil, err
	}
	in := &ec2.DescribeAvailabilityZonesInput{}
	if c.State != nil {
		in.Filters = []ec2types.Filter{{Name: aws.String("state"), Values: []string{*c.State}}}
	}
	out, err := p.ec2Client.DescribeAvailabilityZones(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("failed to describe availability zones: %w", err)
	}
	zones := out.AvailabilityZones
	sort.Slice(zones, func(i, j int) bool { return aws.ToString(zones[i].ZoneName) < aws.ToString(zones[j].ZoneName) })
	names, ids := []any{}, []any{}
	for _, z := range zones {
		names = append(names, aws.ToString(z.ZoneName))
		ids = append(ids, aws.ToString(z.ZoneId))
	}
	return map[string]any{"names": names, "zone_ids": ids}, nil
}

// tagFilters turns tags into EC2 describe filters.
func tagFilters(tags map[string]string) []ec2types.Filter {
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var filters []ec2types.Filter
	for _, k := range keys {
		filters = append(filters, ec2types.Filter{Name: aws.String("tag:" + k), Values: []string{tags[k]}})
	}
	return filters
}

func ec2TagMap(tags []ec2types.Tag) map[string]any {
	m := map[string]any{}
	for _, t := range tags {
		m[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return m
}

func readVpcData(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error) {
	var c struct {
		ID      *string           `json:"id"`
		Default *bool             `json:"default"`
		Tags    map[string]string `json:"tags"`
	}
	if err := decodeData(cfg, &c); err != nil {
		return nil, err
	}
	in := &ec2.DescribeVpcsInput{Filters: tagFilters(c.Tags)}
	if c.ID != nil {
		in.VpcIds = []string{*c.ID}
	}
	if c.Default != nil {
		in.Filters = append(in.Filters, ec2types.Filter{Name: aws.String("is-default"), Values: []string{fmt.Sprint(*c.Default)}})
	}
	out, err := p.ec2Client.DescribeVpcs(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("failed to describe VPCs: %w", err)
	}
	if len(out.Vpcs) != 1 {
		return nil, fmt.Errorf("found %d VPCs matching the data source, want exactly 1", len(out.Vpcs))
	}
	v := out.Vpcs[0]
	return map[string]any{
		"id":         aws.ToString(v.VpcId),
		"cidr_block": aws.ToString(v.CidrBlock),
		"is_default": aws.ToBool(v.IsDefault),
		"tags":       ec2TagMap(v.Tags),
	}, nil
}

func readSubnetsData(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error) {
	var c struct {
		VpcID *string           `json:"vpc_id"`
		Tags  map[string]string `json:"tags"`
	}
	if err := decodeData(cfg, &c); err != nil {
		return nil, err
	}
	in := &ec2.DescribeSubnetsInput{Filters: tagFilters(c.Tags)}
	if c.VpcID != nil {
		in.Filters = append(in.Filters, ec2types.Filter{Name: aws.String("vpc-id"), Values: []string{*c.VpcID}})
	}
	var subnets []ec2types.Subnet
	for pg := ec2.NewDescribeSubnetsPaginator(p.ec2Client, in); pg.HasMorePages(); {
		page, err := pg.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to describe subnets: %w", err)
		}
		subnets = append(subnets, page.Subnets...)
	}
	sort.Slice(subnets, func(i, j int) bool { return aws.ToString(subnets[i].SubnetId) < aws.ToString(subnets[j].SubnetId) })
	ids, cidrs := []any{}, []any{}
	for _, s := range subnets {
		ids = append(ids, aws.ToString(s.SubnetId))
		cidrs = append(cidrs, aws.ToString(s.CidrBlock))
	}
	return map[string]any{"ids": ids, "cidr_blocks": cidrs}, nil
}

func readAmiData(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error) {
	var c struct {
		Owners       []string `json:"owners"`
		NamePattern  *string  `json:"name_pattern"`
		Architecture *string  `json:"architecture"`
	}
	if err := decodeData(cfg, &c); err != nil {
		return nil, err
	}
	if len(c.Owners) == 0 {
		return nil, fmt.Errorf("an AMI data source needs owners")
	}
	in := &ec2.DescribeImagesInput{Owners: c.Owners}
	if c.NamePattern != nil {
		in.Filters = append(in.Filters, ec2types.Filter{Name: aws.String("name"), Values: []string{*c.NamePattern}})
	}
	if c.Architecture != nil {
		in.Filters = append(in.Filters, ec2types.Filter{Name: aws.String("architecture"), Values: []string{*c.Architecture}})
	}
	out, err := p.ec2Client.DescribeImages(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("failed to describe images: %w", err)
	}
	if len(out.Images) == 0 {
		return nil, fmt.Errorf("no AMI matches the data source")
	}
	// Most recent first; the ID breaks ties so the result is stable.
	images := out.Images
	sort.Slice(images, func(i, j int) bool {
		a, b := aws.ToString(images[i].CreationDate), aws.ToString(images[j].CreationDate)
		if a != b {
			return a > b
		}
		return aws.ToString(images[i].ImageId) < aws.ToString(images[j].ImageId)
	})
	img := images[0]
	return map[string]any{
		"id":            aws.ToString(img.ImageId),
		"name":          aws.ToString(img.Name),
		"creation_date": aws.ToString(img.CreationDate),
		"architecture":  string(img.Architecture),
		"owner_id":      aws.ToString(img.OwnerId),
	}, nil
}

func readSsmParameterData(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error) {
	var c struct {
		Name           string `json:"name"`
		WithDecryption *bool  `json:"with_decryption"`
	}
	if err := decodeData(cfg, &c); err != nil {
		return nil, err
	}
	decrypt := c.WithDecryption == nil || *c.WithDecryption
	out, err := p.ssmClient.GetParameter(ctx, &ssm.GetParameterInput{Name: aws.String(c.Name), WithDecryption: aws.Bool(decrypt)})
	if err != nil {
		return nil, fmt.Errorf("failed to get parameter %s: %w", c.Name, err)
	}
	return map[string]any{
		"value":   aws.ToString(out.Parameter.Value),
		"type":    string(out.Parameter.Type),
		"version": out.Parameter.Version,
		"arn":     aws.ToString(out.Parameter.ARN),
	}, nil
}

func readBucketData(p *Provider, ctx context.Context, cfg json.RawMessage) (map[string]any, error) {
	var c struct {
		Bucket string `json:"bucket"`
	}
	if err := decodeData(cfg, &c); err != nil {
		return nil, err
	}
	if _, err := p.s3Client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(c.Bucket)}); err != nil {
		return nil, fmt.Errorf("bucket %s: %w", c.Bucket, err)
	}
	region := p.region
	if loc, err := p.s3Client.GetBucketLocation(ctx, &s3.GetBucketLocationInput{Bucket: aws.String(c.Bucket)}); err == nil && loc.LocationConstraint != "" {
		region = string(loc.LocationConstraint)
	}
	return map[string]any{
		"id":                 c.Bucket,
		"arn":                "arn:aws:s3:::" + c.Bucket,
		"region":             region,
		"bucket_domain_name": c.Bucket + ".s3.amazonaws.com",
	}, nil
}
