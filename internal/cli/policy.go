package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/spf13/cobra"
)

var (
	policyFile string
)

var policyCmd = &cobra.Command{
	Use:   "policy-check [plan-file]",
	Short: "Check a plan against policy rules",
	Long: `Evaluates a saved plan against policy rules defined in a JSON policy file.

Policy rules can enforce constraints like:
  - No public S3 buckets
  - All resources must have tags
  - Prevent deletion of critical resources
  - Restrict allowed resource types

Example policy file:
  {
    "rules": [
      {
        "name": "no-public-s3",
        "description": "S3 buckets must not have public-read ACL",
        "resource_type": "aws:S3.Bucket",
        "condition": "property_not_equals",
        "property": "acl",
        "value": "public-read",
        "severity": "error"
      }
    ]
  }`,
	Args: cobra.ExactArgs(1),
	RunE: runPolicyCheck,
}

func init() {
	policyCmd.Flags().StringVarP(&policyFile, "policy", "p", ".picklr/policies.json", "Path to policy file")
	policyCmd.Flags().BoolVar(&policyJSON, "json", false, "Print the violations and counts as JSON (exit status 1 still marks errors)")
}

// policyJSON is policy-check --json.
var policyJSON bool

// policyViolationJSON is one violation in policy-check --json.
type policyViolationJSON struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Address  string `json:"address"`
	Message  string `json:"message"`
}

// isPolicyError says whether a violation of rule fails the check: severity
// error, or none given.
func isPolicyError(rule PolicyRule) bool {
	s := strings.ToLower(rule.Severity)
	return s == "" || s == "error"
}

// PolicyFile represents a collection of policy rules.
type PolicyFile struct {
	Rules []PolicyRule `json:"rules"`
}

// PolicyRule defines a single policy check.
type PolicyRule struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ResourceType string `json:"resource_type"` // empty = all types
	Condition    string `json:"condition"`     // deny_action, property_equals, property_not_equals, require_property
	Property     string `json:"property"`      // a key, or a dotted path into nested values (tags.Name)
	Value        string `json:"value"`
	Severity     string `json:"severity"` // "error", "warning"
	// Type and Action are the spellings the CI/CD docs use for Condition
	// and, with deny_action, Value.
	Type   string `json:"type"`
	Action string `json:"action"`
}

// policyConditions are the conditions a rule can use.
var policyConditions = []string{"deny_action", "property_equals", "property_not_equals", "require_property"}

// condition is the rule's condition, from condition or type.
func (r PolicyRule) condition() string {
	if r.Condition != "" {
		return r.Condition
	}
	return r.Type
}

// value is what the rule compares with: value, or action for deny_action.
func (r PolicyRule) value() string {
	if r.Value == "" && r.condition() == "deny_action" {
		return r.Action
	}
	return r.Value
}

// validatePolicies rejects rules that would silently check nothing.
func validatePolicies(policies *PolicyFile) error {
	for i, r := range policies.Rules {
		name := r.Name
		if name == "" {
			name = fmt.Sprintf("#%d", i+1)
		}
		if !slices.Contains(policyConditions, r.condition()) {
			return fmt.Errorf("policy rule %s: unknown condition %q (want one of %s)", name, r.condition(), strings.Join(policyConditions, ", "))
		}
		if r.condition() != "deny_action" && r.Property == "" {
			return fmt.Errorf("policy rule %s: %s needs a property", name, r.condition())
		}
		if r.condition() == "deny_action" && r.value() == "" {
			return fmt.Errorf("policy rule %s: deny_action needs an action (CREATE, UPDATE, DELETE or REPLACE)", name)
		}
	}
	return nil
}

// propertyValue looks up a property by key or, failing that, by a dotted
// path into nested maps (tags.Name).
func propertyValue(props map[string]any, path string) (any, bool) {
	if v, ok := props[path]; ok {
		return v, true
	}
	var cur any = props
	for _, part := range strings.Split(path, ".") {
		switch m := cur.(type) {
		case map[string]any:
			v, ok := m[part]
			if !ok {
				return nil, false
			}
			cur = v
		case map[any]any:
			v, ok := m[part]
			if !ok {
				return nil, false
			}
			cur = v
		default:
			return nil, false
		}
	}
	return cur, true
}

// PolicyViolation represents a policy check failure.
type PolicyViolation struct {
	Rule     PolicyRule
	Resource string
	Message  string
}

