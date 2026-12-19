package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// tagger changes and reads the tags of one resource type through its
// service's tagging API, so a tag change updates the resource in place
// instead of replacing it, and tags changed outside Picklr show as drift.
type tagger struct {
	// resolve returns the identifier the tagging calls take (usually the
	// ARN), from the resource's recorded state.
	resolve func(p *Provider, ctx context.Context, s stateAttrs) (string, error)
	set     func(p *Provider, ctx context.Context, id string, tags map[string]string) error
	remove  func(p *Provider, ctx context.Context, id string, keys []string) error
	list    func(p *Provider, ctx context.Context, id string) (map[string]string, error)
}

// taggers holds the tagger for each type tagged through its own service's
// API. EC2 resources use ec2Tagged instead.
var taggers = map[string]tagger{}

// registerTaggers adds an in-place tag updater and a tag drift reader for
// each tagger. A type that already has an updater (for its other settings)
// gets both: see withTags.
func registerTaggers(m map[string]tagger) {
	for typ, t := range m {
		if _, ok := taggers[typ]; ok {
			panic(fmt.Sprintf("aws: %s has two taggers", typ))
		}
		taggers[typ] = t
		if base, ok := inPlaceUpdaters[typ]; ok {
			if base.attrs["tags"] {
				panic(fmt.Sprintf("aws: %s updates tags itself and has a tagger", typ))
			}
			inPlaceUpdaters[typ] = withTags(base, tagUpdater(t))
		} else {
			inPlaceUpdaters[typ] = tagUpdater(t)
		}
		if base, ok := inputReaders[typ]; ok {
			inputReaders[typ] = mergeReaders(base, tagReader(t))
		} else {
			inputReaders[typ] = tagReader(t)
		}
	}
}

// withTags combines an updater for a type's settings with its tag updater.
// The settings updater runs only when something other than tags changed.
func withTags(base, tags inPlaceUpdater) inPlaceUpdater {
	attrs := maps.Clone(base.attrs)
	attrs["tags"] = true
	return inPlaceUpdater{
		attrs:  attrs,
		forces: base.forces,
		update: func(p *Provider, ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
			resp := &pb.ApplyResponse{NewStateJson: req.PriorStateJson}
			if !sameExceptTags(req.PriorInputsJson, req.DesiredConfigJson) {
				var err error
				if resp, err = base.update(p, ctx, req); err != nil {
					return nil, err
				}
			}
			if _, err := tags.update(p, ctx, req); err != nil {
				return nil, err
			}
			return resp, nil
		},
	}
}

// sameExceptTags reports whether two inputs differ only in their tags.
func sameExceptTags(a, b []byte) bool {
	var am, bm map[string]any
	if json.Unmarshal(a, &am) != nil || json.Unmarshal(b, &bm) != nil {
		return false
	}
	delete(am, "tags")
	delete(bm, "tags")
	aj, _ := json.Marshal(am)
	bj, _ := json.Marshal(bm)
	return string(aj) == string(bj)
}

// mergeReaders reads with both readers and merges what they return.
func mergeReaders(readers ...inputReader) inputReader {
	return func(p *Provider, ctx context.Context, key string, state, inputs map[string]any) (map[string]any, error) {
		var live map[string]any
		for _, r := range readers {
			got, err := r(p, ctx, key, state, inputs)
			if err != nil {
				return nil, err
			}
			if got != nil && live == nil {
				live = map[string]any{}
			}
			maps.Copy(live, got)
		}
		return live, nil
	}
}

func tagUpdater(t tagger) inPlaceUpdater {
	return inPlaceUpdater{
		attrs: attrSet("tags"),
		update: func(p *Provider, ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
			var prior, desired struct {
				Tags map[string]string `json:"tags"`
			}
			if len(req.PriorInputsJson) > 0 {
				if err := json.Unmarshal(req.PriorInputsJson, &prior); err != nil {
					return nil, fmt.Errorf("failed to unmarshal prior inputs: %w", err)
				}
			}
			if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
				return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
			}
			var state stateAttrs
			if err := json.Unmarshal(req.PriorStateJson, &state); err != nil {
				return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
			}
			id, err := t.resolve(p, ctx, state)
			if err != nil {
				return nil, err
			}
			set, remove := tagChanges(prior.Tags, desired.Tags)
			if len(set) > 0 {
				if err := t.set(p, ctx, id, set); err != nil {
					return nil, fmt.Errorf("failed to tag %s: %w", id, err)
				}
			}
			if len(remove) > 0 {
				if err := t.remove(p, ctx, id, remove); err != nil {
					return nil, fmt.Errorf("failed to untag %s: %w", id, err)
				}
			}
			return unchanged(req)
		},
	}
}

func tagReader(t tagger) inputReader {
	return func(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
		if inputs["tags"] == nil {
			// The configuration sets no tags, so there's nothing to compare
			// (and no reason to call a tagging API the account may not allow).
			return nil, nil
		}
		id, err := t.resolve(p, ctx, stateAttrs(state))
		if err != nil {
			return nil, err
		}
		tags, err := t.list(p, ctx, id)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tags": liveTags(inputs["tags"], tags)}, nil
	}
}

// fromState resolves the tagging identifier from a state attribute.
func fromState(key string) func(*Provider, context.Context, stateAttrs) (string, error) {
	return func(_ *Provider, _ context.Context, s stateAttrs) (string, error) {
		if v := s.get(key); v != "" {
			return v, nil
		}
		return "", fmt.Errorf("no %s recorded in state; can't update tags", key)
	}
}

// arnFromState builds an ARN, arn:<partition>:<service>:<region>:<account>:<resource>,
// where resource is format with the state attribute key substituted.
func arnFromState(service, format, key string) func(*Provider, context.Context, stateAttrs) (string, error) {
	return func(p *Provider, ctx context.Context, s stateAttrs) (string, error) {
		v := s.get(key)
		if v == "" {
			return "", fmt.Errorf("no %s recorded in state; can't update tags", key)
		}
		account, err := p.account(ctx)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("arn:%s:%s:%s:%s:%s", partition(p.region), service, p.region, account, fmt.Sprintf(format, v)), nil
	}
}

// account returns the caller's AWS account ID.
func (p *Provider) account(ctx context.Context) (string, error) {
	if p.accountID != "" {
		return p.accountID, nil
	}
	out, err := p.stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", fmt.Errorf("failed to look up the AWS account: %w", err)
	}
	p.accountID = aws.ToString(out.Account)
	return p.accountID, nil
}

func partition(region string) string {
	switch {
	case strings.HasPrefix(region, "cn-"):
		return "aws-cn"
	case strings.HasPrefix(region, "us-gov-"):
		return "aws-us-gov"
	default:
		return "aws"
	}
}

// tagMap turns typed tags into a map; key and value read one tag.
func tagMap[T any](tags []T, key, value func(T) *string) map[string]string {
	m := make(map[string]string, len(tags))
	for _, t := range tags {
		m[aws.ToString(key(t))] = aws.ToString(value(t))
	}
	return m
}

// tagList turns a map into typed tags, in key order.
func tagList[T any](tags map[string]string, mk func(k, v string) T) []T {
	out := make([]T, 0, len(tags))
	for _, k := range sortedTagKeys(tags) {
		out = append(out, mk(k, tags[k]))
	}
	return out
}
