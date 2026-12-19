package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	acmtypes "github.com/aws/aws-sdk-go-v2/service/acm/types"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/appconfig"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	athenatypes "github.com/aws/aws-sdk-go-v2/service/athena/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	cloudtrailtypes "github.com/aws/aws-sdk-go-v2/service/cloudtrail/types"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentity"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/globalaccelerator"
	gatypes "github.com/aws/aws-sdk-go-v2/service/globalaccelerator/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	sestypes "github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	waftypes "github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/aws/aws-sdk-go-v2/service/xray"
	xraytypes "github.com/aws/aws-sdk-go-v2/service/xray/types"
)

// apiGatewayARN builds an API Gateway resource ARN, which has no account:
// arn:<partition>:apigateway:<region>::<path>.
func apiGatewayARN(path func(s stateAttrs) (string, error)) func(*Provider, context.Context, stateAttrs) (string, error) {
	return func(p *Provider, _ context.Context, s stateAttrs) (string, error) {
		rest, err := path(s)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("arn:%s:apigateway:%s::%s", partition(p.region), p.region, rest), nil
	}
}

// stateFormat substitutes state attributes into format, failing when one is
// not recorded.
func stateFormat(format string, keys ...string) func(s stateAttrs) (string, error) {
	return func(s stateAttrs) (string, error) {
		vals := make([]any, len(keys))
		for i, k := range keys {
			v := s.get(k)
			if v == "" {
				return "", fmt.Errorf("no %s recorded in state; can't update tags", k)
			}
			vals[i] = v
		}
		return fmt.Sprintf(format, vals...), nil
	}
}

// arnFromStateKeys is arnFromState for resources named by several attributes.
func arnFromStateKeys(service, format string, keys ...string) func(*Provider, context.Context, stateAttrs) (string, error) {
	return func(p *Provider, ctx context.Context, s stateAttrs) (string, error) {
		rest, err := stateFormat(format, keys...)(s)
		if err != nil {
			return "", err
		}
		account, err := p.account(ctx)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("arn:%s:%s:%s:%s:%s", partition(p.region), service, p.region, account, rest), nil
	}
}

