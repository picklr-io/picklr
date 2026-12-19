package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kafka"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	opensearchtypes "github.com/aws/aws-sdk-go-v2/service/opensearch/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	redshifttypes "github.com/aws/aws-sdk-go-v2/service/redshift/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

// Tag updaters for data, compute and messaging resources.
func init() {
	rdsTags := tagger{
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.rdsClient.AddTagsToResource(ctx, &rds.AddTagsToResourceInput{ResourceName: &arn,
				Tags: tagList(tags, func(k, v string) rdstypes.Tag { return rdstypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.rdsClient.RemoveTagsFromResource(ctx, &rds.RemoveTagsFromResourceInput{ResourceName: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.rdsClient.ListTagsForResource(ctx, &rds.ListTagsForResourceInput{ResourceName: &arn})
			if err != nil {
				return nil, err
			}
			return tagMap(out.TagList, func(t rdstypes.Tag) *string { return t.Key }, func(t rdstypes.Tag) *string { return t.Value }), nil
		},
	}
	rdsCluster, rdsParams, rdsSubnets := rdsTags, rdsTags, rdsTags
	rdsCluster.resolve = func(p *Provider, ctx context.Context, s stateAttrs) (string, error) {
		id := s.get("identifier")
		out, err := p.rdsClient.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{DBClusterIdentifier: &id})
		if err != nil {
			return "", err
		}
		if len(out.DBClusters) == 0 {
			return "", fmt.Errorf("DB cluster %s not found", id)
		}
		return aws.ToString(out.DBClusters[0].DBClusterArn), nil
	}
	rdsParams.resolve = fromState("arn")
	rdsSubnets.resolve = func(p *Provider, ctx context.Context, s stateAttrs) (string, error) {
		name := s.get("name")
		out, err := p.rdsClient.DescribeDBSubnetGroups(ctx, &rds.DescribeDBSubnetGroupsInput{DBSubnetGroupName: &name})
		if err != nil {
			return "", err
		}
		if len(out.DBSubnetGroups) == 0 {
			return "", fmt.Errorf("DB subnet group %s not found", name)
		}
		return aws.ToString(out.DBSubnetGroups[0].DBSubnetGroupArn), nil
	}

	cacheTags := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.elasticacheClient.AddTagsToResource(ctx, &elasticache.AddTagsToResourceInput{ResourceName: &arn,
				Tags: tagList(tags, func(k, v string) elasticachetypes.Tag {
					return elasticachetypes.Tag{Key: aws.String(k), Value: aws.String(v)}
				})})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.elasticacheClient.RemoveTagsFromResource(ctx, &elasticache.RemoveTagsFromResourceInput{ResourceName: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.elasticacheClient.ListTagsForResource(ctx, &elasticache.ListTagsForResourceInput{ResourceName: &arn})
			if err != nil {
				return nil, err
			}
			return tagMap(out.TagList, func(t elasticachetypes.Tag) *string { return t.Key }, func(t elasticachetypes.Tag) *string { return t.Value }), nil
		},
	}

	redshiftTags := tagger{
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.redshiftClient.CreateTags(ctx, &redshift.CreateTagsInput{ResourceName: &arn,
				Tags: tagList(tags, func(k, v string) redshifttypes.Tag {
					return redshifttypes.Tag{Key: aws.String(k), Value: aws.String(v)}
				})})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.redshiftClient.DeleteTags(ctx, &redshift.DeleteTagsInput{ResourceName: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.redshiftClient.DescribeTags(ctx, &redshift.DescribeTagsInput{ResourceName: &arn})
			if err != nil {
				return nil, err
			}
			tags := map[string]string{}
			for _, r := range out.TaggedResources {
				if r.Tag != nil {
					tags[aws.ToString(r.Tag.Key)] = aws.ToString(r.Tag.Value)
				}
			}
			return tags, nil
		},
	}
	redshiftCluster, redshiftSubnets := redshiftTags, redshiftTags
	redshiftCluster.resolve = arnFromState("redshift", "cluster:%s", "identifier")
	redshiftSubnets.resolve = arnFromState("redshift", "subnetgroup:%s", "name")

	eksTags := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.eksClient.TagResource(ctx, &eks.TagResourceInput{ResourceArn: &arn, Tags: tags})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.eksClient.UntagResource(ctx, &eks.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.eksClient.ListTagsForResource(ctx, &eks.ListTagsForResourceInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return out.Tags, nil
		},
	}

	glueTags := tagger{
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.glueClient.TagResource(ctx, &glue.TagResourceInput{ResourceArn: &arn, TagsToAdd: tags})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.glueClient.UntagResource(ctx, &glue.UntagResourceInput{ResourceArn: &arn, TagsToRemove: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.glueClient.GetTags(ctx, &glue.GetTagsInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return out.Tags, nil
		},
	}
	glueCrawler, glueJob, glueTrigger := glueTags, glueTags, glueTags
	glueCrawler.resolve = arnFromState("glue", "crawler/%s", "name")
	glueJob.resolve = arnFromState("glue", "job/%s", "name")
	glueTrigger.resolve = arnFromState("glue", "trigger/%s", "name")

	registerTaggers(map[string]tagger{
		"aws:RDS.DBCluster":                rdsCluster,
		"aws:RDS.DBParameterGroup":         rdsParams,
		"aws:RDS.DBSubnetGroup":            rdsSubnets,
		"aws:ElastiCache.CacheCluster":     cacheTags,
		"aws:ElastiCache.ParameterGroup":   cacheTags,
		"aws:ElastiCache.ReplicationGroup": cacheTags,
		"aws:ElastiCache.SubnetGroup":      cacheTags,
		"aws:Redshift.Cluster":             redshiftCluster,
		"aws:Redshift.SubnetGroup":         redshiftSubnets,
		"aws:EKS.Cluster":                  eksTags,
		"aws:EKS.NodeGroup":                eksTags,
		"aws:EKS.FargateProfile":           eksTags,
		"aws:EKS.Addon":                    eksTags,
		"aws:Glue.Crawler":                 glueCrawler,
		"aws:Glue.Job":                     glueJob,
		"aws:Glue.Trigger":                 glueTrigger,
		"aws:Kinesis.Stream": {
			resolve: fromState("name"),
			set: func(p *Provider, ctx context.Context, name string, tags map[string]string) error {
				_, err := p.kinesisClient.AddTagsToStream(ctx, &kinesis.AddTagsToStreamInput{StreamName: &name, Tags: tags})
				return err
			},
			remove: func(p *Provider, ctx context.Context, name string, keys []string) error {
				_, err := p.kinesisClient.RemoveTagsFromStream(ctx, &kinesis.RemoveTagsFromStreamInput{StreamName: &name, TagKeys: keys})
				return err
			},
			list: func(p *Provider, ctx context.Context, name string) (map[string]string, error) {
				tags := map[string]string{}
				var start *string
				for {
					out, err := p.kinesisClient.ListTagsForStream(ctx, &kinesis.ListTagsForStreamInput{StreamName: &name, ExclusiveStartTagKey: start})
					if err != nil {
						return nil, err
					}
					for _, t := range out.Tags {
						tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
						start = t.Key
					}
					if !aws.ToBool(out.HasMoreTags) || len(out.Tags) == 0 {
						return tags, nil
					}
				}
			},
		},
		"aws:MSK.Cluster": {
			resolve: fromState("arn"),
			set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
				_, err := p.kafkaClient.TagResource(ctx, &kafka.TagResourceInput{ResourceArn: &arn, Tags: tags})
				return err
			},
			remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
				_, err := p.kafkaClient.UntagResource(ctx, &kafka.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
				return err
			},
			list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
				out, err := p.kafkaClient.ListTagsForResource(ctx, &kafka.ListTagsForResourceInput{ResourceArn: &arn})
				if err != nil {
					return nil, err
				}
				return out.Tags, nil
			},
		},
		"aws:OpenSearch.Domain": {
			resolve: func(p *Provider, ctx context.Context, s stateAttrs) (string, error) {
				if arn := s.get("arn"); arn != "" {
					return arn, nil
				}
				name := s.get("domain_name")
				out, err := p.opensearchClient.DescribeDomain(ctx, &opensearch.DescribeDomainInput{DomainName: &name})
				if err != nil {
					return "", err
				}
				return aws.ToString(out.DomainStatus.ARN), nil
			},
			set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
				_, err := p.opensearchClient.AddTags(ctx, &opensearch.AddTagsInput{ARN: &arn,
					TagList: tagList(tags, func(k, v string) opensearchtypes.Tag {
						return opensearchtypes.Tag{Key: aws.String(k), Value: aws.String(v)}
					})})
				return err
			},
			remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
				_, err := p.opensearchClient.RemoveTags(ctx, &opensearch.RemoveTagsInput{ARN: &arn, TagKeys: keys})
				return err
			},
			list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
				out, err := p.opensearchClient.ListTags(ctx, &opensearch.ListTagsInput{ARN: &arn})
				if err != nil {
					return nil, err
				}
				return tagMap(out.TagList, func(t opensearchtypes.Tag) *string { return t.Key }, func(t opensearchtypes.Tag) *string { return t.Value }), nil
			},
		},
		"aws:EFS.FileSystem": {
			resolve: fromState("id"),
			set: func(p *Provider, ctx context.Context, id string, tags map[string]string) error {
				_, err := p.efsClient.TagResource(ctx, &efs.TagResourceInput{ResourceId: &id,
					Tags: tagList(tags, func(k, v string) efstypes.Tag { return efstypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
				return err
			},
			remove: func(p *Provider, ctx context.Context, id string, keys []string) error {
				_, err := p.efsClient.UntagResource(ctx, &efs.UntagResourceInput{ResourceId: &id, TagKeys: keys})
				return err
			},
			list: func(p *Provider, ctx context.Context, id string) (map[string]string, error) {
				out, err := p.efsClient.ListTagsForResource(ctx, &efs.ListTagsForResourceInput{ResourceId: &id})
				if err != nil {
					return nil, err
				}
				return tagMap(out.Tags, func(t efstypes.Tag) *string { return t.Key }, func(t efstypes.Tag) *string { return t.Value }), nil
			},
		},
		"aws:StepFunctions.StateMachine": {
			resolve: fromState("arn"),
			set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
				_, err := p.sfnClient.TagResource(ctx, &sfn.TagResourceInput{ResourceArn: &arn,
					Tags: tagList(tags, func(k, v string) sfntypes.Tag { return sfntypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
				return err
			},
			remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
				_, err := p.sfnClient.UntagResource(ctx, &sfn.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
				return err
			},
			list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
				out, err := p.sfnClient.ListTagsForResource(ctx, &sfn.ListTagsForResourceInput{ResourceArn: &arn})
				if err != nil {
					return nil, err
				}
				return tagMap(out.Tags, func(t sfntypes.Tag) *string { return t.Key }, func(t sfntypes.Tag) *string { return t.Value }), nil
			},
		},
		"aws:SSM.Parameter": {
			resolve: fromState("name"),
			set: func(p *Provider, ctx context.Context, name string, tags map[string]string) error {
				_, err := p.ssmClient.AddTagsToResource(ctx, &ssm.AddTagsToResourceInput{ResourceType: ssmtypes.ResourceTypeForTaggingParameter, ResourceId: &name,
					Tags: tagList(tags, func(k, v string) ssmtypes.Tag { return ssmtypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
				return err
			},
			remove: func(p *Provider, ctx context.Context, name string, keys []string) error {
				_, err := p.ssmClient.RemoveTagsFromResource(ctx, &ssm.RemoveTagsFromResourceInput{ResourceType: ssmtypes.ResourceTypeForTaggingParameter, ResourceId: &name, TagKeys: keys})
				return err
			},
			list: func(p *Provider, ctx context.Context, name string) (map[string]string, error) {
				out, err := p.ssmClient.ListTagsForResource(ctx, &ssm.ListTagsForResourceInput{ResourceType: ssmtypes.ResourceTypeForTaggingParameter, ResourceId: &name})
				if err != nil {
					return nil, err
				}
				return tagMap(out.TagList, func(t ssmtypes.Tag) *string { return t.Key }, func(t ssmtypes.Tag) *string { return t.Value }), nil
			},
		},
		"aws:IAM.User": {
			resolve: fromState("name"),
			set: func(p *Provider, ctx context.Context, name string, tags map[string]string) error {
				_, err := p.iamClient.TagUser(ctx, &iam.TagUserInput{UserName: &name,
					Tags: tagList(tags, func(k, v string) iamtypes.Tag { return iamtypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
				return err
			},
			remove: func(p *Provider, ctx context.Context, name string, keys []string) error {
				_, err := p.iamClient.UntagUser(ctx, &iam.UntagUserInput{UserName: &name, TagKeys: keys})
				return err
			},
			list: func(p *Provider, ctx context.Context, name string) (map[string]string, error) {
				out, err := p.iamClient.ListUserTags(ctx, &iam.ListUserTagsInput{UserName: &name})
				if err != nil {
					return nil, err
				}
				return tagMap(out.Tags, func(t iamtypes.Tag) *string { return t.Key }, func(t iamtypes.Tag) *string { return t.Value }), nil
			},
		},
	})
}
