package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/state"
	"github.com/spf13/cobra"
)

var migrateCmd = &cobra.Command{
	Use:   "migrate-from-terraform [tf-dir]",
	Short: "Migrate from Terraform to Picklr",
	Long: `Converts Terraform state to Picklr state format.

This command reads a Terraform state file (terraform.tfstate in tf-dir, or
--state-file) and converts it to Picklr state.

Note: This performs a best-effort conversion. You will still need to write
the corresponding PKL configuration manually, but the state conversion
ensures Picklr will manage the existing resources without recreating them.

The state is written through the configured backend, in the current
workspace, under the state lock. A state that already holds resources is
left alone unless --force is given.

Example:
  picklr migrate-from-terraform .
  picklr migrate-from-terraform /path/to/terraform/project
  picklr migrate-from-terraform --state-file ./terraform.tfstate`,
	RunE: runMigrate,
}

// TerraformState represents the Terraform state file format.
type TerraformState struct {
	Version          int                 `json:"version"`
	TerraformVersion string              `json:"terraform_version"`
	Serial           int                 `json:"serial"`
	Lineage          string              `json:"lineage"`
	Outputs          map[string]TFOutput `json:"outputs"`
	Resources        []TFResource        `json:"resources"`
}

// TFOutput represents a Terraform state output.
type TFOutput struct {
	Value any    `json:"value"`
	Type  string `json:"type"`
}

// TFResource represents a Terraform state resource.
type TFResource struct {
	Module    string       `json:"module"`
	Mode      string       `json:"mode"` // "managed" or "data"
	Type      string       `json:"type"`
	Name      string       `json:"name"`
	Provider  string       `json:"provider"`
	Instances []TFInstance `json:"instances"`
}

// TFInstance represents a Terraform resource instance.
type TFInstance struct {
	IndexKey      any            `json:"index_key"`
	SchemaVersion int            `json:"schema_version"`
	Attributes    map[string]any `json:"attributes"`
	Private       string         `json:"private"`
	Dependencies  []string       `json:"dependencies"`
}

// migrateStateFile and migrateForce are migrate-from-terraform's flags: the
// Terraform state to read, and whether to replace a state that already
// holds resources.
var (
	migrateStateFile string
	migrateForce     bool
	migrateDryRun    bool
	migrateJSON      bool
)

func init() {
	migrateCmd.Flags().StringVar(&migrateStateFile, "state-file", "", "Terraform state file to read (default <tf-dir>/terraform.tfstate)")
	migrateCmd.Flags().BoolVar(&migrateForce, "force", false, "Replace the current state even if it already holds resources")
	migrateCmd.Flags().BoolVar(&migrateDryRun, "dry-run", false, "Print what would be recorded, without writing state or taking the lock")
	migrateCmd.Flags().BoolVar(&migrateJSON, "json", false, "Print the result as JSON")
}

// readTerraformState reads the Terraform state named by --state-file, or
// terraform.tfstate in tfDir.
func readTerraformState(tfDir string) (*TerraformState, string, error) {
	statePath := migrateStateFile
	if statePath == "" {
		statePath = filepath.Join(tfDir, "terraform.tfstate")
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		return nil, statePath, fmt.Errorf("failed to read terraform state from %s: %w", statePath, err)
	}
	var tfState TerraformState
	if err := json.Unmarshal(data, &tfState); err != nil {
		return nil, statePath, fmt.Errorf("failed to parse terraform state %s: %w", statePath, err)
	}
	return &tfState, statePath, nil
}

// migrateResult is migrate-from-terraform --json's output.
type migrateResult struct {
	DryRun       bool               `json:"dry_run"`
	StateFile    string             `json:"state_file"`
	Workspace    string             `json:"workspace"`
	Serial       int                `json:"serial"`
	Lineage      string             `json:"lineage"`
	Resources    []migratedResource `json:"resources"`
	Unconfigured []string           `json:"unconfigured"`
	Outputs      []string           `json:"outputs"`
}

// migratedResource is one resource a migration records.
type migratedResource struct {
	Address    string `json:"address"`
	Type       string `json:"type"`
	Provider   string `json:"provider"`
	TFAddress  string `json:"terraform_address"`
	Configured bool   `json:"configured"`
}