// Tag updaters for edge, identity and integration resources.
func init() {
	acmCert := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.acmClient.AddTagsToCertificate(ctx, &acm.AddTagsToCertificateInput{CertificateArn: &arn,
				Tags: tagList(tags, func(k, v string) acmtypes.Tag { return acmtypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			tags := make([]acmtypes.Tag, len(keys))
			for i, k := range keys {
				tags[i] = acmtypes.Tag{Key: aws.String(k)}
			}
			_, err := p.acmClient.RemoveTagsFromCertificate(ctx, &acm.RemoveTagsFromCertificateInput{CertificateArn: &arn, Tags: tags})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.acmClient.ListTagsForCertificate(ctx, &acm.ListTagsForCertificateInput{CertificateArn: &arn})
			if err != nil {
				return nil, err
			}
			return tagMap(out.Tags, func(t acmtypes.Tag) *string { return t.Key }, func(t acmtypes.Tag) *string { return t.Value }), nil
		},
	}

	apiTags := tagger{
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.apigatewayv2Client.TagResource(ctx, &apigatewayv2.TagResourceInput{ResourceArn: &arn, Tags: tags})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.apigatewayv2Client.UntagResource(ctx, &apigatewayv2.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.apigatewayv2Client.GetTags(ctx, &apigatewayv2.GetTagsInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return out.Tags, nil
		},
	}
	api, stage, domain := apiTags, apiTags, apiTags
	api.resolve = apiGatewayARN(stateFormat("/apis/%s", "apiId"))
	stage.resolve = apiGatewayARN(stateFormat("/apis/%s/stages/%s", "apiId", "stageName"))
	domain.resolve = apiGatewayARN(stateFormat("/domainnames/%s", "domainName"))

	appconfigTags := tagger{
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.appconfigClient.TagResource(ctx, &appconfig.TagResourceInput{ResourceArn: &arn, Tags: tags})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.appconfigClient.UntagResource(ctx, &appconfig.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.appconfigClient.ListTagsForResource(ctx, &appconfig.ListTagsForResourceInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return out.Tags, nil
		},
	}
	app, env, profile := appconfigTags, appconfigTags, appconfigTags
	app.resolve = arnFromStateKeys("appconfig", "application/%s", "id")
	env.resolve = arnFromStateKeys("appconfig", "application/%s/environment/%s", "application_id", "id")
	profile.resolve = arnFromStateKeys("appconfig", "application/%s/configurationprofile/%s", "application_id", "id")

	workgroup := tagger{
		resolve: arnFromState("athena", "workgroup/%s", "name"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.athenaClient.TagResource(ctx, &athena.TagResourceInput{ResourceARN: &arn,
				Tags: tagList(tags, func(k, v string) athenatypes.Tag { return athenatypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.athenaClient.UntagResource(ctx, &athena.UntagResourceInput{ResourceARN: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			tags := map[string]string{}
			in := &athena.ListTagsForResourceInput{ResourceARN: &arn}
			for {
				out, err := p.athenaClient.ListTagsForResource(ctx, in)
				if err != nil {
					return nil, err
				}
				for k, v := range tagMap(out.Tags, func(t athenatypes.Tag) *string { return t.Key }, func(t athenatypes.Tag) *string { return t.Value }) {
					tags[k] = v
				}
				if aws.ToString(out.NextToken) == "" {
					return tags, nil
				}
				in.NextToken = out.NextToken
			}
		},
	}

	trail := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.cloudtrailClient.AddTags(ctx, &cloudtrail.AddTagsInput{ResourceId: &arn,
				TagsList: tagList(tags, func(k, v string) cloudtrailtypes.Tag {
					return cloudtrailtypes.Tag{Key: aws.String(k), Value: aws.String(v)}
				})})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			tags := make([]cloudtrailtypes.Tag, len(keys))
			for i, k := range keys {
				tags[i] = cloudtrailtypes.Tag{Key: aws.String(k)}
			}
			_, err := p.cloudtrailClient.RemoveTags(ctx, &cloudtrail.RemoveTagsInput{ResourceId: &arn, TagsList: tags})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.cloudtrailClient.ListTags(ctx, &cloudtrail.ListTagsInput{ResourceIdList: []string{arn}})
			if err != nil {
				return nil, err
			}
			tags := map[string]string{}
			for _, r := range out.ResourceTagList {
				for k, v := range tagMap(r.TagsList, func(t cloudtrailtypes.Tag) *string { return t.Key }, func(t cloudtrailtypes.Tag) *string { return t.Value }) {
					tags[k] = v
				}
			}
			return tags, nil
		},
	}

	userPool := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.cognitoIdpClient.TagResource(ctx, &cognitoidentityprovider.TagResourceInput{ResourceArn: &arn, Tags: tags})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.cognitoIdpClient.UntagResource(ctx, &cognitoidentityprovider.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.cognitoIdpClient.ListTagsForResource(ctx, &cognitoidentityprovider.ListTagsForResourceInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return out.Tags, nil
		},
	}

	identityPool := tagger{
		resolve: arnFromState("cognito-identity", "identitypool/%s", "identityPoolId"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.cognitoIdentityClient.TagResource(ctx, &cognitoidentity.TagResourceInput{ResourceArn: &arn, Tags: tags})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.cognitoIdentityClient.UntagResource(ctx, &cognitoidentity.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.cognitoIdentityClient.ListTagsForResource(ctx, &cognitoidentity.ListTagsForResourceInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return out.Tags, nil
		},
	}

	accelerator := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.globalacceleratorClient.TagResource(ctx, &globalaccelerator.TagResourceInput{ResourceArn: &arn,
				Tags: tagList(tags, func(k, v string) gatypes.Tag { return gatypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.globalacceleratorClient.UntagResource(ctx, &globalaccelerator.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.globalacceleratorClient.ListTagsForResource(ctx, &globalaccelerator.ListTagsForResourceInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return tagMap(out.Tags, func(t gatypes.Tag) *string { return t.Key }, func(t gatypes.Tag) *string { return t.Value }), nil
		},
	}

	sesTags := tagger{
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.sesv2Client.TagResource(ctx, &sesv2.TagResourceInput{ResourceArn: &arn,
				Tags: tagList(tags, func(k, v string) sestypes.Tag { return sestypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.sesv2Client.UntagResource(ctx, &sesv2.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			out, err := p.sesv2Client.ListTagsForResource(ctx, &sesv2.ListTagsForResourceInput{ResourceArn: &arn})
			if err != nil {
				return nil, err
			}
			return tagMap(out.Tags, func(t sestypes.Tag) *string { return t.Key }, func(t sestypes.Tag) *string { return t.Value }), nil
		},
	}
	identity, configSet := sesTags, sesTags
	identity.resolve = arnFromState("ses", "identity/%s", "emailIdentity")
	configSet.resolve = arnFromState("ses", "configuration-set/%s", "configurationSetName")

	waf := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.wafv2Client.TagResource(ctx, &wafv2.TagResourceInput{ResourceARN: &arn,
				Tags: tagList(tags, func(k, v string) waftypes.Tag { return waftypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.wafv2Client.UntagResource(ctx, &wafv2.UntagResourceInput{ResourceARN: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			tags := map[string]string{}
			in := &wafv2.ListTagsForResourceInput{ResourceARN: &arn}
			for {
				out, err := p.wafv2Client.ListTagsForResource(ctx, in)
				if err != nil {
					return nil, err
				}
				if out.TagInfoForResource != nil {
					for k, v := range tagMap(out.TagInfoForResource.TagList, func(t waftypes.Tag) *string { return t.Key }, func(t waftypes.Tag) *string { return t.Value }) {
						tags[k] = v
					}
				}
				if aws.ToString(out.NextMarker) == "" {
					return tags, nil
				}
				in.NextMarker = out.NextMarker
			}
		},
	}

	xrayTags := tagger{
		resolve: fromState("arn"),
		set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
			_, err := p.xrayClient.TagResource(ctx, &xray.TagResourceInput{ResourceARN: &arn,
				Tags: tagList(tags, func(k, v string) xraytypes.Tag { return xraytypes.Tag{Key: aws.String(k), Value: aws.String(v)} })})
			return err
		},
		remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
			_, err := p.xrayClient.UntagResource(ctx, &xray.UntagResourceInput{ResourceARN: &arn, TagKeys: keys})
			return err
		},
		list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
			tags := map[string]string{}
			in := &xray.ListTagsForResourceInput{ResourceARN: &arn}
			for {
				out, err := p.xrayClient.ListTagsForResource(ctx, in)
				if err != nil {
					return nil, err
				}
				for k, v := range tagMap(out.Tags, func(t xraytypes.Tag) *string { return t.Key }, func(t xraytypes.Tag) *string { return t.Value }) {
					tags[k] = v
				}
				if aws.ToString(out.NextToken) == "" {
					return tags, nil
				}
				in.NextToken = out.NextToken
			}
		},
	}

	registerTaggers(map[string]tagger{
		"aws:ACM.Certificate":                acmCert,
		"aws:APIGatewayV2.Api":               api,
		"aws:APIGatewayV2.Stage":             stage,
		"aws:APIGatewayV2.DomainName":        domain,
		"aws:AppConfig.Application":          app,
		"aws:AppConfig.Environment":          env,
		"aws:AppConfig.ConfigurationProfile": profile,
		"aws:Athena.Workgroup":               workgroup,
		"aws:CloudTrail.Trail":               trail,
		"aws:Cognito.UserPool":               userPool,
		"aws:Cognito.IdentityPool":           identityPool,
		"aws:GlobalAccelerator.Accelerator":  accelerator,
		"aws:SES.EmailIdentity":              identity,
		"aws:SES.ConfigurationSet":           configSet,
		"aws:WAFv2.WebACL":                   waf,
		"aws:WAFv2.IPSet":                    waf,
		"aws:WAFv2.RuleGroup":                waf,
		"aws:XRay.Group":                     xrayTags,
		"aws:XRay.SamplingRule":              xrayTags,
	})
}
