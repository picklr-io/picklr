package state

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/picklr-io/picklr/internal/eval"
)

// DefaultWorkspace is the workspace whose state lives at the configured path
// or key itself.
const DefaultWorkspace = "default"

// objectStore is implemented by backends that keep each workspace's state as
// a separate file or object, so workspaces can be listed and removed.
type objectStore interface {
	// stateKey is the file path or object key this backend reads.
	stateKey() string
	// listKeys returns every key that starts with prefix.
	listKeys(ctx context.Context, prefix string) ([]string, error)
	// deleteKey removes the object at key; a missing object is not an error.
	deleteKey(ctx context.Context, key string) error
	// keyExists reports whether an object exists at key.
	keyExists(ctx context.Context, key string) (bool, error)
}

// ErrWorkspacesUnsupported is returned for backends that keep one state, such
// as the http backend.
var ErrWorkspacesUnsupported = errors.New("this backend keeps a single state and has no workspaces")

func defaultStore(settings map[string]string, dir string, evaluator *eval.Evaluator) (objectStore, error) {
	b, err := Open(settings, dir, DefaultWorkspace, evaluator)
	if err != nil {
		return nil, err
	}
	store, ok := b.(objectStore)
	if !ok {
		return nil, ErrWorkspacesUnsupported
	}
	return store, nil
}

