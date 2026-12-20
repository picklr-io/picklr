package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestDNSChange(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		name           string
		prior, desired *bool
		def            bool
		changed, value bool
	}{
		{"unset", nil, nil, true, false, true},
		{"configured", nil, &off, true, true, false},
		{"same", &on, &on, true, false, true},
		{"changed", &on, &off, true, true, false},
		{"removed back to default", &off, nil, true, true, true},
		{"removed at default", &on, nil, true, false, true},
	} {
		changed, value := dnsChange(tc.prior, tc.desired, tc.def)
		assert.Equal(t, tc.changed, changed, tc.name)
		assert.Equal(t, tc.value, value, tc.name)
	}
}

func TestAclEntryChanges(t *testing.T) {
	prior := []NetworkAclEntry{
		{RuleNumber: 100, Protocol: "6", RuleAction: "allow", CidrBlock: "0.0.0.0/0", FromPort: 80, ToPort: 80},
		{RuleNumber: 110, Protocol: "6", RuleAction: "allow", CidrBlock: "0.0.0.0/0", FromPort: 443, ToPort: 443},
		{RuleNumber: 120, Protocol: "-1", RuleAction: "deny", CidrBlock: "10.0.0.0/8"},
	}
	desired := []NetworkAclEntry{
		{RuleNumber: 100, Protocol: "tcp", RuleAction: "allow", CidrBlock: "0.0.0.0/0", FromPort: 80, ToPort: 80},
		{RuleNumber: 110, Protocol: "tcp", RuleAction: "deny", CidrBlock: "0.0.0.0/0", FromPort: 443, ToPort: 443},
		{RuleNumber: 130, Protocol: "udp", RuleAction: "allow", CidrBlock: "0.0.0.0/0", FromPort: 53, ToPort: 53},
	}
	create, replace, remove := aclEntryChanges(prior, desired)
	assert.Equal(t, []NetworkAclEntry{desired[2]}, create)
	assert.Equal(t, []NetworkAclEntry{desired[1]}, replace, "a protocol name matches its number")
	assert.Equal(t, []int{120}, remove)
}
