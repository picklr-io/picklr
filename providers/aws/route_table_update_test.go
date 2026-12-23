package aws

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/stretchr/testify/assert"
)

func TestRouteChanges(t *testing.T) {
	live := []RouteConfig{
		{DestinationCidrBlock: "0.0.0.0/0", GatewayID: aws.String("igw-1")},
		{DestinationCidrBlock: "10.1.0.0/16", NatGatewayID: aws.String("nat-1")},
		{DestinationCidrBlock: "10.2.0.0/16", GatewayID: aws.String("igw-1")},
	}
	desired := []RouteConfig{
		{DestinationCidrBlock: "0.0.0.0/0", GatewayID: aws.String("igw-1")},
		{DestinationCidrBlock: "10.1.0.0/16", NatGatewayID: aws.String("nat-2")},
		{DestinationCidrBlock: "10.3.0.0/16", GatewayID: aws.String("igw-1")},
	}
	create, replace, remove := routeChanges(live, desired)
	assert.Equal(t, []RouteConfig{desired[2]}, create)
	assert.Equal(t, []RouteConfig{desired[1]}, replace)
	assert.Equal(t, []string{"10.2.0.0/16"}, remove)
	assert.True(t, sameRoutes(live, []RouteConfig{live[2], live[0], live[1]}))
	assert.False(t, sameRoutes(live, desired))
}
