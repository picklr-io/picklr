// Package http is the compiled-in http provider: the http_data data source,
// an HTTP request made while planning.
package http

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/decode"
)

// Provider implements the http provider.
type Provider struct {
	pb.UnimplementedProviderServer
	// retryWait is the pause before the first retry, doubled after each;
	// tests shorten it.
	retryWait time.Duration
}

// New returns an http provider.
func New() *Provider { return &Provider{retryWait: time.Second} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// RequestConfig is an http_data source's configuration.
type RequestConfig struct {
	URL                   string            `json:"url"`
	Method                string            `json:"method"`
	RequestHeaders        map[string]string `json:"requestHeaders"`
	RequestBody           *string           `json:"requestBody"`
	RequestTimeoutSeconds int               `json:"requestTimeoutSeconds"`
	ExpectedStatusCodes   []int             `json:"expectedStatusCodes"`
	Retries               int               `json:"retries"`
	CACertificate         string            `json:"caCertificate"`
	Insecure              bool              `json:"insecure"`
	Decode                string            `json:"decode"`
}

// Response is what an http_data source records.
type Response struct {
	URL                string            `json:"url"`
	StatusCode         int               `json:"status_code"`
	ResponseBody       string            `json:"response_body"`
	ResponseBodyBase64 string            `json:"response_body_base64"`
	ResponseHeaders    map[string]string `json:"response_headers"`
	// Decoded is the body parsed as `decode` asks, when set.
	Decoded any `json:"decoded,omitempty"`
}

// ReadData makes an http_data source's request.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	if req.Type != "http_data" {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	var cfg RequestConfig
	if err := json.Unmarshal(req.ConfigJson, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	resp, err := p.do(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("http_data: %w", err)
	}
	b, err := json.Marshal(resp)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: b}, nil
}

// permanentError is a failure a retry won't fix.
type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// do makes the request, retrying connection failures and unexpected 5xx
// responses.
func (p *Provider) do(ctx context.Context, cfg RequestConfig) (*Response, error) {
	client, err := cfg.client()
	if err != nil {
		return nil, err
	}
	wait := p.retryWait
	for attempt := 0; ; attempt++ {
		resp, err := cfg.once(ctx, client)
		var perm permanentError
		if err == nil || errors.As(err, &perm) || attempt >= cfg.Retries || ctx.Err() != nil {
			return resp, err
		}
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, err
		}
		wait *= 2
	}
}

func (cfg RequestConfig) client() (*http.Client, error) {
	timeout := time.Duration(cfg.RequestTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if cfg.CACertificate != "" || cfg.Insecure {
		tc := &tls.Config{InsecureSkipVerify: cfg.Insecure}
		if cfg.CACertificate != "" {
			pool, err := x509.SystemCertPool()
			if err != nil {
				pool = x509.NewCertPool()
			}
			if !pool.AppendCertsFromPEM([]byte(cfg.CACertificate)) {
				return nil, fmt.Errorf("caCertificate holds no PEM certificate")
			}
			tc.RootCAs = pool
		}
		transport.TLSClientConfig = tc
	}
	return &http.Client{Timeout: timeout, Transport: transport}, nil
}

func (cfg RequestConfig) once(ctx context.Context, client *http.Client) (*Response, error) {
	method := cfg.Method
	if method == "" {
		method = http.MethodGet
	}
	var body io.Reader
	if cfg.RequestBody != nil {
		body = strings.NewReader(*cfg.RequestBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, cfg.URL, body)
	if err != nil {
		return nil, permanentError{fmt.Errorf("%s %s: %w", method, cfg.URL, err)}
	}
	for k, v := range cfg.RequestHeaders {
		if strings.EqualFold(k, "Host") {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, cfg.URL, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: reading the response: %w", method, cfg.URL, err)
	}
	expected := cfg.ExpectedStatusCodes
	if len(expected) == 0 {
		expected = []int{http.StatusOK}
	}
	if !slices.Contains(expected, resp.StatusCode) {
		err := fmt.Errorf("%s %s returned %s, expected %s%s", method, cfg.URL, resp.Status, statusList(expected), excerpt(data))
		if resp.StatusCode >= 500 {
			return nil, err
		}
		return nil, permanentError{err}
	}
	out := &Response{
		URL:                cfg.URL,
		StatusCode:         resp.StatusCode,
		ResponseBodyBase64: base64.StdEncoding.EncodeToString(data),
		ResponseHeaders:    map[string]string{},
	}
	if utf8.Valid(data) {
		out.ResponseBody = string(data)
	}
	for k, v := range resp.Header {
		out.ResponseHeaders[k] = strings.Join(v, ", ")
	}
	if cfg.Decode != "" {
		v, err := decode.Decode(cfg.Decode, data)
		if err != nil {
			return nil, permanentError{fmt.Errorf("%s %s: %w", method, cfg.URL, err)}
		}
		out.Decoded = v
	}
	return out, nil
}

func statusList(codes []int) string {
	parts := make([]string, len(codes))
	for i, c := range codes {
		parts[i] = fmt.Sprint(c)
	}
	return strings.Join(parts, " or ")
}

// excerpt is the start of an error response's body, for the message.
func excerpt(data []byte) string {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || !utf8.Valid(data) {
		return ""
	}
	const limit = 200
	s := string(data)
	if len(s) > limit {
		s = s[:limit] + "..."
	}
	return ": " + s
}

// Plan, Apply and Read are never called: the provider has no resources.
func (p *Provider) Plan(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	return nil, fmt.Errorf("the http provider has no resource type %s", req.Type)
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	return nil, fmt.Errorf("the http provider has no resource type %s", req.Type)
}
