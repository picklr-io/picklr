package state

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
)

const gcsScope = "https://www.googleapis.com/auth/devstorage.read_write"

// gcsBackend keeps state in a Google Cloud Storage object, using the JSON
// API. It locks with a separate "<object>.lock" object created with the
// ifGenerationMatch=0 precondition, so only one writer can hold it.
type gcsBackend struct {
	bucket   string
	object   string
	endpoint string // e.g. https://storage.googleapis.com

	evaluator *eval.Evaluator
	client    *http.Client
	lockGen   string
	lockInfo  *httpLockInfo

	// read is the generation of the state object this process last read or
	// wrote; writes are conditional on it.
	read readVersion
}

func newGCSBackend(config map[string]string, evaluator *eval.Evaluator) (Backend, error) {
	bucket := config["bucket"]
	if bucket == "" {
		return nil, fmt.Errorf("gcs backend requires 'bucket' configuration")
	}
	object := config["key"]
	if object == "" {
		object = strings.TrimSuffix(orDefault(config["prefix"], "picklr"), "/") + "/state.pkl"
	}

	b := &gcsBackend{bucket: bucket, object: object, evaluator: evaluator}

	// An emulator (STORAGE_EMULATOR_HOST is the variable Google's own client
	// libraries honor) needs no credentials.
	endpoint := config["endpoint"]
	if endpoint == "" {
		if host := os.Getenv("STORAGE_EMULATOR_HOST"); host != "" {
			endpoint = host
			if !strings.Contains(endpoint, "://") {
				endpoint = "http://" + endpoint
			}
		}
	}
	if endpoint != "" {
		b.endpoint = strings.TrimSuffix(endpoint, "/")
		b.client = &http.Client{Timeout: 30 * time.Second}
		return b, nil
	}

	b.endpoint = "https://storage.googleapis.com"
	ctx := context.Background()
	if path := config["credentials"]; path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("gcs backend: failed to read credentials %s: %w", path, err)
		}
		creds, err := google.CredentialsFromJSON(ctx, data, gcsScope)
		if err != nil {
			return nil, fmt.Errorf("gcs backend: invalid credentials %s: %w", path, err)
		}
		b.client = oauthClient(ctx, creds)
	} else {
		creds, err := google.FindDefaultCredentials(ctx, gcsScope)
		if err != nil {
			return nil, fmt.Errorf("gcs backend: no Google credentials found (set 'credentials' or GOOGLE_APPLICATION_CREDENTIALS, or run `gcloud auth application-default login`): %w", err)
		}
		b.client = oauthClient(ctx, creds)
	}
	return b, nil
}

func oauthClient(ctx context.Context, creds *google.Credentials) *http.Client {
	c := oauth2.NewClient(ctx, creds.TokenSource)
	c.Timeout = 30 * time.Second
	return c
}

func (b *gcsBackend) objectURL(object string) string {
	return fmt.Sprintf("%s/storage/v1/b/%s/o/%s", b.endpoint, url.PathEscape(b.bucket), url.PathEscape(object))
}

func (b *gcsBackend) uploadURL(object string, query url.Values) string {
	if query == nil {
		query = url.Values{}
	}
	query.Set("uploadType", "media")
	query.Set("name", object)
	return fmt.Sprintf("%s/upload/storage/v1/b/%s/o?%s", b.endpoint, url.PathEscape(b.bucket), query.Encode())
}

func (b *gcsBackend) do(ctx context.Context, method, address string, body []byte) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, reader)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
	}
	return b.client.Do(req)
}

func (b *gcsBackend) location() string {
	return fmt.Sprintf("gs://%s/%s", b.bucket, b.object)
}

func (b *gcsBackend) Read(ctx context.Context) (*ir.State, error) {
	content, err := b.ReadRaw(ctx)
	if err != nil {
		return nil, err
	}
	if content == nil {
		return &ir.State{Version: 1, Serial: 0}, nil
	}
	return loadStateBytes(ctx, b.evaluator, content)
}