func runMigrate(cmd *cobra.Command, args []string) error {
	tfDir := "."
	if len(args) > 0 {
		tfDir = args[0]
	}
	tfState, statePath, err := readTerraformState(tfDir)
	if err != nil {
		return err
	}
	out := cliOutput()
	if migrateJSON {
		out = io.Discard
	}

	fmt.Fprintf(out, "Found Terraform state %s: version=%d serial=%d lineage=%s\n",
		statePath, tfState.Version, tfState.Serial, tfState.Lineage)
	fmt.Fprintf(out, "Resources: %d\n", len(tfState.Resources))

	// The migrated state goes where every other command reads it: the
	// configured backend, in the current workspace.
	ctx := cmd.Context()
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	if !migrateDryRun {
		if err := os.MkdirAll(picklrDir(), 0755); err != nil {
			return fmt.Errorf("failed to create .picklr directory: %w", err)
		}
	}
	evaluator := eval.NewEvaluator(wd)
	cfg, err := migrateConfig(ctx, wd, evaluator)
	if err != nil {
		return err
	}
	stateMgr, err := openState(ctx, wd, evaluator, cfg)
	if err != nil {
		return err
	}
	if !migrateDryRun {
		unlock, err := lockState(cmd.Context(), stateMgr)
		if err != nil {
			return err
		}
		defer unlock()
	}
	current, err := stateMgr.Read(ctx)
	if err != nil {
		return fmt.Errorf("failed to read state: %w", err)
	}
	if n := len(current.Resources); n > 0 && !migrateForce {
		return fmt.Errorf("workspace %q already holds %d resource(s): migrating would replace them (use --force to replace the state anyway)", currentWorkspace(), n)
	}

	lineage := tfState.Lineage
	if lineage == "" {
		lineage = state.NewLineage()
	}
	// A serial above the current one, so plans saved against the state
	// being replaced are stale.
	serial := tfState.Serial
	if serial <= current.Serial {
		serial = current.Serial + 1
	}

	migrated := &ir.State{
		Version: 1,
		Serial:  serial,
		Lineage: lineage,
		Outputs: map[string]any{},
	}
	result := migrateResult{
		DryRun:       migrateDryRun,
		StateFile:    statePath,
		Workspace:    currentWorkspace(),
		Serial:       serial,
		Lineage:      lineage,
		Resources:    []migratedResource{},
		Unconfigured: []string{},
		Outputs:      []string{},
	}
	for k, v := range tfState.Outputs {
		migrated.Outputs[k] = v.Value
		result.Outputs = append(result.Outputs, k)
	}
	sort.Strings(result.Outputs)

	for _, res := range tfState.Resources {
		if res.Mode != "managed" {
			continue
		}

		providerName := mapTFProvider(res.Provider)
		resourceType := mapTFResourceType(res.Type, providerName)

		for i, inst := range res.Instances {
			name := migratedName(res.Name, inst.IndexKey, i, len(res.Instances))
			rs := &ir.ResourceState{
				Type:     resourceType,
				Name:     name,
				Provider: providerName,
				Inputs:   map[string]any{},
				Outputs:  inst.Attributes,
			}
			if rs.Outputs == nil {
				rs.Outputs = map[string]any{}
			}
			// A resource main.pkl configures records its configured
			// settings, so the first plan doesn't replace it.
			configured := configuredFor(cfg, rs.Address())
			if configured != nil {
				rs = engine.AdoptResource(configured, rs.Outputs)
			} else {
				result.Unconfigured = append(result.Unconfigured, rs.Address())
			}
			migrated.Resources = append(migrated.Resources, rs)
			result.Resources = append(result.Resources, migratedResource{
				Address:    rs.Address(),
				Type:       rs.Type,
				Provider:   rs.Provider,
				TFAddress:  tfAddress(res, inst, i),
				Configured: configured != nil,
			})
		}
	}

	if migrateDryRun {
		fmt.Fprintln(out)
		for _, r := range result.Resources {
			note := "configured"
			if !r.Configured {
				note = "not configured"
			}
			fmt.Fprintf(out, "  %s -> %s (%s)\n", r.TFAddress, r.Address, note)
		}
		fmt.Fprintf(out, "\nDry run: would convert %d resources into workspace %q; state not changed.\n", len(result.Resources), result.Workspace)
	} else {
		if err := stateMgr.Write(ctx, migrated); err != nil {
			return fmt.Errorf("failed to write state: %w", err)
		}
		fmt.Fprintf(out, "\nMigration complete! Converted %d resources into workspace %q\n", len(result.Resources), result.Workspace)
	}
	if len(result.Unconfigured) > 0 {
		fmt.Fprintf(out, "\nWarning: main.pkl doesn't configure %d migrated resource(s); the next plan deletes them unless you add them:\n", len(result.Unconfigured))
		for _, addr := range result.Unconfigured {
			fmt.Fprintf(out, "  %s\n", addr)
		}
	}
	if migrateJSON {
		return printJSON(result)
	}
	if migrateDryRun {
		return nil
	}
	fmt.Fprintln(out, "\nNext steps:")
	fmt.Fprintln(out, "  1. Write corresponding PKL configuration in main.pkl (configured resources record its settings)")
	fmt.Fprintln(out, "  2. Run 'picklr refresh' to read live values, then 'picklr plan' to check nothing changes")
	fmt.Fprintln(out, "  3. If plan shows changes, adjust your PKL config to match")
	return nil
}

