package engine

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// EvaluateChecks tests each check against state. A value referring to a
// resource in pending (one a plan will create or change) is unknown, and so
// is one whose reference doesn't resolve.
func EvaluateChecks(checks []*ir.Check, state *ir.State, pending map[string]bool) []*ir.CheckResult {
	var results []*ir.CheckResult
	for _, c := range checks {
		res := &ir.CheckResult{Name: c.Name}
		marked, unknown := markKnownAfterApply(normalizeValue(c.Value), pending)
		value := resolveReferences(marked, state)
		switch ref := unresolvedReference(value); {
		case unknown:
			res.Status, res.Message = "unknown", "known after apply"
		case ref != "":
			res.Status, res.Message = "unknown", fmt.Sprintf("reference %s didn't resolve", ref)
		default:
			ok, why := TestCondition(value, c.Condition)
			if sensitiveReference(c.Value, state) {
				if !ok && (c.Message == nil || *c.Message == "") {
					why = "the (sensitive) value doesn't meet the condition"
				}
			} else {
				res.Value = value
			}
			if ok {
				res.Status = "pass"
			} else {
				res.Status, res.Message = "fail", why
			}
		}
		results = append(results, res)
	}
	return results
}

// sensitiveReference reports whether v refers to an attribute state
// records as sensitive, so the value mustn't be printed.
func sensitiveReference(v any, state *ir.State) bool {
	for _, ref := range extractPtrRefs(normalizeValue(v)) {
		addr, attr := ptrRefToAddr(ref), refAttribute(ref)
		for _, rs := range state.Resources {
			if rs.Type+"."+rs.Name != addr {
				continue
			}
			if sensitiveAttribute(rs.Sensitive, attr) {
				return true
			}
		}
	}
	return false
}

// sensitiveAttribute reports whether attr is, or is inside, one of the
// sensitive attributes.
func sensitiveAttribute(sensitive []string, attr string) bool {
	attr = canonicalPath(attr)
	for _, s := range sensitive {
		s = canonicalPath(s)
		if s == attr || strings.HasPrefix(attr, s+".") || strings.HasPrefix(attr, s+"[") {
			return true
		}
	}
	return false
}

// canonicalPath writes ["key"] steps of an attribute path as .key where
// the key has no dots or brackets, so equivalent paths compare equal.
func canonicalPath(attr string) string {
	return quotedStep.ReplaceAllStringFunc(attr, func(m string) string {
		key := m[2 : len(m)-2]
		if strings.ContainsAny(key, ".[]\\") {
			return m
		}
		return "." + key
	})
}

var quotedStep = regexp.MustCompile(`\["[^"]*"\]`)

// planPending lists the resources whose attributes a plan may change.
func planPending(plan *ir.Plan) map[string]bool {
	pending := map[string]bool{}
	for _, c := range plan.Changes {
		if c.Action != "DELETE" && c.Action != "NOOP" {
			pending[c.Address] = true
		}
	}
	return pending
}

// TestCondition reports whether value meets the condition, and if not,
// why: the condition's message, or a description of what failed.
func TestCondition(value any, c ir.Condition) (bool, string) {
	why := ""
	switch {
	case c.Equals == nil && c.NotEquals == nil && c.Matches == nil && c.OneOf == nil:
		if isEmptyValue(value) {
			why = "the value is empty"
		}
	case c.Equals != nil && !sameJSON(value, c.Equals):
		why = fmt.Sprintf("%s is not %s", describe(value), describe(c.Equals))
	case c.NotEquals != nil && sameJSON(value, c.NotEquals):
		why = fmt.Sprintf("the value is %s", describe(value))
	case c.Matches != nil && !matchesPattern(value, *c.Matches):
		why = fmt.Sprintf("%s doesn't match %s", describe(value), *c.Matches)
	case c.OneOf != nil && !oneOf(value, c.OneOf):
		why = fmt.Sprintf("%s is not one of %s", describe(value), describe(c.OneOf))
	}
	if why == "" {
		return true, ""
	}
	if c.Message != nil && *c.Message != "" {
		return false, *c.Message
	}
	return false, why
}

func oneOf(value any, options []any) bool {
	for _, o := range options {
		if sameJSON(value, o) {
			return true
		}
	}
	return false
}

func matchesPattern(value any, pattern string) bool {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false
	}
	s, ok := value.(string)
	if !ok {
		s = describe(value)
	}
	return re.MatchString(s)
}

func isEmptyValue(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(v) == ""
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// describe renders a value for a message, as JSON.
func describe(v any) string {
	data, err := json.Marshal(normalizeValue(v))
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}

// validateConditions checks that every matches pattern compiles.
func validateCondition(where string, c ir.Condition) error {
	if c.Matches != nil {
		if _, err := regexp.Compile(*c.Matches); err != nil {
			return fmt.Errorf("%s: matches: %w", where, err)
		}
	}
	return nil
}

// validateChecks rejects unnamed or duplicate checks and bad patterns.
func validateChecks(checks []*ir.Check) error {
	seen := map[string]bool{}
	for _, c := range checks {
		if c.Name == "" {
			return fmt.Errorf("checks: every check needs a name")
		}
		if seen[c.Name] {
			return fmt.Errorf("checks: %q is defined twice", c.Name)
		}
		seen[c.Name] = true
		if err := validateCondition("check "+c.Name, c.Condition); err != nil {
			return err
		}
	}
	return nil
}

// testPostconditions tests a resource's postconditions against what apply
// recorded for it. Sensitive attributes' values aren't described.
func testPostconditions(addr string, res *ir.Resource, rs *ir.ResourceState) error {
	if res == nil || res.Lifecycle == nil {
		return nil
	}
	for _, pc := range res.Lifecycle.Postconditions {
		value, _ := lookupAttribute(rs, pc.Attribute)
		ok, why := TestCondition(value, pc.Condition)
		if ok {
			continue
		}
		if (pc.Message == nil || *pc.Message == "") && sensitiveAttribute(rs.Sensitive, pc.Attribute) {
			why = "the (sensitive) value doesn't meet the condition"
		}
		return fmt.Errorf("postcondition failed for %s: %s: %s", addr, pc.Attribute, why)
	}
	return nil
}

// validatePostconditions rejects postconditions without an attribute and
// patterns that don't compile.
func validatePostconditions(res *ir.Resource) error {
	if res.Lifecycle == nil {
		return nil
	}
	for _, pc := range res.Lifecycle.Postconditions {
		if pc.Attribute == "" {
			return fmt.Errorf("%s: every postcondition needs an attribute", resourceAddr(res))
		}
		if err := validateCondition(resourceAddr(res)+": postcondition on "+pc.Attribute, pc.Condition); err != nil {
			return err
		}
	}
	return nil
}
