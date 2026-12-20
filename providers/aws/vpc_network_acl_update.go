package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// dnsSetting returns a VPC DNS setting, or AWS's default when unset.
func dnsSetting(v *bool, def bool) bool {
	if v == nil {
		return def
	}
	return *v
}

// dnsChange reports whether a VPC DNS setting changes from prior to
// desired, and its new value. A removed setting goes back to AWS's default.
func dnsChange(prior, desired *bool, def bool) (bool, bool) {
	want := dnsSetting(desired, def)
	switch {
	case desired != nil:
		return prior == nil || *prior != want, want
	case prior != nil:
		return *prior != want, want
	}
	return false, want
}

// setVpcDNS changes the VPC's DNS support and hostnames where they differ
// from prior. Removed settings go back to AWS's defaults (support on,
// hostnames off). DNS hostnames need DNS support, so support is turned on
// first and off last.
func (p *Provider) setVpcDNS(ctx context.Context, id string, prior, desired VpcConfig) error {
	modify := func(attr *ec2.ModifyVpcAttributeInput) error {
		attr.VpcId = &id
		if _, err := p.ec2Client.ModifyVpcAttribute(ctx, attr); err != nil {
			return fmt.Errorf("failed to modify VPC DNS settings: %w", err)
		}
		return nil
	}
	supportChanged, support := dnsChange(prior.EnableDnsSupport, desired.EnableDnsSupport, true)
	setSupport := &ec2.ModifyVpcAttributeInput{EnableDnsSupport: &ec2types.AttributeBooleanValue{Value: aws.Bool(support)}}
	if supportChanged && support {
		if err := modify(setSupport); err != nil {
			return err
		}
	}
	if changed, hostnames := dnsChange(prior.EnableDnsHostnames, desired.EnableDnsHostnames, false); changed {
		if err := modify(&ec2.ModifyVpcAttributeInput{EnableDnsHostnames: &ec2types.AttributeBooleanValue{Value: aws.Bool(hostnames)}}); err != nil {
			return err
		}
	}
	if supportChanged && !support {
		return modify(setSupport)
	}
	return nil
}

// updateVpc changes a VPC's DNS settings. Tags change through the EC2 tag
// updater (see withTags).
func (p *Provider) updateVpc(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired VpcConfig
	var state VpcState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if err := p.setVpcDNS(ctx, state.ID, prior, desired); err != nil {
		return nil, err
	}
	return unchanged(req)
}

// readVpcInputs reads the VPC's DNS settings when configured.
func readVpcInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	live := map[string]any{}
	read := func(key string, attr ec2types.VpcAttributeName) error {
		if inputs[key] == nil {
			return nil
		}
		out, err := p.ec2Client.DescribeVpcAttribute(ctx, &ec2.DescribeVpcAttributeInput{VpcId: &id, Attribute: attr})
		if err != nil {
			return err
		}
		v := out.EnableDnsSupport
		if attr == ec2types.VpcAttributeNameEnableDnsHostnames {
			v = out.EnableDnsHostnames
		}
		if v != nil {
			live[key] = aws.ToBool(v.Value)
		}
		return nil
	}
	if err := read("enable_dns_support", ec2types.VpcAttributeNameEnableDnsSupport); err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if err := read("enable_dns_hostnames", ec2types.VpcAttributeNameEnableDnsHostnames); err != nil {
		return nil, err
	}
	return live, nil
}

// createInput returns the CreateNetworkAclEntry input for the entry.
func (e NetworkAclEntry) createInput(aclID string, egress bool) *ec2.CreateNetworkAclEntryInput {
	in := &ec2.CreateNetworkAclEntryInput{NetworkAclId: &aclID, Egress: aws.Bool(egress)}
	in.RuleNumber, in.Protocol, in.RuleAction, in.CidrBlock, in.PortRange = e.fields()
	return in
}

// replaceInput returns the ReplaceNetworkAclEntry input for the entry.
func (e NetworkAclEntry) replaceInput(aclID string, egress bool) *ec2.ReplaceNetworkAclEntryInput {
	in := &ec2.ReplaceNetworkAclEntryInput{NetworkAclId: &aclID, Egress: aws.Bool(egress)}
	in.RuleNumber, in.Protocol, in.RuleAction, in.CidrBlock, in.PortRange = e.fields()
	return in
}

func (e NetworkAclEntry) fields() (*int32, *string, ec2types.RuleAction, *string, *ec2types.PortRange) {
	var ports *ec2types.PortRange
	if e.Protocol != "-1" || e.FromPort != 0 || e.ToPort != 0 {
		ports = &ec2types.PortRange{From: aws.Int32(int32(e.FromPort)), To: aws.Int32(int32(e.ToPort))}
	}
	return aws.Int32(int32(e.RuleNumber)), aws.String(e.Protocol), ec2types.RuleAction(e.RuleAction),
		aws.String(e.CidrBlock), ports
}

// aclProtocolNumbers maps protocol names to the numbers AWS reports.
var aclProtocolNumbers = map[string]string{"tcp": "6", "udp": "17", "icmp": "1", "all": "-1"}

// aclProtocol returns a protocol as AWS reports it.
func aclProtocol(p string) string {
	if n, ok := aclProtocolNumbers[strings.ToLower(p)]; ok {
		return n
	}
	return p
}

// sameAclEntry reports whether two entries have the same settings.
func sameAclEntry(a, b NetworkAclEntry) bool {
	return aclProtocol(a.Protocol) == aclProtocol(b.Protocol) && strings.EqualFold(a.RuleAction, b.RuleAction) &&
		a.CidrBlock == b.CidrBlock && a.FromPort == b.FromPort && a.ToPort == b.ToPort
}

