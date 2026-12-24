package cli

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPolicySemantics checks the conditions mean what the docs say.
func TestPolicySemantics(t *testing.T) {
	bucket := func(acl any) map[string]any {
		props := map[string]any{"tags": map[string]any{"Name": "logs"}}
		if acl != nil {
			props["acl"] = acl
		}
		return props
	}
	count := func(rule PolicyRule, action string, props map[string]any) int {
		t.Helper()
		policies := &PolicyFile{Rules: []PolicyRule{rule}}
		require.NoError(t, validatePolicies(policies))
		p := testPlanWithProps(action, "aws:S3.Bucket", "b", props)
		return len(evaluatePolicies(&p, policies))
	}

	notPublic := PolicyRule{Name: "no-public", Condition: "property_not_equals", Property: "acl", Value: "public-read"}
	assert.Equal(t, 1, count(notPublic, "CREATE", bucket("public-read")))
	assert.Equal(t, 0, count(notPublic, "CREATE", bucket("private")), "a private bucket passes no-public")
	assert.Equal(t, 0, count(notPublic, "CREATE", bucket(nil)))

	private := PolicyRule{Name: "private", Condition: "property_equals", Property: "acl", Value: "private"}
	assert.Equal(t, 0, count(private, "CREATE", bucket("private")))
	assert.Equal(t, 1, count(private, "CREATE", bucket("public-read")))
	assert.Equal(t, 1, count(private, "CREATE", bucket(nil)), "a missing property doesn't have the required value")

	nameTag := PolicyRule{Name: "name-tag", Condition: "require_property", Property: "tags.Name"}
	assert.Equal(t, 0, count(nameTag, "CREATE", bucket(nil)), "dotted paths reach nested values")
	assert.Equal(t, 1, count(nameTag, "REPLACE", map[string]any{"tags": map[string]any{}}))
}

// TestPolicyDocsSpelling checks the policy file from docs/ci-cd.md, which
// spells condition as type and deny_action's value as action.
func TestPolicyDocsSpelling(t *testing.T) {
	var policies PolicyFile
	require.NoError(t, json.Unmarshal([]byte(`{"rules": [
	  {"name": "no-public-buckets", "resource_type": "aws:S3.Bucket", "type": "property_not_equals", "property": "acl", "value": "public-read", "severity": "error"},
	  {"name": "no-destroy-prod", "type": "deny_action", "action": "DELETE", "severity": "error"}
	]}`), &policies))
	require.NoError(t, validatePolicies(&policies))

	p := testPlanWithProps("CREATE", "aws:S3.Bucket", "b", map[string]any{"acl": "public-read"})
	assert.Len(t, evaluatePolicies(&p, &policies), 1)
	p = testPlan("DELETE", "aws:S3.Bucket", "b")
	assert.Len(t, evaluatePolicies(&p, &policies), 1)
}

func TestValidatePolicies(t *testing.T) {
	for _, tc := range []struct {
		rule PolicyRule
		want string
	}{
		{PolicyRule{Name: "typo", Condition: "property_equal", Property: "acl"}, `unknown condition "property_equal"`},
		{PolicyRule{Name: "none"}, `unknown condition ""`},
		{PolicyRule{Name: "noprop", Condition: "require_property"}, "require_property needs a property"},
		{PolicyRule{Name: "noaction", Condition: "deny_action"}, "deny_action needs an action"},
	} {
		err := validatePolicies(&PolicyFile{Rules: []PolicyRule{tc.rule}})
		require.Error(t, err, tc.rule.Name)
		assert.Contains(t, err.Error(), tc.want)
	}
}
