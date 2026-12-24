package aws

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// TestEveryTaggedTypeUpdatesTagsInPlace checks that every AWS resource class
// with a tags field has an in-place updater covering tags, so a tag change
// never replaces a resource.
func TestEveryTaggedTypeUpdatesTagsInPlace(t *testing.T) {
	files, err := filepath.Glob("../../pkg/schemas/aws/*.pkl")
	require.NoError(t, err)
	require.NotEmpty(t, files)
	class := regexp.MustCompile(`^\s*(?:open |abstract )?class (\w+)`)
	tags := regexp.MustCompile(`^\s*tags\s*:`)
	found := 0
	for _, f := range files {
		module := strings.TrimSuffix(filepath.Base(f), ".pkl")
		if module == "Data" {
			continue // data sources: tags there filter lookups, nothing is updated
		}
		fh, err := os.Open(f)
		require.NoError(t, err)
		current := ""
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			if m := class.FindStringSubmatch(sc.Text()); m != nil {
				current = m[1]
			}
			if current != "" && tags.MatchString(sc.Text()) {
				typ := "aws:" + module + "." + current
				found++
				u, ok := inPlaceUpdaters[typ]
				if assert.True(t, ok, "%s has tags but no in-place updater", typ) {
					assert.Contains(t, u.attrs, "tags", "%s's updater doesn't cover tags", typ)
				}
			}
		}
		require.NoError(t, sc.Err())
		fh.Close()
	}
	assert.Greater(t, found, 50)
}

func TestTagReaderSkipsUntaggedResources(t *testing.T) {
	called := false
	read := tagReader(tagger{resolve: func(*Provider, context.Context, stateAttrs) (string, error) {
		called = true
		return "arn", nil
	}})
	live, err := read(&Provider{}, context.Background(), "", map[string]any{}, map[string]any{"name": "x", "tags": nil})
	require.NoError(t, err)
	assert.Nil(t, live)
	assert.False(t, called, "no tagging call for a resource without configured tags")
}

func TestHasReference(t *testing.T) {
	assert.True(t, hasReference("ptr://aws:SNS.Topic/t/arn"))
	assert.True(t, hasReference([]any{"arn:aws:sns:x", "ptr://aws:SNS.Topic/t/arn"}))
	assert.True(t, hasReference(map[string]any{"a": []any{"ptr://x"}}))
	assert.False(t, hasReference([]any{"arn:aws:sns:x"}))
	assert.False(t, hasReference(nil))
}

func TestWithTagsSkipsSettingsUpdaterForTagOnlyChanges(t *testing.T) {
	var calls []string
	base := inPlaceUpdater{attrs: attrSet("value"), update: func(*Provider, context.Context, *pb.ApplyRequest) (*pb.ApplyResponse, error) {
		calls = append(calls, "base")
		return &pb.ApplyResponse{NewStateJson: []byte(`{"version":2}`)}, nil
	}}
	tags := inPlaceUpdater{attrs: attrSet("tags"), update: func(_ *Provider, _ context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
		calls = append(calls, "tags")
		return unchanged(req)
	}}
	u := withTags(base, tags)
	assert.True(t, u.attrs["value"] && u.attrs["tags"])

	req := &pb.ApplyRequest{PriorStateJson: []byte(`{"version":1}`),
		PriorInputsJson: []byte(`{"value":"a","tags":{"x":"1"}}`), DesiredConfigJson: []byte(`{"value":"a","tags":{"x":"2"}}`)}
	resp, err := u.update(nil, context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, []string{"tags"}, calls)
	assert.JSONEq(t, `{"version":1}`, string(resp.NewStateJson))

	calls = nil
	req.DesiredConfigJson = []byte(`{"value":"b","tags":{"x":"2"}}`)
	resp, err = u.update(nil, context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, []string{"base", "tags"}, calls)
	assert.JSONEq(t, `{"version":2}`, string(resp.NewStateJson))

	assert.True(t, inPlaceUpdaters["aws:SSM.Parameter"].attrs["tags"], "SSM parameters keep their tag updater")
	assert.True(t, inPlaceUpdaters["aws:SSM.Parameter"].attrs["value"])
}
