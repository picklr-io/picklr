package cloudinit

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func render(t *testing.T, cfg map[string]any) (string, error) {
	t.Helper()
	in, err := json.Marshal(cfg)
	require.NoError(t, err)
	resp, err := New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "cloudinit_config_data", ConfigJson: in})
	if err != nil {
		return "", err
	}
	var out map[string]string
	require.NoError(t, json.Unmarshal(resp.StateJson, &out))
	return out["rendered"], nil
}

var twoParts = []any{
	map[string]any{"content": "#cloud-config\npackages: [nginx]\n", "contentType": "text/cloud-config", "filename": "init.cfg"},
	map[string]any{"content": "#!/bin/sh\necho hi\n", "contentType": "text/x-shellscript", "mergeType": "list(append)"},
}

func TestRenderGzipBase64(t *testing.T) {
	out, err := render(t, map[string]any{"parts": twoParts, "gzip": true, "base64Encode": true})
	require.NoError(t, err)
	again, err := render(t, map[string]any{"parts": twoParts, "gzip": true, "base64Encode": true})
	require.NoError(t, err)
	assert.Equal(t, out, again, "the same parts render the same text")

	raw, err := base64.StdEncoding.DecodeString(out)
	require.NoError(t, err)
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	doc, err := io.ReadAll(zr)
	require.NoError(t, err)

	msg, err := mail.ReadMessage(bytes.NewReader(doc))
	require.NoError(t, err)
	mt, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	require.NoError(t, err)
	assert.Equal(t, "multipart/mixed", mt)
	mr := multipart.NewReader(msg.Body, params["boundary"])
	p1, err := mr.NextPart()
	require.NoError(t, err)
	assert.Equal(t, "text/cloud-config", p1.Header.Get("Content-Type"))
	assert.Equal(t, "init.cfg", p1.FileName())
	b1, _ := io.ReadAll(p1)
	assert.Equal(t, "#cloud-config\npackages: [nginx]\n", string(b1))
	p2, err := mr.NextPart()
	require.NoError(t, err)
	assert.Equal(t, "list(append)", p2.Header.Get("X-Merge-Type"))
	b2, _ := io.ReadAll(p2)
	assert.Equal(t, "#!/bin/sh\necho hi\n", string(b2))
	_, err = mr.NextPart()
	assert.ErrorIs(t, err, io.EOF)
}

func TestRenderPlainAndRaw(t *testing.T) {
	out, err := render(t, map[string]any{"parts": twoParts})
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(out, `Content-Type: multipart/mixed; boundary="MIMEBOUNDARY"`), out)

	out, err = render(t, map[string]any{"parts": twoParts[:1], "raw": true})
	require.NoError(t, err)
	assert.Equal(t, "#cloud-config\npackages: [nginx]\n", out)
}

func TestRenderErrors(t *testing.T) {
	_, err := render(t, map[string]any{"parts": []any{}})
	assert.ErrorContains(t, err, "at least one part")
	_, err = render(t, map[string]any{"parts": twoParts, "gzip": true})
	assert.ErrorContains(t, err, "gzip needs base64Encode")
	_, err = render(t, map[string]any{"parts": twoParts, "raw": true})
	assert.ErrorContains(t, err, "raw renders a single part")
	_, err = render(t, map[string]any{"parts": []any{map[string]any{"content": "x", "contentType": "text/plain"}}})
	assert.ErrorContains(t, err, `content type "text/plain"`)
}
