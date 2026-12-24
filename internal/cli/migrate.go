package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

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
)

func init() {
	migrateCmd.Flags().StringVar(&migrateStateFile, "state-file", "", "Terraform state file to read (default <tf-dir>/terraform.tfstate)")
	migrateCmd.Flags().BoolVar(&migrateForce, "force", false, "Replace the current state even if it already holds resources")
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

func runMigrate(cmd *cobra.Command, args []string) error {
	tfDir := "."
	if len(args) > 0 {
		tfDir = args[0]
	}
	tfState, statePath, err := readTerraformState(tfDir)
	if err != nil {
		return err
	}

	fmt.Printf("Found Terraform state %s: version=%d serial=%d lineage=%s\n",
		statePath, tfState.Version, tfState.Serial, tfState.Lineage)
	fmt.Printf("Resources: %d\n", len(tfState.Resources))

	// The migrated state goes where every other command reads it: the
	// configured backend, in the current workspace.
	ctx := cmd.Context()
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	if err := os.MkdirAll(picklrDir(), 0755); err != nil {
		return fmt.Errorf("failed to create .picklr directory: %w", err)
	}
	stateMgr, err := openState(ctx, wd, eval.NewEvaluator(wd), nil)
	if err != nil {
		return err
	}
	unlock, err := lockState(stateMgr)
	if err != nil {
		return err
	}
	defer unlock()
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
	for k, v := range tfState.Outputs {
		migrated.Outputs[k] = v.Value
	}

	converted := 0
	for _, res := range tfState.Resources {
		if res.Mode != "managed" {
			continue
		}

		providerName := mapTFProvider(res.Provider)
		resourceType := mapTFResourceType(res.Type, providerName)

		for i, inst := range res.Instances {
			name := res.Name
			if len(res.Instances) > 1 {
				name = fmt.Sprintf("%s-%d", res.Name, i)
			}
			outputs := inst.Attributes
			if outputs == nil {
				outputs = map[string]any{}
			}
			migrated.Resources = append(migrated.Resources, &ir.ResourceState{
				Type:     resourceType,
				Name:     name,
				Provider: providerName,
				Inputs:   map[string]any{},
				Outputs:  outputs,
			})
			converted++
		}
	}

	if err := stateMgr.Write(ctx, migrated); err != nil {
		return fmt.Errorf("failed to write state: %w", err)
	}

	fmt.Printf("\nMigration complete! Converted %d resources into workspace %q\n", converted, currentWorkspace())
	fmt.Println("\nNext steps:")
	fmt.Println("  1. Write corresponding PKL configuration in main.pkl")
	fmt.Println("  2. Run 'picklr plan' to verify no changes are needed")
	fmt.Println("  3. If plan shows changes, adjust your PKL config to match")
	return nil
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