// aclEntryChanges returns the entries to create and replace, and the rule
// numbers to delete, to turn prior into desired.
func aclEntryChanges(prior, desired []NetworkAclEntry) (create, replace []NetworkAclEntry, remove []int) {
	old := map[int]NetworkAclEntry{}
	for _, e := range prior {
		old[e.RuleNumber] = e
	}
	kept := map[int]bool{}
	for _, e := range desired {
		kept[e.RuleNumber] = true
		o, ok := old[e.RuleNumber]
		switch {
		case !ok:
			create = append(create, e)
		case !sameAclEntry(o, e):
			replace = append(replace, e)
		}
	}
	for _, e := range prior {
		if !kept[e.RuleNumber] {
			remove = append(remove, e.RuleNumber)
		}
	}
	return create, replace, remove
}

// updateNetworkAcl creates, replaces and deletes the network ACL entries
// that differ from the live ACL, so it keeps its ID and subnet
// associations. Tags change through the EC2 tag updater (see withTags).
func (p *Provider) updateNetworkAcl(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired NetworkAclConfig
	var state NetworkAclState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	out, err := p.ec2Client.DescribeNetworkAcls(ctx, &ec2.DescribeNetworkAclsInput{NetworkAclIds: []string{state.ID}})
	if err != nil {
		return nil, fmt.Errorf("failed to describe network acl: %w", err)
	}
	if len(out.NetworkAcls) == 0 {
		return nil, fmt.Errorf("network acl %s not found", state.ID)
	}
	ingress, egress := liveAclEntries(out.NetworkAcls[0])
	for _, dir := range []struct {
		egress        bool
		live, desired []NetworkAclEntry
	}{{false, ingress, desired.Ingress}, {true, egress, desired.Egress}} {
		create, replace, remove := aclEntryChanges(dir.live, dir.desired)
		for _, n := range remove {
			if _, err := p.ec2Client.DeleteNetworkAclEntry(ctx, &ec2.DeleteNetworkAclEntryInput{
				NetworkAclId: &state.ID, RuleNumber: aws.Int32(int32(n)), Egress: aws.Bool(dir.egress),
			}); err != nil {
				return nil, fmt.Errorf("failed to delete network acl entry %d: %w", n, err)
			}
		}
		for _, e := range replace {
			if _, err := p.ec2Client.ReplaceNetworkAclEntry(ctx, e.replaceInput(state.ID, dir.egress)); err != nil {
				return nil, fmt.Errorf("failed to replace network acl entry %d: %w", e.RuleNumber, err)
			}
		}
		for _, e := range create {
			if _, err := p.ec2Client.CreateNetworkAclEntry(ctx, e.createInput(state.ID, dir.egress)); err != nil {
				return nil, fmt.Errorf("failed to create network acl entry %d: %w", e.RuleNumber, err)
			}
		}
	}
	return unchanged(req)
}

// defaultAclRule is the rule number of the deny-all entry every network ACL
// ends with, which can't be changed.
const defaultAclRule = 32767

// liveAclEntries returns an ACL's ingress and egress entries, without the
// default deny-all entries.
func liveAclEntries(acl ec2types.NetworkAcl) (ingress, egress []NetworkAclEntry) {
	for _, e := range acl.Entries {
		n := int(aws.ToInt32(e.RuleNumber))
		if n == defaultAclRule || e.CidrBlock == nil {
			continue
		}
		entry := NetworkAclEntry{
			RuleNumber: n,
			Protocol:   aws.ToString(e.Protocol),
			RuleAction: string(e.RuleAction),
			CidrBlock:  aws.ToString(e.CidrBlock),
		}
		if e.PortRange != nil {
			entry.FromPort = int(aws.ToInt32(e.PortRange.From))
			entry.ToPort = int(aws.ToInt32(e.PortRange.To))
		}
		if aws.ToBool(e.Egress) {
			egress = append(egress, entry)
		} else {
			ingress = append(ingress, entry)
		}
	}
	return ingress, egress
}

// readNetworkAclInputs reads the ACL's ingress and egress entries. An entry
// matching the recorded one keeps its recorded form (AWS reports protocols
// by number); entries are listed in the recorded order.
func readNetworkAclInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ec2Client.DescribeNetworkAcls(ctx, &ec2.DescribeNetworkAclsInput{NetworkAclIds: []string{id}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.NetworkAcls) == 0 {
		return nil, nil
	}
	ingress, egress := liveAclEntries(out.NetworkAcls[0])
	live := map[string]any{}
	for key, entries := range map[string][]NetworkAclEntry{"ingress": ingress, "egress": egress} {
		var recorded []NetworkAclEntry
		if err := remarshal(inputs[key], &recorded); err != nil {
			return nil, err
		}
		if len(entries) == 0 && inputs[key] == nil {
			continue
		}
		byRule := map[int]NetworkAclEntry{}
		for _, e := range entries {
			byRule[e.RuleNumber] = e
		}
		list := []any{}
		seen := map[int]bool{}
		add := func(e NetworkAclEntry) {
			seen[e.RuleNumber] = true
			list = append(list, map[string]any{
				"ruleNumber": e.RuleNumber, "protocol": e.Protocol, "ruleAction": e.RuleAction,
				"cidrBlock": e.CidrBlock, "fromPort": e.FromPort, "toPort": e.ToPort,
			})
		}
		for _, r := range recorded {
			if e, ok := byRule[r.RuleNumber]; ok {
				if sameAclEntry(r, e) {
					e = r
				}
				add(e)
			}
		}
		for _, e := range entries {
			if !seen[e.RuleNumber] {
				add(e)
			}
		}
		live[key] = list
	}
	return live, nil
}
