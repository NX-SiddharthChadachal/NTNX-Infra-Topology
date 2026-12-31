package api

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// APIError carries the HTTP status and body from a failed Nutanix API call.
type APIError struct {
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("api error %d: %s", e.StatusCode, e.Message)
}

func (e *APIError) IsNotFound() bool     { return e.StatusCode == http.StatusNotFound }
func (e *APIError) IsUnauthorized() bool { return e.StatusCode == http.StatusUnauthorized }
func (e *APIError) IsServerError() bool  { return e.StatusCode >= 500 }
func (e *APIError) IsClientError() bool  { return e.StatusCode >= 400 && e.StatusCode < 500 }

// ClassifyStatus maps an HTTP status code to a simple health category.
func ClassifyStatus(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "healthy"
	case code >= 300 && code < 400:
		return "warning"
	default:
		return "failure"
	}
}

// MaxRawBytes caps a raw download. A report PDF is comfortably under this, and
// the limit means a hostile or broken endpoint cannot balloon memory the way an
// unbounded read would.
const MaxRawBytes = 64 << 20 // 64 MiB

// DefaultPort is the port every client talks to when it has no override of its
// own. Nutanix listens on 9440; tests point this at an httptest server.
var DefaultPort = APIPort

// BaseClient is a shared HTTP client for raw REST calls to Nutanix APIs.
type BaseClient struct {
	Host     string
	Username string
	Password string
	// Port overrides DefaultPort for this client alone. Empty means
	// DefaultPort.
	Port string
	HTTP *http.Client
}

// port is the port this client should use.
func (c *BaseClient) port() string {
	if c.Port != "" {
		return c.Port
	}
	if DefaultPort != "" {
		return DefaultPort
	}
	return APIPort
}

// url builds the absolute URL for an API path.
func (c *BaseClient) url(path string) string {
	return fmt.Sprintf("https://%s:%s%s", c.Host, c.port(), path)
}

// NewBaseClient creates a BaseClient with the given host, credentials, and TLS settings.
func NewBaseClient(host, username, password string, insecure bool, timeout time.Duration) *BaseClient {
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure}, //nolint:gosec
	}
	return &BaseClient{
		Host:     host,
		Username: username,
		Password: password,
		HTTP: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
	}
}

// DoJSON executes an HTTP request and decodes the JSON response into result.
// If body is non-nil it is JSON-encoded as the request body.
func (c *BaseClient) DoJSON(method, path string, body, result interface{}) (int, error) {
	url := c.url(path)

	var reqBody io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("marshal request body: %w", err)
		}
		reqBody = bytes.NewReader(b)
	}

	req, err := http.NewRequest(method, url, reqBody)
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.SetBasicAuth(c.Username, c.Password)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, fmt.Errorf("read response body: %w", err)
	}

	if resp.StatusCode >= 400 {
		return resp.StatusCode, &APIError{
			StatusCode: resp.StatusCode,
			Message:    string(data),
		}
	}

	if result != nil && len(data) > 0 {
		if err := json.Unmarshal(data, result); err != nil {
			return resp.StatusCode, fmt.Errorf("unmarshal response: %w", err)
		}
	}

	return resp.StatusCode, nil
}

// DoRaw executes a request and returns the response body untouched along with
// its Content-Type. Report downloads answer with PDF, CSV or ZIP, which DoJSON
// cannot handle because it always tries to unmarshal.
//
// accept may be empty, in which case anything is accepted. The body is capped
// at MaxRawBytes.
func (c *BaseClient) DoRaw(method, path, accept string) ([]byte, string, error) {
	req, err := http.NewRequest(method, c.url(path), nil)
	if err != nil {
		return nil, "", fmt.Errorf("create request: %w", err)
	}
	req.SetBasicAuth(c.Username, c.Password)
	if accept == "" {
		accept = "*/*"
	}
	req.Header.Set("Accept", accept)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxRawBytes))
	if err != nil {
		return nil, "", fmt.Errorf("read response body: %w", err)
	}
	contentType := resp.Header.Get("Content-Type")

	if resp.StatusCode >= 400 {
		return nil, contentType, &APIError{
			StatusCode: resp.StatusCode,
			Message:    string(data),
		}
	}
	return data, contentType, nil
}
