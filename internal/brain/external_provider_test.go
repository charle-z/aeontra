package brain

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testExternalBrainID = "10000000-0000-4000-8000-000000000001"

func syntheticExternalOptions(t *testing.T, endpoint string) ExternalOptions {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the private token-file fixture uses POSIX permissions")
	}
	path := filepath.Join(t.TempDir(), "bearer")
	if err := os.WriteFile(path, []byte(strings.Repeat("t", 48)), 0o600); err != nil {
		t.Fatal(err)
	}
	return ExternalOptions{Endpoint: endpoint, CredentialFile: path, BrainID: testExternalBrainID,
		Access: Access{Scope: "aeontra-smoke", Principal: "writer"}, AllowRead: true, AllowWrite: true,
		Timeout: 2 * time.Second, MaxRequestBytes: 256 << 10, MaxResponseBytes: 1 << 20}
}

func fakeExternalReply(w http.ResponseWriter, result any, failed bool) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1,
		"result": map[string]any{"isError": failed, "structuredContent": result}})
}

const fakeExternalStatus = `{"brainId":"` + testExternalBrainID + `","contractVersion":1,"projects":["aeontra-smoke"],"documents":1,
"lexicalPending":1,"vectorPending":1,"capabilities":{"read":true,"search":true,"write":true,"searchModes":["lexical"]}}`

