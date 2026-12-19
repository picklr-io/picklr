package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// sgPermission is one entry of a security group's rules: a protocol and port
// range open to one CIDR block. Rules are compared as sets of these.
type sgPermission struct {
	Protocol string
	From, To int32
	Cidr     string
}

// defaultEgress is the allow-all egress rule AWS gives every new group. An
// unset egress keeps it; setting egress replaces it.
var defaultEgress = sgPermission{Protocol: "-1", Cidr: "0.0.0.0/0"}

func newPermission(protocol string, from, to int32, cidr string) sgPermission {
	protocol = strings.ToLower(protocol)
	if protocol == "all" {
		protocol = "-1"
	}
	if protocol == "-1" {
		// Ports don't apply to all-traffic rules; AWS reports none.
		from, to = 0, 0
	}
	return sgPermission{Protocol: protocol, From: from, To: to, Cidr: cidr}
}

// rulePermissions expands configured rules into permissions.
func rulePermissions(rules []SecurityGroupRule) map[sgPermission]bool {
	perms := map[sgPermission]bool{}
	for _, r := range rules {
		for _, cidr := range r.CidrBlocks {
			perms[newPermission(r.Protocol, int32(r.FromPort), int32(r.ToPort), cidr)] = true
		}
	}
	return perms
}

// egressPermissions is rulePermissions for egress, where unset means the
// AWS default.
func egressPermissions(rules []SecurityGroupRule) map[sgPermission]bool {
	if rules == nil {
		return map[sgPermission]bool{defaultEgress: true}
	}
	return rulePermissions(rules)
}

// livePermissions expands the rules AWS reports into permissions.
func livePermissions(perms []ec2types.IpPermission) map[sgPermission]bool {
	out := map[sgPermission]bool{}
	for _, p := range perms {
		for _, r := range p.IpRanges {
			out[newPermission(aws.ToString(p.IpProtocol), aws.ToInt32(p.FromPort), aws.ToInt32(p.ToPort), aws.ToString(r.CidrIp))] = true
		}
	}
	return out
}

// minus returns the permissions in a but not in b, in a stable order.
func minus(a, b map[sgPermission]bool) []sgPermission {
	var out []sgPermission
	for p := range a {
		if !b[p] {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return fmt.Sprint(out[i]) < fmt.Sprint(out[j]) })
	return out
}

func samePermissions(a, b map[sgPermission]bool) bool {
	return len(minus(a, b)) == 0 && len(minus(b, a)) == 0
}

func ipPermissions(perms []sgPermission) []ec2types.IpPermission {
	out := make([]ec2types.IpPermission, 0, len(perms))
	for _, p := range perms {
		perm := ec2types.IpPermission{
			IpProtocol: aws.String(p.Protocol),
			IpRanges:   []ec2types.IpRange{{CidrIp: aws.String(p.Cidr)}},
		}
		if p.Protocol != "-1" {
			perm.FromPort = aws.Int32(p.From)
			perm.ToPort = aws.Int32(p.To)
		}
		out = append(out, perm)
	}
	return out
}

// setSecurityGroupRules changes a group's ingress (or egress) rules from
// current to desired, opening new rules before closing old ones.
func (p *Provider) setSecurityGroupRules(ctx context.Context, id string, egress bool, current, desired map[sgPermission]bool) error {
	add, remove := minus(desired, current), minus(current, desired)
	if len(add) > 0 {
		var err error
		if egress {
			_, err = p.ec2Client.AuthorizeSecurityGroupEgress(ctx, &ec2.AuthorizeSecurityGroupEgressInput{
				GroupId: &id, IpPermissions: ipPermissions(add)})
		} else {
			_, err = p.ec2Client.AuthorizeSecurityGroupIngress(ctx, &ec2.AuthorizeSecurityGroupIngressInput{
				GroupId: &id, IpPermissions: ipPermissions(add)})
		}
		if err != nil {
			return fmt.Errorf("failed to add %s rules: %w", direction(egress), err)
		}
	}
	if len(remove) > 0 {
		var err error
		if egress {
			_, err = p.ec2Client.RevokeSecurityGroupEgress(ctx, &ec2.RevokeSecurityGroupEgressInput{
				GroupId: &id, IpPermissions: ipPermissions(remove)})
		} else {
			_, err = p.ec2Client.RevokeSecurityGroupIngress(ctx, &ec2.RevokeSecurityGroupIngressInput{
				GroupId: &id, IpPermissions: ipPermissions(remove)})
		}
		if err != nil {
			return fmt.Errorf("failed to remove %s rules: %w", direction(egress), err)
		}
	}
	return nil
}

func direction(egress bool) string {
	if egress {
		return "egress"
	}
	return "ingress"
}

// updateSecurityGroup adds and removes only the rules that changed.
func (p *Provider) updateSecurityGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired SecurityGroupConfig
	var state SecurityGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if err := p.setSecurityGroupRules(ctx, state.ID, false, rulePermissions(prior.Ingress), rulePermissions(desired.Ingress)); err != nil {
		return nil, err
	}
	if err := p.setSecurityGroupRules(ctx, state.ID, true, egressPermissions(prior.Egress), egressPermissions(desired.Egress)); err != nil {
		return nil, err
	}
	return unchanged(req)
}

// readSecurityGroupInputs reads a group's live rules. Ingress is always
// compared (unset means none); egress only when configured.
func readSecurityGroupInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupIds: []string{id}})
	if err != nil {
		return nil, err
	}
	if len(out.SecurityGroups) == 0 {
		return nil, nil
	}
	sg := out.SecurityGroups[0]
	live := map[string]any{}
	compare := func(attr string, perms []ec2types.IpPermission) error {
		if hasReference(inputs[attr]) {
			return nil
		}
		var recorded []SecurityGroupRule
		if inputs[attr] != nil {
			raw, _ := json.Marshal(inputs[attr])
			if err := json.Unmarshal(raw, &recorded); err != nil {
				return fmt.Errorf("failed to decode recorded %s: %w", attr, err)
			}
		}
		current := livePermissions(perms)
		if !samePermissions(rulePermissions(recorded), current) {
			live[attr] = permissionRules(current)
		}
		return nil
	}
	if err := compare("ingress", sg.IpPermissions); err != nil {
		return nil, err
	}
	if inputs["egress"] != nil {
		if err := compare("egress", sg.IpPermissionsEgress); err != nil {
			return nil, err
		}
	}
	return live, nil
}

// permissionRules groups permissions back into rules, one per protocol and
// port range, in the shape the configuration records.
func permissionRules(perms map[sgPermission]bool) []any {
	type key struct {
		Protocol string
		From, To int32
	}
	cidrs := map[key][]string{}
	for p := range perms {
		k := key{p.Protocol, p.From, p.To}
		cidrs[k] = append(cidrs[k], p.Cidr)
	}
	keys := make([]key, 0, len(cidrs))
	for k := range cidrs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return fmt.Sprint(keys[i]) < fmt.Sprint(keys[j]) })
	rules := []any{}
	for _, k := range keys {
		blocks := cidrs[k]
		sort.Strings(blocks)
		rules = append(rules, map[string]any{
			"fromPort": k.From, "toPort": k.To, "protocol": k.Protocol, "cidrBlocks": blocks,
		})
	}
	return rules
}
