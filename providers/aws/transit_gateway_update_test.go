package aws

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/stretchr/testify/assert"
)

func TestTransitGatewayChangedOptions(t *testing.T) {
	prior := TransitGatewayConfig{DnsSupport: aws.Bool(true), AutoAcceptSharedAttachments: aws.Bool(true)}
	desired := TransitGatewayConfig{DnsSupport: aws.Bool(false), VpnEcmpSupport: aws.Bool(true)}
	assert.Equal(t, map[string]string{
		"dns_support":                    "disable",
		"vpn_ecmp_support":               "enable",
		"auto_accept_shared_attachments": "disable",
	}, desired.changedOptions(prior))
	assert.Nil(t, prior.requestOptions(prior))
}