// ListWorkspaces returns the workspaces that have state in the backend
// settings name, "default" first and the rest sorted. The default workspace
// is always listed, even before its state exists.
func ListWorkspaces(ctx context.Context, settings map[string]string, dir string, evaluator *eval.Evaluator) ([]string, error) {
	store, err := defaultStore(settings, dir, evaluator)
	if err != nil {
		return nil, err
	}
	base := store.stateKey()
	ext := filepath.Ext(base)
	prefix := strings.TrimSuffix(base, ext) + "."
	keys, err := store.listKeys(ctx, prefix)
	if err != nil {
		return nil, err
	}

	var names []string
	seen := map[string]bool{DefaultWorkspace: true}
	for _, key := range keys {
		if name, ok := workspaceFromKey(key, prefix, ext); ok && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return append([]string{DefaultWorkspace}, names...), nil
}

// workspaceFromKey extracts the workspace name from a key that WorkspaceKey
// produced, skipping lock and scratch files kept beside the state.
func workspaceFromKey(key, prefix, ext string) (string, bool) {
	if !strings.HasPrefix(key, prefix) || !strings.HasSuffix(key, ext) || len(key) <= len(prefix)+len(ext) {
		return "", false
	}
	name := key[len(prefix) : len(key)-len(ext)]
	if strings.ContainsAny(name, `/\`) || name == DefaultWorkspace {
		return "", false
	}
	if ext == "" {
		// Without an extension, "state.lock" and "state.dev.lock" share the prefix.
		for _, suffix := range []string{"lock", "dec"} {
			if name == suffix || strings.HasSuffix(name, "."+suffix) {
				return "", false
			}
		}
	}
	return name, true
}

// WorkspaceExists reports whether the workspace has state in the backend.
// The default workspace always exists.
func WorkspaceExists(ctx context.Context, settings map[string]string, dir, workspace string, evaluator *eval.Evaluator) (bool, error) {
	if workspace == "" || workspace == DefaultWorkspace {
		return true, nil
	}
	store, err := defaultStore(settings, dir, evaluator)
	if err != nil {
		return false, err
	}
	return store.keyExists(ctx, WorkspaceKey(store.stateKey(), workspace))
}

// DeleteWorkspaceState removes a workspace's state file or object. Callers
// check that the state is empty and hold its lock.
func DeleteWorkspaceState(ctx context.Context, settings map[string]string, dir, workspace string, evaluator *eval.Evaluator) error {
	if workspace == "" || workspace == DefaultWorkspace {
		return fmt.Errorf("cannot delete the default workspace")
	}
	store, err := defaultStore(settings, dir, evaluator)
	if err != nil {
		return err
	}
	return store.deleteKey(ctx, WorkspaceKey(store.stateKey(), workspace))
}

// Local files.

func (m *Manager) stateKey() string { return m.path }

func (m *Manager) listKeys(_ context.Context, prefix string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Dir(prefix))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list workspaces in %s: %w", filepath.Dir(prefix), err)
	}
	var keys []string
	for _, e := range entries {
		path := filepath.Join(filepath.Dir(prefix), e.Name())
		if !e.IsDir() && strings.HasPrefix(path, prefix) {
			keys = append(keys, path)
		}
	}
	return keys, nil
}

func (m *Manager) deleteKey(_ context.Context, key string) error {
	if err := os.Remove(key); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("failed to delete %s: %w", key, err)
	}
	return nil
}

func (m *Manager) keyExists(_ context.Context, key string) (bool, error) {
	_, err := os.Stat(key)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// S3.

func (b *s3Backend) stateKey() string { return b.key }

func (b *s3Backend) listKeys(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	p := s3.NewListObjectsV2Paginator(b.s3Client, &s3.ListObjectsV2Input{
		Bucket: aws.String(b.bucket),
		Prefix: aws.String(prefix),
	})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("failed to list workspaces in s3://%s/%s: %w", b.bucket, prefix, err)
		}
		for _, obj := range page.Contents {
			keys = append(keys, aws.ToString(obj.Key))
		}
	}
	return keys, nil
}

func (b *s3Backend) deleteKey(ctx context.Context, key string) error {
	_, err := b.s3Client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return fmt.Errorf("failed to delete s3://%s/%s: %w", b.bucket, key, err)
	}
	return nil
}

func (b *s3Backend) keyExists(ctx context.Context, key string) (bool, error) {
	_, err := b.s3Client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.bucket),
		Key:    aws.String(key),
	})
	if err == nil {
		return true, nil
	}
	var nf *s3types.NotFound
	var nsk *s3types.NoSuchKey
	if errors.As(err, &nf) || errors.As(err, &nsk) {
		return false, nil
	}
	return false, fmt.Errorf("failed to check s3://%s/%s: %w", b.bucket, key, err)
}

// GCS.

func (b *gcsBackend) stateKey() string { return b.object }

func (b *gcsBackend) listKeys(ctx context.Context, prefix string) ([]string, error) {
	var keys []string
	pageToken := ""
	for {
		query := url.Values{"prefix": {prefix}, "fields": {"items/name,nextPageToken"}}
		if pageToken != "" {
			query.Set("pageToken", pageToken)
		}
		address := fmt.Sprintf("%s/storage/v1/b/%s/o?%s", b.endpoint, url.PathEscape(b.bucket), query.Encode())
		resp, err := b.do(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, fmt.Errorf("failed to list workspaces in gs://%s/%s: %w", b.bucket, prefix, err)
		}
		if resp.StatusCode != http.StatusOK {
			detail := responseDetail(resp)
			resp.Body.Close()
			return nil, fmt.Errorf("failed to list workspaces in gs://%s/%s: %s%s", b.bucket, prefix, resp.Status, detail)
		}
		var page struct {
			Items []struct {
				Name string `json:"name"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to list workspaces in gs://%s/%s: %w", b.bucket, prefix, err)
		}
		for _, item := range page.Items {
			keys = append(keys, item.Name)
		}
		if page.NextPageToken == "" {
			return keys, nil
		}
		pageToken = page.NextPageToken
	}
}

func (b *gcsBackend) deleteKey(ctx context.Context, key string) error {
	resp, err := b.do(ctx, http.MethodDelete, b.objectURL(key), nil)
	if err != nil {
		return fmt.Errorf("failed to delete gs://%s/%s: %w", b.bucket, key, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent, http.StatusNotFound:
		return nil
	default:
		return fmt.Errorf("failed to delete gs://%s/%s: %s%s", b.bucket, key, resp.Status, responseDetail(resp))
	}
}

func (b *gcsBackend) keyExists(ctx context.Context, key string) (bool, error) {
	resp, err := b.do(ctx, http.MethodGet, b.objectURL(key)+"?fields=name", nil)
	if err != nil {
		return false, fmt.Errorf("failed to check gs://%s/%s: %w", b.bucket, key, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	default:
		return false, fmt.Errorf("failed to check gs://%s/%s: %s", b.bucket, key, resp.Status)
	}
}
