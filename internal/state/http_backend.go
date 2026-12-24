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
	"strconv"
	"strings"
	"time"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/logging"
)

// httpBackend keeps state on an HTTP server using the protocol of
// Terraform's http backend: GET reads the state, the update method (POST by
// default) writes it, and optional lock and unlock requests carry a JSON
// lock description.
type httpBackend struct {
	address       string
	updateMethod  string
	lockAddress   string
	lockMethod    string
	unlockAddress string
	unlockMethod  string
	username      string
	password      string
	headers       http.Header
	retryMax      int
	retryWaitMin  time.Duration
	retryWaitMax  time.Duration

	evaluator *eval.Evaluator
	client    *http.Client
	lock      *httpLockInfo
}

// httpLockInfo is the lock description sent with LOCK and UNLOCK requests.
type httpLockInfo struct {
	ID        string `json:"ID"`
	Operation string `json:"Operation"`
	Info      string `json:"Info"`
	Who       string `json:"Who"`
	Version   string `json:"Version"`
	Created   string `json:"Created"`
	Path      string `json:"Path"`
}

func newHTTPBackend(config map[string]string, evaluator *eval.Evaluator) (Backend, error) {
	address := config["address"]
	if address == "" {
		return nil, fmt.Errorf("http backend requires 'address' configuration")
	}
	if _, err := url.ParseRequestURI(address); err != nil {
		return nil, fmt.Errorf("http backend: invalid address %q: %w", address, err)
	}

	b := &httpBackend{
		address:       address,
		updateMethod:  orDefault(config["update_method"], http.MethodPost),
		lockAddress:   config["lock_address"],
		lockMethod:    orDefault(config["lock_method"], "LOCK"),
		unlockAddress: orDefault(config["unlock_address"], config["lock_address"]),
		unlockMethod:  orDefault(config["unlock_method"], "UNLOCK"),
		username:      orDefault(config["username"], os.Getenv("PICKLR_HTTP_USERNAME")),
		password:      orDefault(config["password"], os.Getenv("PICKLR_HTTP_PASSWORD")),
		headers:       httpHeaders(config, os.Environ()),
		retryMax:      2,
		retryWaitMin:  time.Second,
		retryWaitMax:  30 * time.Second,
		evaluator:     evaluator,
		client:        &http.Client{Timeout: 30 * time.Second},
	}
	tlsConfig, err := httpTLSConfig(config)
	if err != nil {
		return nil, fmt.Errorf("http backend: %w", err)
	}
	if tlsConfig != nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.TLSClientConfig = tlsConfig
		b.client.Transport = transport
	}
	for key, dest := range map[string]*int{"retry_max": &b.retryMax} {
		if v := config[key]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("http backend: invalid %s %q", key, v)
			}
			*dest = n
		}
	}
	for key, dest := range map[string]*time.Duration{"retry_wait_min": &b.retryWaitMin, "retry_wait_max": &b.retryWaitMax} {
		if v := config[key]; v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("http backend: invalid %s %q", key, v)
			}
			*dest = time.Duration(n) * time.Second
		}
	}
	return b, nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// do sends a request, retrying connection failures and 429 and 5xx answers
// up to retryMax times with exponential backoff. The last attempt's
// response or error is returned as it is.
func (b *httpBackend) do(ctx context.Context, method, address string, body []byte) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		resp, err := b.send(ctx, method, address, body)
		if attempt >= b.retryMax || ctx.Err() != nil || !retryable(resp, err) {
			return resp, err
		}
		delay := b.retryDelay(attempt, resp)
		reason := "connection failed"
		if err == nil {
			reason = resp.Status
			resp.Body.Close()
		}
		logging.Logger().Warn("retrying http backend request", "method", method, "address", address, "reason", reason, "attempt", attempt+1, "of", b.retryMax, "delay", delay)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

// retryable reports whether a request is worth sending again.
func retryable(resp *http.Response, err error) bool {
	if err != nil {
		return true
	}
	return resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
}

// retryDelay is retryWaitMin doubled for each earlier retry, or the
// server's Retry-After seconds, at most retryWaitMax.
func (b *httpBackend) retryDelay(attempt int, resp *http.Response) time.Duration {
	delay := b.retryWaitMin << min(attempt, 30)
	if resp != nil {
		if secs, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && secs >= 0 {
			delay = time.Duration(secs) * time.Second
		}
	}
	if delay < 0 || delay > b.retryWaitMax {
		delay = b.retryWaitMax
	}
	return delay
}

func (b *httpBackend) send(ctx context.Context, method, address string, body []byte) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, reader)
	if err != nil {
		return nil, err
	}
	for name, values := range b.headers {
		req.Header[name] = values
	}
	if b.username != "" || b.password != "" {
		req.SetBasicAuth(b.username, b.password)
	}
	return b.client.Do(req)
}