func TestExternalProviderWriteRetryKeepsIdentityAndPayload(t *testing.T) {
	writes := make(chan []byte, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+strings.Repeat("t", 48) || r.URL.Path != "/mcp" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		data, _ := io.ReadAll(r.Body)
		var call struct {
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if json.Unmarshal(data, &call) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch call.Params.Name {
		case "brain_status":
			fakeExternalReply(w, json.RawMessage(fakeExternalStatus), false)
		case "brain_read":
			fakeExternalReply(w, json.RawMessage(`{"error":{"code":"NOT_FOUND","message":"private upstream message"}}`), true)
		case "brain_write":
			writes <- data
			if len(writes) == 1 {
				// Simulate a committed operation whose response was lost in transit.
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			fakeExternalReply(w, map[string]any{"receipt": map[string]any{"project": call.Params.Arguments["project"],
				"id": call.Params.Arguments["id"], "requestId": call.Params.Arguments["requestId"], "revision": 1,
				"saved": true, "committedAt": "2026-07-01T00:00:00Z", "hash": strings.Repeat("a", 64)},
				"indexing": externalIndexState{}}, false)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	opts := syntheticExternalOptions(t, server.URL+"/mcp")
	provider, err := OpenExternalProvider(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	draft := AgentDraft{Slug: "retry-note", Title: "Retry note", Type: TypeNote, Author: "agent:caller-label",
		Body: "synthetic body", Provenance: "synthetic test", ReviewBy: time.Now().UTC().AddDate(0, 0, 2).Format("2006-01-02")}
	if _, err := provider.Write(context.Background(), Access{Scope: "other", Principal: "writer"}, draft); err != ErrUnsupported {
		t.Fatalf("foreign scope write: %v", err)
	}
	receipt, err := provider.Write(context.Background(), opts.Access, draft)
	if err != nil || !receipt.Saved || receipt.Indexed || receipt.Note.Metadata.Author != "agent:writer" ||
		receipt.Note.Version == nil || !externalID.MatchString(receipt.Note.Version.RequestID) {
		t.Fatalf("receipt did not preserve the persistence distinction: %v", err)
	}
	if len(writes) != 2 {
		t.Fatalf("write dispatches=%d want two transports for one logical request", len(writes))
	}
	first, second := string(<-writes), string(<-writes)
	if first != second || strings.Contains(first, draft.Author) || !strings.Contains(first, receipt.Note.Version.RequestID) {
		t.Fatal("transport retry changed its key or payload, or forwarded client author")
	}
}

func TestExternalTransportRejectsRedirectsAndPrivateErrorText(t *testing.T) {
	redirected := make(chan struct{}, 1)
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected <- struct{}{} }))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/mcp?secret=canary", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	opts := syntheticExternalOptions(t, server.URL+"/mcp")
	client, err := openExternalTransport(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.client.CloseIdleConnections)
	var status externalStatusReply
	if err := client.call(context.Background(), "brain_status", struct{}{}, &status); !errors.Is(err, ErrRejected) || len(redirected) != 0 {
		t.Fatal("authenticated request followed an untrusted redirect")
	}
}

func TestExternalEndpointDistinguishesSnapshotReader(t *testing.T) {
	for _, endpoint := range []string{"http://127.0.0.1:38181/mcp", "http://127.0.0.1:18581/mcp",
		"http://192.0.2.1:38182/mcp", "http://localhost:38182/mcp", "https://brain.invalid/raw", "https://brain.invalid/mcp?token=value"} {
		if ValidateExternalEndpoint(endpoint, "") == nil {
			t.Errorf("unexpected accepted endpoint: %s", endpoint)
		}
	}
	for _, endpoint := range []string{"http://127.0.0.1:38182/mcp", "https://brain.invalid/mcp"} {
		if err := ValidateExternalEndpoint(endpoint, ""); err != nil {
			t.Errorf("valid endpoint rejected: %v", err)
		}
	}
}

func TestExternalProviderReadsOnlyBoundedCurrentEvidence(t *testing.T) {
	var mode atomic.Int32
	note := externalNote{Project: "aeontra-smoke", ID: "source-note", Hash: strings.Repeat("a", 64), Revision: 2,
		Title: "Authoritative source", Body: "Private fixture", Type: TypeNote, Author: "agent:writer", Trust: TrustWorking,
		CreatedAt: "2026-07-01T00:00:00Z", UpdatedAt: "2026-07-01T00:00:01Z", Links: []string{"missing-note"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call struct {
			Params struct {
				Name      string
				Arguments json.RawMessage
			}
		}
		_ = json.NewDecoder(r.Body).Decode(&call)
		switch call.Params.Name {
		case "brain_status":
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, ": heartbeat\r\nevent: message\r\ndata: {\"jsonrpc\":\"2.0\",\"id\":1,\"result\":{\"structuredContent\":"+strings.ReplaceAll(fakeExternalStatus, "\n", "")+"}}\r\n\r\n")
		case "brain_read":
			revision := int64(2)
			if mode.Load() == 1 {
				revision = 1 // A mismatched current graph must not be reported as authoritative.
			}
			fakeExternalReply(w, map[string]any{"note": note, "indexing": externalIndexState{LexicalRevision: 1},
				"reviewExpired": true, "relations": map[string]any{"revision": revision, "backlinks": []string{"backlink"},
					"brokenLinks": []string{"missing-note"}, "backlinksTotal": 1, "backlinksOffset": 0, "backlinksMore": false}}, false)
		case "brain_search":
			candidate := note
			if mode.Load() == 3 {
				candidate.Project = "foreign-project"
			}
			complete := mode.Load() != 2
			fakeExternalReply(w, map[string]any{"freshness": map[string]any{"lexicalPending": 0, "vectorPending": 1, "complete": complete},
				"results": []any{map[string]any{"note": candidate, "score": 0.8, "excerpt": strings.Repeat("p", 1000)}}}, false)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	opts := syntheticExternalOptions(t, server.URL+"/mcp")
	ctx := context.Background()
	wrong := opts
	wrong.BrainID = "10000000-0000-4000-8000-000000000002"
	if _, err := OpenExternalProvider(ctx, wrong); err == nil {
		t.Fatal("accepted another Brain ledger at the endpoint")
	}
	p, err := OpenExternalProvider(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if status, err := p.Status(ctx, opts.Access); err != nil || status.Ready || status.Pending.Lexical != 1 {
		t.Fatalf("index state=%+v %v", status, err)
	}
	if read, err := p.Read(ctx, opts.Access, note.ID); err != nil || !read.Note.Expired || read.Note.Version.LexicalRevision != 1 || len(read.Backlinks) != 1 {
		t.Fatalf("current read lost version or relations: %v", err)
	}
	mode.Store(1)
	if _, err := p.Read(ctx, opts.Access, note.ID); !errors.Is(err, errExternalResponse) {
		t.Fatalf("inconsistent graph not rejected: %v", err)
	}
	mode.Store(2)
	if _, err := p.Search(ctx, opts.Access, "reference", 3); !errors.Is(err, ErrIndexPending) {
		t.Fatalf("incomplete index not signaled: %v", err)
	}
	mode.Store(3)
	if _, err := p.Search(ctx, opts.Access, "reference", 3); !errors.Is(err, errExternalResponse) {
		t.Fatalf("foreign search result not rejected: %v", err)
	}
	mode.Store(0)
	if results, err := p.Search(ctx, opts.Access, "reference", 0); err != nil || len(results) != 1 || results[0].Slug != note.ID || len(results[0].Excerpt) > MaxExcerptBytes {
		t.Fatalf("valid bounded search: %v", err)
	}
	if _, err := p.Search(ctx, opts.Access, "\x00", 3); !errors.Is(err, ErrRejected) {
		t.Fatalf("invalid query: %v", err)
	}
	if _, err := p.Read(ctx, opts.Access, "invalid/slug"); !errors.Is(err, ErrRejected) {
		t.Fatalf("invalid note: %v", err)
	}
	for _, invalid := range []string{"event: message\n\n", "data: {}\ndata: {}\n", "event: unrelated\ndata: {}\n"} {
		if _, err := externalSSEMessage([]byte(invalid)); !errors.Is(err, errExternalResponse) {
			t.Fatal("accepted an ambiguous SSE result")
		}
	}
}
