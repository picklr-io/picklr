package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	redshifttypes "github.com/aws/aws-sdk-go-v2/service/redshift/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type RedshiftClusterConfig struct {
	ClusterIdentifier      string            `json:"cluster_identifier"`
	NodeType               string            `json:"node_type"`
	ClusterType            string            `json:"cluster_type"`
	MasterUsername         string            `json:"master_username"`
	MasterUserPassword     string            `json:"master_user_password"`
	ClusterSubnetGroupName string            `json:"cluster_subnet_group_name"`
	DBName                 string            `json:"db_name"`
	NumberOfNodes          int32             `json:"number_of_nodes"`
	Tags                   map[string]string `json:"tags"`
}

type RedshiftClusterState struct {
	Identifier string `json:"identifier"`
}

func (p *Provider) applyRedshiftCluster(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior RedshiftClusterState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.Identifier != "" {
			_, err := p.redshiftClient.DeleteCluster(ctx, &redshift.DeleteClusterInput{
				ClusterIdentifier:        &prior.Identifier,
				SkipFinalClusterSnapshot: func(b bool) *bool { return &b }(true),
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete cluster: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired RedshiftClusterConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &redshift.CreateClusterInput{
		ClusterIdentifier:  &desired.ClusterIdentifier,
		NodeType:           &desired.NodeType,
		ClusterType:        &desired.ClusterType,
		MasterUsername:     &desired.MasterUsername,
		MasterUserPassword: &desired.MasterUserPassword,
	}

	if desired.DBName != "" {
		input.DBName = &desired.DBName
	}
	if desired.ClusterSubnetGroupName != "" {
		input.ClusterSubnetGroupName = &desired.ClusterSubnetGroupName
	}
	if desired.ClusterType == "multi-node" && desired.NumberOfNodes > 0 {
		input.NumberOfNodes = &desired.NumberOfNodes
	}
	// Tags not directly in Create call or different... check SDK.
	// CreateClusterInput has Tags.

	_, err := p.redshiftClient.CreateCluster(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create cluster: %w", err)
	}

	newState := RedshiftClusterState{Identifier: desired.ClusterIdentifier}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

type RedshiftSubnetGroupConfig struct {
	ClusterSubnetGroupName string            `json:"cluster_subnet_group_name"`
	Description            string            `json:"description"`
	SubnetIDs              []string          `json:"subnet_ids"`
	Tags                   map[string]string `json:"tags"`
}

type RedshiftSubnetGroupState struct {
	Name string `json:"name"`
}

func (p *Provider) applyRedshiftSubnetGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior RedshiftSubnetGroupState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Name != "" {
			_, err := p.redshiftClient.DeleteClusterSubnetGroup(ctx, &redshift.DeleteClusterSubnetGroupInput{
				ClusterSubnetGroupName: &prior.Name,
			})
			var nf *redshifttypes.ClusterSubnetGroupNotFoundFault
			if err != nil && !errors.As(err, &nf) {
				return nil, fmt.Errorf("failed to delete cluster subnet group: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired RedshiftSubnetGroupConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}
	description := desired.Description
	if description == "" {
		description = "Managed by picklr" // required by the API
	}
	input := &redshift.CreateClusterSubnetGroupInput{
		ClusterSubnetGroupName: &desired.ClusterSubnetGroupName,
		Description:            &description,
		SubnetIds:              desired.SubnetIDs,
	}
	for k, v := range desired.Tags {
		input.Tags = append(input.Tags, redshifttypes.Tag{Key: aws.String(k), Value: aws.String(v)})
	}
	if _, err := p.redshiftClient.CreateClusterSubnetGroup(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to create cluster subnet group: %w", err)
	}
	stateJSON, _ := json.Marshal(RedshiftSubnetGroupState{Name: desired.ClusterSubnetGroupName})
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