// tfAddress is the Terraform address of a resource instance, with its
// module path: module.net.aws_vpc.main[0].
func tfAddress(res TFResource, inst TFInstance, i int) string {
	addr := res.Type + "." + res.Name
	if res.Module != "" {
		addr = res.Module + "." + addr
	}
	switch key := inst.IndexKey.(type) {
	case string:
		addr += fmt.Sprintf("[%q]", key)
	case float64:
		addr += fmt.Sprintf("[%d]", int(key))
	default:
		if len(res.Instances) > 1 {
			addr += fmt.Sprintf("[%d]", i)
		}
	}
	return addr
}

// migrateConfig loads main.pkl when there is one: migrated resources it
// configures record their settings. Without it every resource is recorded
// from Terraform's attributes alone.
func migrateConfig(ctx context.Context, wd string, evaluator *eval.Evaluator) (*ir.Config, error) {
	if _, err := os.Stat(filepath.Join(wd, "main.pkl")); err != nil {
		return nil, nil
	}
	cfg, err := evaluator.LoadConfig(ctx, "main.pkl", externalProps)
	if err != nil {
		return nil, fmt.Errorf("failed to load config: %w", err)
	}
	return cfg, nil
}

// configuredFor returns the configured resource at addr, or nil.
func configuredFor(cfg *ir.Config, addr string) *ir.Resource {
	if cfg == nil {
		return nil
	}
	res, err := engine.ConfiguredResource(cfg, addr)
	if err != nil {
		return nil
	}
	return res
}

// migratedName names a Terraform resource instance the way Picklr names
// expanded instances: name["key"] for for_each, name[i] for count. A lone
// instance without an index key keeps the bare name.
func migratedName(name string, indexKey any, i, instances int) string {
	switch key := indexKey.(type) {
	case string:
		return fmt.Sprintf("%s[%q]", name, key)
	case float64:
		return fmt.Sprintf("%s[%d]", name, int(key))
	}
	if instances > 1 {
		return fmt.Sprintf("%s[%d]", name, i)
	}
	return name
}

// mapTFProvider maps a Terraform provider string to Picklr provider name.
func mapTFProvider(tfProvider string) string {
	// Terraform provider format: registry.terraform.io/hashicorp/aws
	parts := strings.Split(tfProvider, "/")
	name := parts[len(parts)-1]
	// Strip brackets like [\"registry.terraform.io/hashicorp/aws\"]
	name = strings.Trim(name, "[]\"")
	switch name {
	case "aws":
		return "aws"
	case "docker":
		return "docker"
	case "null":
		return "null"
	default:
		return name
	}
}

// mapTFResourceType maps a Terraform resource type to Picklr format.
func mapTFResourceType(tfType, provider string) string {
	// Terraform: aws_s3_bucket -> Picklr: aws:S3.Bucket
	typeMap := map[string]string{
		"aws_s3_bucket":               "aws:S3.Bucket",
		"aws_instance":                "aws:EC2.Instance",
		"aws_vpc":                     "aws:EC2.Vpc",
		"aws_subnet":                  "aws:EC2.Subnet",
		"aws_security_group":          "aws:EC2.SecurityGroup",
		"aws_iam_role":                "aws:IAM.Role",
		"aws_iam_policy":              "aws:IAM.Policy",
		"aws_lambda_function":         "aws:Lambda.Function",
		"aws_dynamodb_table":          "aws:DynamoDB.Table",
		"aws_db_instance":             "aws:RDS.Instance",
		"aws_sqs_queue":               "aws:SQS.Queue",
		"aws_sns_topic":               "aws:SNS.Topic",
		"aws_ecr_repository":          "aws:ECR.Repository",
		"aws_ecs_cluster":             "aws:ECS.Cluster",
		"aws_ecs_service":             "aws:ECS.Service",
		"aws_ecs_task_definition":     "aws:ECS.TaskDefinition",
		"aws_lb":                      "aws:ELBv2.LoadBalancer",
		"aws_lb_target_group":         "aws:ELBv2.TargetGroup",
		"aws_lb_listener":             "aws:ELBv2.Listener",
		"aws_route53_zone":            "aws:Route53.HostedZone",
		"aws_route53_record":          "aws:Route53.RecordSet",
		"aws_internet_gateway":        "aws:EC2.InternetGateway",
		"aws_nat_gateway":             "aws:EC2.NatGateway",
		"aws_eip":                     "aws:EC2.ElasticIP",
		"aws_route_table":             "aws:EC2.RouteTable",
		"aws_cloudwatch_log_group":    "aws:CloudWatch.LogGroup",
		"aws_cloudwatch_metric_alarm": "aws:CloudWatch.Alarm",
		"aws_kms_key":                 "aws:KMS.Key",
		"aws_secretsmanager_secret":   "aws:SecretsManager.Secret",
		"null_resource":               "null_resource",
		"docker_container":            "docker_container",
		"docker_image":                "docker_image",
		"docker_network":              "docker_network",
		"docker_volume":               "docker_volume",
	}

	if mapped, ok := typeMap[tfType]; ok {
		return mapped
	}

	// Best effort: convert underscore format to namespaced
	if provider == "aws" {
		return "aws:" + tfType
	}
	return tfType
}