// ReadRaw returns the stored state as it is, encrypted or not; nil when
// there is none.
func (b *gcsBackend) ReadRaw(ctx context.Context) ([]byte, error) {
	resp, err := b.do(ctx, http.MethodGet, b.objectURL(b.object)+"?alt=media", nil)
	if err != nil {
		return nil, fmt.Errorf("failed to read state from %s: %w", b.location(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		b.read.set("", true)
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to read state from %s: %s%s", b.location(), resp.Status, responseDetail(resp))
	}
	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read state from %s: %w", b.location(), err)
	}
	b.read.set(resp.Header.Get("X-Goog-Generation"), false)
	return content, nil
}

func (b *gcsBackend) Write(ctx context.Context, state *ir.State) error {
	data, err := encodeState(state)
	if err != nil {
		return err
	}
	// Replace only the state this process read (generation 0: create it
	// only if there was none), so a concurrent writer's state isn't
	// silently overwritten.
	var query url.Values
	if known, missing, gen := b.read.get(); known {
		if missing {
			query = url.Values{"ifGenerationMatch": {"0"}}
		} else if gen != "" {
			query = url.Values{"ifGenerationMatch": {gen}}
		}
	}
	resp, err := b.do(ctx, http.MethodPost, b.uploadURL(b.object, query), data)
	if err != nil {
		return fmt.Errorf("failed to write state to %s: %w", b.location(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusPreconditionFailed {
		return stateChangedError(b.location())
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to write state to %s: %s%s", b.location(), resp.Status, responseDetail(resp))
	}
	var meta struct {
		Generation string `json:"generation"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&meta); err == nil && meta.Generation != "" {
		b.read.set(meta.Generation, false)
	} else {
		// Without the new generation the next write can't be conditional.
		b.read.clear()
	}
	return nil
}

func (b *gcsBackend) Lock() error {
	ctx := context.Background()
	lockObject := b.object + ".lock"
	info := &httpLockInfo{
		ID:        NewLineage(),
		Operation: "picklr",
		Who:       lockOwner(),
		Created:   time.Now().UTC().Format(time.RFC3339),
		Path:      b.location(),
	}
	body, _ := json.Marshal(info)

	// ifGenerationMatch=0: create only if the lock object doesn't exist.
	resp, err := b.do(ctx, http.MethodPost, b.uploadURL(lockObject, url.Values{"ifGenerationMatch": {"0"}}), body)
	if err != nil {
		return fmt.Errorf("failed to lock state at %s: %w", b.location(), err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		var meta struct {
			Generation string `json:"generation"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
			return fmt.Errorf("failed to lock state at %s: unexpected response: %w", b.location(), err)
		}
		b.lockGen, b.lockInfo = meta.Generation, info
		return nil
	case http.StatusPreconditionFailed:
		existing, _, _ := b.readLock(ctx)
		if existing == nil {
			existing = &httpLockInfo{}
		}
		return &LockedError{ID: existing.ID, Who: existing.Who, Created: existing.Created}
	default:
		return fmt.Errorf("failed to lock state at %s: %s%s", b.location(), resp.Status, responseDetail(resp))
	}
}

func (b *gcsBackend) Unlock() error {
	if b.lockInfo == nil {
		return nil
	}
	// Only delete the lock this process created.
	address := b.objectURL(b.object+".lock") + "?ifGenerationMatch=" + url.QueryEscape(b.lockGen)
	resp, err := b.do(context.Background(), http.MethodDelete, address, nil)
	if err != nil {
		return fmt.Errorf("failed to unlock state at %s: %w", b.location(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("failed to unlock state at %s: %s%s", b.location(), resp.Status, responseDetail(resp))
	}
	b.lockInfo, b.lockGen = nil, ""
	return nil
}

// readLock returns the lock object's contents and generation, or nil when
// state isn't locked.
func (b *gcsBackend) readLock(ctx context.Context) (*httpLockInfo, string, error) {
	lockObject := b.object + ".lock"
	resp, err := b.do(ctx, http.MethodGet, b.objectURL(lockObject), nil)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("%s%s", resp.Status, responseDetail(resp))
	}
	var meta struct {
		Generation string `json:"generation"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&meta); err != nil {
		return nil, "", err
	}

	data, err := b.do(ctx, http.MethodGet, b.objectURL(lockObject)+"?alt=media&generation="+url.QueryEscape(meta.Generation), nil)
	if err != nil {
		return nil, "", err
	}
	defer data.Body.Close()
	var info httpLockInfo
	if err := json.NewDecoder(data.Body).Decode(&info); err != nil {
		return nil, "", fmt.Errorf("unreadable lock object: %w", err)
	}
	return &info, meta.Generation, nil
}

// ForceUnlock deletes the lock object if it holds the given lock ID.
func (b *gcsBackend) ForceUnlock(id string) error {
	ctx := context.Background()
	info, gen, err := b.readLock(ctx)
	if err != nil {
		return fmt.Errorf("failed to read the lock on %s: %w", b.location(), err)
	}
	if info == nil {
		return fmt.Errorf("state is not locked")
	}
	if info.ID != id {
		return fmt.Errorf("the state lock has ID %q, not %q", info.ID, id)
	}
	address := b.objectURL(b.object+".lock") + "?ifGenerationMatch=" + url.QueryEscape(gen)
	resp, err := b.do(ctx, http.MethodDelete, address, nil)
	if err != nil {
		return fmt.Errorf("failed to unlock state at %s: %w", b.location(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to unlock state at %s: %s%s", b.location(), resp.Status, responseDetail(resp))
	}
	return nil
}