func runPolicyCheck(cmd *cobra.Command, args []string) error {
	planFile := args[0]

	// Load plan
	planData, err := os.ReadFile(planFile)
	if err != nil {
		return fmt.Errorf("failed to read plan file: %w", err)
	}
	if planData, err = decodePlanFile(planFile, planData); err != nil {
		return err
	}

	var plan ir.Plan
	if err := json.Unmarshal(planData, &plan); err != nil {
		return fmt.Errorf("failed to parse plan: %w", err)
	}

	// Load policies
	policyData, err := os.ReadFile(policyFile)
	if err != nil {
		return fmt.Errorf("failed to read policy file %s: %w", policyFile, err)
	}

	var policies PolicyFile
	if err := json.Unmarshal(policyData, &policies); err != nil {
		return fmt.Errorf("failed to parse policy file: %w", err)
	}

	if err := validatePolicies(&policies); err != nil {
		return err
	}

	// Evaluate policies
	violations := evaluatePolicies(&plan, &policies)

	// Report results
	errors := 0
	warnings := 0
	report := make([]policyViolationJSON, 0, len(violations))
	for _, v := range violations {
		severity := "warning"
		if isPolicyError(v.Rule) {
			severity = "error"
			errors++
		} else {
			warnings++
		}
		report = append(report, policyViolationJSON{Rule: v.Rule.Name, Severity: severity, Address: v.Resource, Message: v.Message})
		if policyJSON {
			continue
		}
		if severity == "error" {
			fmt.Printf("%s[ERROR]%s %s: %s\n", colorize("\033[31m"), colorize("\033[0m"), v.Rule.Name, v.Message)
		} else {
			fmt.Printf("%s[WARN]%s %s: %s\n", colorize("\033[33m"), colorize("\033[0m"), v.Rule.Name, v.Message)
		}
	}

	if policyJSON {
		if err := printJSON(struct {
			Violations []policyViolationJSON `json:"violations"`
			Errors     int                   `json:"errors"`
			Warnings   int                   `json:"warnings"`
			Passed     bool                  `json:"passed"`
		}{report, errors, warnings, errors == 0}); err != nil {
			return err
		}
	} else {
		fmt.Printf("\nPolicy check complete: %d error(s), %d warning(s)\n", errors, warnings)
	}

	if errors > 0 {
		return fmt.Errorf("policy check failed with %d error(s)", errors)
	}
	return nil
}

func evaluatePolicies(plan *ir.Plan, policies *PolicyFile) []PolicyViolation {
	var violations []PolicyViolation

	for _, rule := range policies.Rules {
		for _, change := range plan.Changes {
			// Check if rule applies to this resource type
			if rule.ResourceType != "" {
				resourceType := ""
				if change.Desired != nil {
					resourceType = change.Desired.Type
				} else if change.Prior != nil {
					resourceType = change.Prior.Type
				}
				if resourceType != rule.ResourceType {
					continue
				}
			}

			value := rule.value()
			switch rule.condition() {
			case "deny_action":
				if strings.EqualFold(change.Action, value) {
					violations = append(violations, PolicyViolation{
						Rule:     rule,
						Resource: change.Address,
						Message:  fmt.Sprintf("Resource %s: action %s is denied by policy %q", change.Address, change.Action, rule.Description),
					})
				}

			case "property_equals":
				// The property must have the value; a missing property
				// doesn't.
				if change.Desired != nil {
					val, ok := propertyValue(change.Desired.Properties, rule.Property)
					if !ok || fmt.Sprintf("%v", val) != value {
						got := "unset"
						if ok {
							got = fmt.Sprintf("%v", val)
						}
						violations = append(violations, PolicyViolation{
							Rule:     rule,
							Resource: change.Address,
							Message:  fmt.Sprintf("Resource %s: property %s is %s, but policy %q requires %s", change.Address, rule.Property, got, rule.Description, value),
						})
					}
				}

			case "property_not_equals":
				// The property must not have the value.
				if change.Desired != nil {
					if val, ok := propertyValue(change.Desired.Properties, rule.Property); ok && fmt.Sprintf("%v", val) == value {
						violations = append(violations, PolicyViolation{
							Rule:     rule,
							Resource: change.Address,
							Message:  fmt.Sprintf("Resource %s: property %s=%v violates policy %q", change.Address, rule.Property, val, rule.Description),
						})
					}
				}

			case "require_property":
				if change.Desired != nil && (change.Action == "CREATE" || change.Action == "UPDATE" || change.Action == "REPLACE") {
					if _, ok := propertyValue(change.Desired.Properties, rule.Property); !ok {
						violations = append(violations, PolicyViolation{
							Rule:     rule,
							Resource: change.Address,
							Message:  fmt.Sprintf("Resource %s: missing required property %q per policy %q", change.Address, rule.Property, rule.Description),
						})
					}
				}
			}
		}
	}

	return violations
}