func (b *httpBackend) Read(ctx context.Context) (*ir.State, error) {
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
func (b *httpBackend) ReadRaw(ctx context.Context) ([]byte, error) {
	resp, err := b.do(ctx, http.MethodGet, b.address, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to read state from %s: %w", b.address, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotFound:
		return nil, nil
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("failed to read state from %s: %s%s", b.address, resp.Status, responseDetail(resp))
	}

	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read state from %s: %w", b.address, err)
	}
	if len(bytes.TrimSpace(content)) == 0 {
		return nil, nil
	}
	return content, nil
}

func (b *httpBackend) Write(ctx context.Context, state *ir.State) error {
	data, err := encodeState(state)
	if err != nil {
		return err
	}

	address := b.address
	if b.lock != nil {
		// Tell the server which lock this write belongs to.
		u, err := url.Parse(address)
		if err != nil {
			return fmt.Errorf("invalid address %q: %w", address, err)
		}
		q := u.Query()
		q.Set("ID", b.lock.ID)
		u.RawQuery = q.Encode()
		address = u.String()
	}

	resp, err := b.do(ctx, b.updateMethod, address, data)
	if err != nil {
		return fmt.Errorf("failed to write state to %s: %w", b.address, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("failed to write state to %s: %s%s", b.address, resp.Status, responseDetail(resp))
	}
	return nil
}

func (b *httpBackend) Lock() error {
	if b.lockAddress == "" {
		return nil
	}

	info := &httpLockInfo{
		ID:        NewLineage(),
		Operation: "picklr",
		Who:       lockOwner(),
		Created:   time.Now().UTC().Format(time.RFC3339),
		Path:      b.address,
	}
	body, _ := json.Marshal(info)

	resp, err := b.do(context.Background(), b.lockMethod, b.lockAddress, body)
	if err != nil {
		return fmt.Errorf("failed to lock state at %s: %w", b.lockAddress, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		b.lock = info
		return nil
	case http.StatusLocked, http.StatusConflict:
		var existing httpLockInfo
		if data, err := io.ReadAll(resp.Body); err == nil {
			_ = json.Unmarshal(data, &existing)
		}
		return &LockedError{ID: existing.ID, Who: existing.Who, Created: existing.Created}
	default:
		return fmt.Errorf("failed to lock state at %s: %s%s", b.lockAddress, resp.Status, responseDetail(resp))
	}
}

func (b *httpBackend) Unlock() error {
	if b.lock == nil || b.unlockAddress == "" {
		return nil
	}
	return b.unlock(b.lock)
}

// ForceUnlock sends the unlock request for another process's lock.
func (b *httpBackend) ForceUnlock(id string) error {
	if b.unlockAddress == "" {
		return fmt.Errorf("the http backend has no lockAddress, so state is never locked")
	}
	return b.unlock(&httpLockInfo{ID: id})
}

func (b *httpBackend) unlock(info *httpLockInfo) error {
	body, _ := json.Marshal(info)
	resp, err := b.do(context.Background(), b.unlockMethod, b.unlockAddress, body)
	if err != nil {
		return fmt.Errorf("failed to unlock state at %s: %w", b.unlockAddress, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("failed to unlock state at %s: %s%s", b.unlockAddress, resp.Status, responseDetail(resp))
	}
	b.lock = nil
	return nil
}

// responseDetail returns the start of an error response body, for messages.
func responseDetail(resp *http.Response) string {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	if s := string(bytes.TrimSpace(data)); s != "" {
		return ": " + s
	}
	return ""
}

// UnlockedReason says the state isn't locked without a lock address.
func (b *httpBackend) UnlockedReason() string {
	if b.lockAddress != "" {
		return ""
	}
	return "the http backend has no lockAddress, so two commands can change state at the same time: set lockAddress in Backend.Http"
}

// httpHeaderEnvPrefix starts environment variables that add a header to
// every HTTP backend request.
const httpHeaderEnvPrefix = "PICKLR_HTTP_HEADER_"

// httpHeaders collects the headers to send: PICKLR_HTTP_HEADER_<NAME>
// variables from env (NAME's underscores become dashes), then the
// configuration's header:<Name> settings, which win.
func httpHeaders(config map[string]string, env []string) http.Header {
	headers := http.Header{}
	for _, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, httpHeaderEnvPrefix) || len(name) == len(httpHeaderEnvPrefix) {
			continue
		}
		headers.Set(strings.ReplaceAll(strings.TrimPrefix(name, httpHeaderEnvPrefix), "_", "-"), value)
	}
	for key, value := range config {
		if name, ok := strings.CutPrefix(key, "header:"); ok && name != "" {
			headers.Set(name, value)
		}
	}
	return headers
}
