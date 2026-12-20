package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/route53/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type HostedZoneConfig struct {
	Name    string `json:"name"`
	Comment string `json:"comment"`
}

type HostedZoneState struct {
	Name   string `json:"name"`
	ID     string `json:"id"`
	ZoneID string `json:"zone_id"` // ID without prefix
}

type RecordSetConfig struct {
	Name    string       `json:"name"`
	Type    string       `json:"type"`
	TTL     int          `json:"ttl"`
	ZoneID  string       `json:"zone_id"`
	Records []string     `json:"records"`
	Alias   *AliasTarget `json:"alias"`
}

type AliasTarget struct {
	DNSName              string `json:"dnsName"`
	HostedZoneID         string `json:"hostedZoneId"`
	EvaluateTargetHealth bool   `json:"evaluateTargetHealth"`
}

type RecordSetState struct {
	Name string `json:"name"`
	ID   string `json:"id"` // Unique identifier (ZoneID + Name + Type)
}

func (p *Provider) applyHostedZone(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior HostedZoneState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			_, err := p.route53Client.DeleteHostedZone(ctx, &route53.DeleteHostedZoneInput{
				Id: &prior.ID,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete hosted zone: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired HostedZoneConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	callerRef := fmt.Sprintf("picklr-%d", time.Now().UnixNano())
	input := &route53.CreateHostedZoneInput{
		Name:            &desired.Name,
		CallerReference: &callerRef,
	}
	if desired.Comment != "" {
		input.HostedZoneConfig = &types.HostedZoneConfig{Comment: &desired.Comment}
	}
	resp, err := p.route53Client.CreateHostedZone(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create hosted zone: %w", err)
	}

	newState := HostedZoneState{
		Name:   *resp.HostedZone.Name,
		ID:     *resp.HostedZone.Id,
		ZoneID: *resp.HostedZone.Id, // Usually /hostedzone/ID, but often treated as ID
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyRecordSet(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior RecordSetState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if err := p.deleteRecordSet(ctx, prior.ID); err != nil {
			return nil, err
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired RecordSetConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	var resourceRecords []types.ResourceRecord
	for _, r := range desired.Records {
		resourceRecords = append(resourceRecords, types.ResourceRecord{
			Value: func(s string) *string { return &s }(r),
		})
	}

	recordSet := &types.ResourceRecordSet{
		Name:            &desired.Name,
		Type:            types.RRType(desired.Type),
		ResourceRecords: resourceRecords,
	}

	if desired.Alias != nil {
		recordSet.AliasTarget = &types.AliasTarget{
			DNSName:              &desired.Alias.DNSName,
			HostedZoneId:         &desired.Alias.HostedZoneID,
			EvaluateTargetHealth: desired.Alias.EvaluateTargetHealth,
		}
	} else {
		recordSet.TTL = func(i int64) *int64 { return &i }(int64(desired.TTL))
	}

	input := &route53.ChangeResourceRecordSetsInput{
		HostedZoneId: &desired.ZoneID,
		ChangeBatch: &types.ChangeBatch{
			Changes: []types.Change{
				{
					Action:            types.ChangeActionUpsert,
					ResourceRecordSet: recordSet,
				},
			},
		},
	}

	_, err := p.route53Client.ChangeResourceRecordSets(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to upsert record set: %w", err)
	}

	newState := RecordSetState{
		Name: desired.Name,
		ID:   fmt.Sprintf("%s:%s:%s", desired.ZoneID, desired.Name, desired.Type),
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type HealthCheckConfig struct {
	IPAddress                string `json:"ip_address"`
	Port                     int    `json:"port"`
	Type                     string `json:"type"`
	ResourcePath             string `json:"resource_path"`
	FullyQualifiedDomainName string `json:"fully_qualified_domain_name"`
	FailureThreshold         int    `json:"failure_threshold"`
}

type HealthCheckState struct {
	ID string `json:"id"`
}

func (p *Provider) applyHealthCheck(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior HealthCheckState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			_, err := p.route53Client.DeleteHealthCheck(ctx, &route53.DeleteHealthCheckInput{
				HealthCheckId: &prior.ID,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete health check: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired HealthCheckConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	callerRef := fmt.Sprintf("picklr-%d", time.Now().UnixNano())
	input := &route53.CreateHealthCheckInput{
		CallerReference: &callerRef,
		HealthCheckConfig: &types.HealthCheckConfig{
			Type:                     types.HealthCheckType(desired.Type),
			FailureThreshold:         func(i int32) *int32 { return &i }(int32(desired.FailureThreshold)),
			FullyQualifiedDomainName: &desired.FullyQualifiedDomainName,
			IPAddress:                &desired.IPAddress,
			Port:                     func(i int32) *int32 { return &i }(int32(desired.Port)),
			ResourcePath:             &desired.ResourcePath,
		},
	}
	// Basic validation normalization
	if desired.IPAddress == "" {
		input.HealthCheckConfig.IPAddress = nil
	}
	if desired.FullyQualifiedDomainName == "" {
		input.HealthCheckConfig.FullyQualifiedDomainName = nil
	}
	if desired.ResourcePath == "" {
		input.HealthCheckConfig.ResourcePath = nil
	}
	if desired.Port == 0 {
		input.HealthCheckConfig.Port = nil
	}

	resp, err := p.route53Client.CreateHealthCheck(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create health check: %w", err)
	}

	newState := HealthCheckState{
		ID: *resp.HealthCheck.Id,
	}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// deleteRecordSet removes the record set identified by "zoneID:name:type". A
// DELETE change must repeat the record exactly, so it is read back first.
// lookupRecordSet finds a record set by its state ID (zone:name:type), or
// returns nil when it no longer exists.
func (p *Provider) lookupRecordSet(ctx context.Context, id string) (string, *types.ResourceRecordSet, error) {
	parts := strings.SplitN(id, ":", 3)
	if len(parts) != 3 {
		return "", nil, nil
	}
	zoneID, name, rrType := parts[0], parts[1], parts[2]
	out, err := p.route53Client.ListResourceRecordSets(ctx, &route53.ListResourceRecordSetsInput{
		HostedZoneId:    &zoneID,
		StartRecordName: &name,
		StartRecordType: types.RRType(rrType),
		MaxItems:        aws.Int32(1),
	})
	if err != nil {
		var nf *types.NoSuchHostedZone
		if errors.As(err, &nf) {
			return "", nil, nil
		}
		return "", nil, fmt.Errorf("failed to read record set: %w", err)
	}
	if len(out.ResourceRecordSets) == 0 {
		return "", nil, nil
	}
	rs := out.ResourceRecordSets[0]
	if !strings.EqualFold(strings.TrimSuffix(aws.ToString(rs.Name), "."), strings.TrimSuffix(name, ".")) || string(rs.Type) != rrType {
		return "", nil, nil
	}
	return zoneID, &rs, nil
}

func (p *Provider) deleteRecordSet(ctx context.Context, id string) error {
	zoneID, rs, err := p.lookupRecordSet(ctx, id)
	if err != nil || rs == nil {
		return err // nil when already gone
	}
	_, err = p.route53Client.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{
		HostedZoneId: &zoneID,
		ChangeBatch: &types.ChangeBatch{Changes: []types.Change{{
			Action:            types.ChangeActionDelete,
			ResourceRecordSet: rs,
		}}},
	})
	if err != nil {
		return fmt.Errorf("failed to delete record set: %w", err)
	}
	return nil
}
