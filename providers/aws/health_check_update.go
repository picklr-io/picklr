package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/route53/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// healthCheckRemovals names the health check settings removed from the
// configuration that UpdateHealthCheck can't clear (the IP address and
// port), so removing them replaces the health check.
func healthCheckRemovals(prior, desired []byte) []string {
	var a, b HealthCheckConfig
	if json.Unmarshal(prior, &a) != nil || json.Unmarshal(desired, &b) != nil {
		return nil
	}
	var forced []string
	if a.IPAddress != "" && b.IPAddress == "" {
		forced = append(forced, "ip_address")
	}
	if a.Port != 0 && b.Port == 0 {
		forced = append(forced, "port")
	}
	return forced
}

// updateHealthCheck changes a health check's endpoint (IP address, domain
// name, port, path) and failure threshold with UpdateHealthCheck, keeping
// its ID, so records and alarms that use it keep working. A removed domain
// name or path is reset.
func (p *Provider) updateHealthCheck(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired HealthCheckConfig
	var state HealthCheckState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &route53.UpdateHealthCheckInput{
		HealthCheckId:    &state.ID,
		FailureThreshold: aws.Int32(int32(desired.FailureThreshold)),
		IPAddress:        optional(desired.IPAddress),
		ResourcePath:     optional(desired.ResourcePath),
	}
	if desired.Port != 0 {
		input.Port = aws.Int32(int32(desired.Port))
	}
	if desired.FullyQualifiedDomainName != "" {
		input.FullyQualifiedDomainName = &desired.FullyQualifiedDomainName
	}
	if prior.ResourcePath != "" && desired.ResourcePath == "" {
		input.ResetElements = append(input.ResetElements, types.ResettableElementNameResourcePath)
	}
	if prior.FullyQualifiedDomainName != "" && desired.FullyQualifiedDomainName == "" {
		input.ResetElements = append(input.ResetElements, types.ResettableElementNameFullyQualifiedDomainName)
	}
	if _, err := p.route53Client.UpdateHealthCheck(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update health check: %w", err)
	}
	return unchanged(req)
}

// readHealthCheckInputs reads a health check's live endpoint and failure
// threshold.
func readHealthCheckInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.route53Client.GetHealthCheck(ctx, &route53.GetHealthCheckInput{HealthCheckId: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if out.HealthCheck == nil || out.HealthCheck.HealthCheckConfig == nil {
		return nil, nil
	}
	c := out.HealthCheck.HealthCheckConfig
	live := map[string]any{
		"failure_threshold": aws.ToInt32(c.FailureThreshold),
	}
	for key, v := range map[string]string{
		"ip_address":                  aws.ToString(c.IPAddress),
		"resource_path":               aws.ToString(c.ResourcePath),
		"fully_qualified_domain_name": aws.ToString(c.FullyQualifiedDomainName),
	} {
		if !hasReference(inputs[key]) {
			live[key] = unlessDefault(v, "", inputs[key])
		}
	}
	// Route53 fills in a default port for the type; compare it only when configured.
	if inputs["port"] != nil {
		live["port"] = aws.ToInt32(c.Port)
	}
	return live, nil
}
