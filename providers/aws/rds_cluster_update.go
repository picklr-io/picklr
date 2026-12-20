package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateDBCluster changes a cluster's backup retention and windows, deletion
// protection and master password with ModifyDBCluster, applied immediately.
// Removed settings go back to AWS's defaults where it has one (one day of
// backups, no deletion protection); a removed window stays as it is. Tags
// change through the cluster's tagger (see withTags).
func (p *Provider) updateDBCluster(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired DBClusterConfig
	var state DBClusterState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &rds.ModifyDBClusterInput{
		DBClusterIdentifier: &state.Identifier,
		ApplyImmediately:    aws.Bool(true),
	}
	modify := false
	if !equalInt32(prior.BackupRetentionPeriod, desired.BackupRetentionPeriod) {
		input.BackupRetentionPeriod = desired.BackupRetentionPeriod
		if input.BackupRetentionPeriod == nil {
			input.BackupRetentionPeriod = aws.Int32(1)
		}
		modify = true
	}
	if desired.PreferredBackupWindow != "" && prior.PreferredBackupWindow != desired.PreferredBackupWindow {
		input.PreferredBackupWindow = &desired.PreferredBackupWindow
		modify = true
	}
	if desired.PreferredMaintenanceWindow != "" && prior.PreferredMaintenanceWindow != desired.PreferredMaintenanceWindow {
		input.PreferredMaintenanceWindow = &desired.PreferredMaintenanceWindow
		modify = true
	}
	if aws.ToBool(prior.DeletionProtection) != aws.ToBool(desired.DeletionProtection) {
		input.DeletionProtection = aws.Bool(aws.ToBool(desired.DeletionProtection))
		modify = true
	}
	if prior.MasterUserPassword != desired.MasterUserPassword {
		input.MasterUserPassword = &desired.MasterUserPassword
		modify = true
	}
	if modify {
		if _, err := p.rdsClient.ModifyDBCluster(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to modify DB cluster: %w", err)
		}
	}
	return unchanged(req)
}

// readDBClusterInputs reads a cluster's configured backup retention, windows
// and deletion protection.
func readDBClusterInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.rdsClient.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{DBClusterIdentifier: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.DBClusters) == 0 {
		return nil, nil
	}
	c := out.DBClusters[0]
	live := map[string]any{}
	// Optional settings are compared only when configured.
	if inputs["backup_retention_period"] != nil {
		live["backup_retention_period"] = aws.ToInt32(c.BackupRetentionPeriod)
	}
	if inputs["preferred_backup_window"] != nil {
		live["preferred_backup_window"] = aws.ToString(c.PreferredBackupWindow)
	}
	if inputs["preferred_maintenance_window"] != nil {
		live["preferred_maintenance_window"] = aws.ToString(c.PreferredMaintenanceWindow)
	}
	if inputs["deletion_protection"] != nil {
		live["deletion_protection"] = aws.ToBool(c.DeletionProtection)
	}
	return live, nil
}
