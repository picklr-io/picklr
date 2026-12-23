package aws

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
)

// Existence checks for IAM, EC2 networking, load balancing, DNS and
// certificates. EC2 types use the same key as ec2Tagged, which their tag
// readers also look the resource up by.
func init() {
	for typ, check := range map[string]existenceCheck{
		// IAM
		"aws:IAM.User": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.iamClient.GetUser(ctx, &iam.GetUserInput{UserName: &name})
			return found(err)
		}},
		"aws:IAM.Group": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.iamClient.GetGroup(ctx, &iam.GetGroupInput{GroupName: &name})
			return found(err)
		}},
		"aws:IAM.Policy": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			_, err := p.iamClient.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: &arn})
			return found(err)
		}},
		"aws:IAM.InstanceProfile": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.iamClient.GetInstanceProfile(ctx, &iam.GetInstanceProfileInput{InstanceProfileName: &name})
			return found(err)
		}},
		// A policy attachment is gone once its policy is.
		"aws:IAM.PolicyAttachment": {"policy_arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			_, err := p.iamClient.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: &arn})
			return found(err)
		}},
		"aws:IAM.ServiceLinkedRole": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.iamClient.GetRole(ctx, &iam.GetRoleInput{RoleName: &name})
			return found(err)
		}},

		// EC2 networking and storage
		"aws:EC2.ElasticIP": {"allocationId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeAddresses(ctx, &ec2.DescribeAddressesInput{AllocationIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.Addresses) > 0, nil
		}},
		"aws:EC2.NatGateway": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeNatGateways(ctx, &ec2.DescribeNatGatewaysInput{NatGatewayIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			for _, g := range out.NatGateways {
				if g.State != ec2types.NatGatewayStateDeleted && g.State != ec2types.NatGatewayStateDeleting && g.State != ec2types.NatGatewayStateFailed {
					return true, nil
				}
			}
			return false, nil
		}},
		"aws:EC2.NetworkAcl": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeNetworkAcls(ctx, &ec2.DescribeNetworkAclsInput{NetworkAclIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.NetworkAcls) > 0, nil
		}},
		"aws:EC2.VpcEndpoint": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeVpcEndpoints(ctx, &ec2.DescribeVpcEndpointsInput{VpcEndpointIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			for _, e := range out.VpcEndpoints {
				if s := strings.ToLower(string(e.State)); s != "deleted" && s != "deleting" && s != "failed" {
					return true, nil
				}
			}
			return false, nil
		}},
		"aws:EC2.VpcPeeringConnection": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeVpcPeeringConnections(ctx, &ec2.DescribeVpcPeeringConnectionsInput{VpcPeeringConnectionIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			for _, c := range out.VpcPeeringConnections {
				if c.Status == nil {
					return true, nil
				}
				switch c.Status.Code {
				case ec2types.VpcPeeringConnectionStateReasonCodeDeleted, ec2types.VpcPeeringConnectionStateReasonCodeDeleting,
					ec2types.VpcPeeringConnectionStateReasonCodeRejected, ec2types.VpcPeeringConnectionStateReasonCodeFailed,
					ec2types.VpcPeeringConnectionStateReasonCodeExpired:
				default:
					return true, nil
				}
			}
			return false, nil
		}},
		"aws:EC2.TransitGateway": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeTransitGateways(ctx, &ec2.DescribeTransitGatewaysInput{TransitGatewayIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			for _, g := range out.TransitGateways {
				if g.State != ec2types.TransitGatewayStateDeleted && g.State != ec2types.TransitGatewayStateDeleting {
					return true, nil
				}
			}
			return false, nil
		}},
		"aws:EC2.TransitGatewayAttachment": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeTransitGatewayVpcAttachments(ctx, &ec2.DescribeTransitGatewayVpcAttachmentsInput{TransitGatewayAttachmentIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			for _, a := range out.TransitGatewayVpcAttachments {
				switch a.State {
				case ec2types.TransitGatewayAttachmentStateDeleted, ec2types.TransitGatewayAttachmentStateDeleting,
					ec2types.TransitGatewayAttachmentStateFailed, ec2types.TransitGatewayAttachmentStateRejected:
				default:
					return true, nil
				}
			}
			return false, nil
		}},
		"aws:EC2.KeyPair": {"keyName", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.ec2Client.DescribeKeyPairs(ctx, &ec2.DescribeKeyPairsInput{KeyNames: []string{name}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.KeyPairs) > 0, nil
		}},
		"aws:EC2.LaunchTemplate": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{LaunchTemplateIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.LaunchTemplates) > 0, nil
		}},
		"aws:EC2.Volume": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{VolumeIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			for _, v := range out.Volumes {
				if v.State != ec2types.VolumeStateDeleted && v.State != ec2types.VolumeStateDeleting {
					return true, nil
				}
			}
			return false, nil
		}},
		"aws:EC2.PlacementGroup": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribePlacementGroups(ctx, &ec2.DescribePlacementGroupsInput{GroupIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			for _, g := range out.PlacementGroups {
				if g.State != ec2types.PlacementGroupStateDeleted && g.State != ec2types.PlacementGroupStateDeleting {
					return true, nil
				}
			}
			return false, nil
		}},

		// Load balancing
		"aws:ELBv2.LoadBalancer": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			out, err := p.elbv2Client.DescribeLoadBalancers(ctx, &elbv2.DescribeLoadBalancersInput{LoadBalancerArns: []string{arn}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.LoadBalancers) > 0, nil
		}},
		"aws:ELBv2.TargetGroup": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			out, err := p.elbv2Client.DescribeTargetGroups(ctx, &elbv2.DescribeTargetGroupsInput{TargetGroupArns: []string{arn}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.TargetGroups) > 0, nil
		}},
		"aws:ELBv2.Listener": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			out, err := p.elbv2Client.DescribeListeners(ctx, &elbv2.DescribeListenersInput{ListenerArns: []string{arn}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.Listeners) > 0, nil
		}},
		"aws:ELBv2.ListenerRule": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			out, err := p.elbv2Client.DescribeRules(ctx, &elbv2.DescribeRulesInput{RuleArns: []string{arn}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.Rules) > 0, nil
		}},

		// DNS
		"aws:Route53.HostedZone": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.route53Client.GetHostedZone(ctx, &route53.GetHostedZoneInput{Id: &id})
			return found(err)
		}},
		"aws:Route53.HealthCheck": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.route53Client.GetHealthCheck(ctx, &route53.GetHealthCheckInput{HealthCheckId: &id})
			return found(err)
		}},
		"aws:Route53.RecordSet": {"id", recordSetExists},

		// Certificates and key aliases
		"aws:ACM.Certificate": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			_, err := p.acmClient.DescribeCertificate(ctx, &acm.DescribeCertificateInput{CertificateArn: &arn})
			return found(err)
		}},
		"aws:KMS.Alias": {"alias_name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			pages := kms.NewListAliasesPaginator(p.kmsClient, &kms.ListAliasesInput{})
			for pages.HasMorePages() {
				page, err := pages.NextPage(ctx)
				if err != nil {
					return false, err
				}
				for _, a := range page.Aliases {
					if aws.ToString(a.AliasName) == name {
						return true, nil
					}
				}
			}
			return false, nil
		}},
	} {
		existenceChecks[typ] = check
	}

	for _, code := range []string{
		"InvalidAllocationID.NotFound",
		"InvalidNatGatewayID.NotFound",
		"NatGatewayNotFound",
		"InvalidNetworkAclID.NotFound",
		"InvalidVpcEndpointId.NotFound",
		"InvalidVpcPeeringConnectionID.NotFound",
		"InvalidTransitGatewayID.NotFound",
		"InvalidTransitGatewayAttachmentID.NotFound",
		"InvalidKeyPair.NotFound",
		"InvalidLaunchTemplateId.NotFound",
		"InvalidLaunchTemplateId.Malformed",
		"InvalidVolume.NotFound",
		"InvalidPlacementGroup.Unknown",
		"InvalidPlacementGroupId.NotFound",
		"LoadBalancerNotFound",
		"TargetGroupNotFound",
		"ListenerNotFound",
		"RuleNotFound",
		"NoSuchHostedZone",
		"NoSuchHealthCheck",
		"NotFoundException",
	} {
		notFoundCodes[code] = true
	}
}

// recordSetExists looks up a record set by the "<zone id>:<name>:<type>" ID
// its apply records.
func recordSetExists(p *Provider, ctx context.Context, id string) (bool, error) {
	parts := strings.SplitN(id, ":", 3)
	if len(parts) != 3 {
		return true, nil // Not an ID we can look up; keep it.
	}
	zone, name, typ := parts[0], parts[1], parts[2]
	out, err := p.route53Client.ListResourceRecordSets(ctx, &route53.ListResourceRecordSetsInput{
		HostedZoneId:    &zone,
		StartRecordName: &name,
		StartRecordType: r53types.RRType(typ),
		MaxItems:        aws.Int32(1),
	})
	if ok, err := found(err); !ok || err != nil {
		return ok, err
	}
	want := strings.TrimSuffix(strings.ToLower(name), ".")
	for _, rs := range out.ResourceRecordSets {
		got := strings.TrimSuffix(strings.ToLower(aws.ToString(rs.Name)), ".")
		if got == want && string(rs.Type) == typ {
			return true, nil
		}
	}
	return false, nil
}
