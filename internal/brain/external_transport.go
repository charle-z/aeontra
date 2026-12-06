package brain

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var (
	externalTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{32,256}$`)
	ErrNotFound          = errors.New("brain: note or revision not found")
	ErrIndexPending      = errors.New("brain: lexical index is incomplete; retry search after checking status")
	errExternalResponse  = errors.New("brain: invalid external provider response")
	errExternalTransport = errors.New("brain: external provider transport unavailable")
)

// ExternalOptions configures one brain-latency contract-v1 authority. A Unix
// socket permits private access to a host-loopback service from a container.
type ExternalOptions struct {
	Endpoint, Socket, CredentialFile, BrainID string
	Access                                    Access
	Timeout                                   time.Duration
	MaxRequestBytes, MaxResponseBytes         int
	AllowRead, AllowWrite                     bool
}

func ValidateExternalEndpoint(value, socket string) error {
	endpoint, err := url.Parse(value)
	if err != nil || len(value) > 2048 || endpoint.Hostname() == "" || endpoint.Path != "/mcp" || endpoint.RawPath != "" ||
		endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" || strings.Contains(value, "#") {
		return errors.New("brain: invalid external endpoint")
	}
	loopback := endpoint.Scheme == "http" && endpoint.Hostname() == "127.0.0.1" && endpoint.Port() != ""
	if !(endpoint.Scheme == "https" && socket == "" || loopback) {
		return errors.New("brain: external endpoint requires HTTPS or explicit IPv4 loopback")
	}
	if loopback && (endpoint.Port() == "38181" || endpoint.Port() == "18581") {
		return errors.New("brain: a snapshot reader is not a writable brain endpoint")
	}
	if socket != "" && !filepath.IsAbs(socket) {
		return errors.New("brain: external socket must be absolute")
	}
	return nil
}

type externalTransport struct {
	client     *http.Client
	endpoint   string
	token      string
	requestMax int
	replyMax   int
}

func openExternalTransport(opts ExternalOptions) (*externalTransport, error) {
	if err := ValidateExternalEndpoint(opts.Endpoint, opts.Socket); err != nil {
		return nil, err
	}
	if opts.MaxRequestBytes < 1 || opts.MaxRequestBytes > 256<<10 || opts.MaxResponseBytes < 1 || opts.MaxResponseBytes > 1<<20 {
		return nil, errors.New("brain: invalid external request or response limit")
	}
	token, err := readExternalCredential(opts.CredentialFile)
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{Timeout: opts.Timeout}
	dial := dialer.DialContext
	if opts.Socket != "" {
		dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", opts.Socket)
		}
	}
	transport := &http.Transport{DialContext: dial, DisableCompression: true,
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, MaxIdleConnsPerHost: 2,
		MaxConnsPerHost: 8, IdleConnTimeout: 20 * time.Second, MaxResponseHeaderBytes: 8 << 10}
	return &externalTransport{client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}, endpoint: opts.Endpoint, token: token, requestMax: opts.MaxRequestBytes, replyMax: opts.MaxResponseBytes}, nil
}

func readExternalCredential(path string) (string, error) {
	invalid := errors.New("brain: external credential file is missing or unsafe")
	if !filepath.IsAbs(path) {
		return "", invalid
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Mode().Perm()&0o077 != 0 {
		return "", invalid
	}
	file, err := os.Open(path)
	if err != nil {
		return "", invalid
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) || info.Mode().Perm()&0o077 != 0 {
		return "", invalid
	}
	body, err := io.ReadAll(io.LimitReader(file, 258))
	token := strings.TrimSuffix(strings.TrimSuffix(string(body), "\n"), "\r")
	if err != nil || !externalTokenPattern.MatchString(token) {
		return "", invalid
	}
	return token, nil
}

// The server accepts stateless legacy tools/call requests. Its SDK can return a
// single SSE message even when the application requests JSON response mode.
func (t *externalTransport) call(ctx context.Context, name string, args, target any) error {
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": name, "arguments": args}})
	if err != nil || len(body) > t.requestMax {
		return ErrRejected
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, t.endpoint, bytes.NewReader(body))
	if err != nil {
		return ErrRejected
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("Authorization", "Bearer "+t.token)
	response, err := t.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errExternalTransport
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		return errExternalTransport
	}
	if response.StatusCode != http.StatusOK {
		return ErrRejected
	}
	media, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || (media != "application/json" && media != "text/event-stream") || response.ContentLength > int64(t.replyMax) {
		return errExternalResponse
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, int64(t.replyMax)+1))
	if err != nil {
		return errExternalTransport
	}
	if len(data) > t.replyMax {
		return errExternalResponse
	}
	if media == "text/event-stream" {
		data, err = externalSSEMessage(data)
		if err != nil {
			return err
		}
	}
	var reply struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Error   json.RawMessage `json:"error"`
		Result  struct {
			IsError    bool            `json:"isError"`
			Structured json.RawMessage `json:"structuredContent"`
		} `json:"result"`
	}
	if json.Unmarshal(data, &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != 1 || len(reply.Error) != 0 ||
		len(reply.Result.Structured) == 0 || reply.Result.Structured[0] != '{' {
		return errExternalResponse
	}
	if reply.Result.IsError {
		var failure struct{ Error struct{ Code string } }
		if json.Unmarshal(reply.Result.Structured, &failure) != nil {
			return errExternalResponse
		}
		switch failure.Error.Code {
		case "FORBIDDEN", "INVALID_INPUT":
			return ErrRejected
		case "NOT_FOUND":
			return ErrNotFound
		case "CONFLICT":
			return ErrConflict
		default:
			return errExternalTransport
		}
	}
	if json.Unmarshal(reply.Result.Structured, target) != nil {
		return errExternalResponse
	}
	return nil
}

func externalSSEMessage(data []byte) ([]byte, error) {
	var payload []byte
	for line := range bytes.SplitSeq(data, []byte{'\n'}) {
		line = bytes.TrimSuffix(line, []byte{'\r'})
		if len(line) == 0 || bytes.Equal(line, []byte("event: message")) || line[0] == ':' {
			continue
		}
		value, found := bytes.CutPrefix(line, []byte("data:"))
		if !found || payload != nil {
			return nil, errExternalResponse
		}
		payload = bytes.TrimSpace(value)
	}
	if len(payload) == 0 {
		return nil, errExternalResponse
	}
	return payload, nil
}
