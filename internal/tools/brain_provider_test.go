package tools

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/quick"
	"time"

	"github.com/charle-z/mcp-devbox/internal/audit"
	"github.com/charle-z/mcp-devbox/internal/brain"
	"github.com/charle-z/mcp-devbox/internal/config"
)

type testBrainProvider struct {
	caps       brain.Capabilities
	write      func(context.Context, brain.Access, brain.AgentDraft) (brain.WriteReceipt, error)
	search     func(context.Context, brain.Access, string, int) ([]brain.SearchResult, error)
	read       func(context.Context, brain.Access, string) (brain.ReadResult, error)
	status     func(context.Context, brain.Access) (brain.IndexStatus, error)
	writeCount atomic.Int32
	closeCount atomic.Int32
}

func (p *testBrainProvider) Capabilities(brain.Access) brain.Capabilities { return p.caps }

func (p *testBrainProvider) Write(ctx context.Context, access brain.Access, draft brain.AgentDraft) (brain.WriteReceipt, error) {
	p.writeCount.Add(1)
	return p.write(ctx, access, draft)
}

func (p *testBrainProvider) Search(ctx context.Context, access brain.Access, query string, topK int) ([]brain.SearchResult, error) {
	return p.search(ctx, access, query, topK)
}

func (p *testBrainProvider) Read(ctx context.Context, access brain.Access, slug string) (brain.ReadResult, error) {
	return p.read(ctx, access, slug)
}

func (p *testBrainProvider) Status(ctx context.Context, access brain.Access) (brain.IndexStatus, error) {
	return p.status(ctx, access)
}

func (p *testBrainProvider) Close() error { p.closeCount.Add(1); return nil }

func bindTestBrain(t *testing.T, provider brain.Provider, access brain.Access, timeout time.Duration) (*BrainCapability, *bytes.Buffer) {
	t.Helper()
	service, _ := newTestService(t, config.ModeReadOnly)
	logs := &bytes.Buffer{}
	capability := &BrainCapability{serviceCore: &serviceCore{pol: service.pol, log: audit.New(logs)}}
	if err := capability.BindBrainProvider(provider, access, timeout); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = capability.Close() })
	return capability, logs
}

func TestBrainProviderWriteOutcomesAndAudit(t *testing.T) {
	const canary = "private-content-do-not-log"
	access := brain.Access{Scope: "private-scope", Principal: "authorized-service"}
	draft := brain.AgentDraft{Slug: "some-note", Body: canary, Author: "agent:untrusted-label"}
	note := brain.Note{Metadata: brain.Metadata{Slug: draft.Slug}, Trust: brain.TrustWorking}
	for _, tc := range []struct {
		name      string
		receipt   brain.WriteReceipt
		failure   error
		want      error
		ungranted bool
	}{
		{name: "saved but not indexed", receipt: brain.WriteReceipt{Note: note, Saved: true}},
		{name: "saved and indexed", receipt: brain.WriteReceipt{Note: note, Saved: true, Indexed: true}},
		{name: "not saved", receipt: brain.WriteReceipt{Note: note, Indexed: true}, want: brain.ErrOutcomeUnknown},
		{name: "conflict", failure: brain.ErrConflict, want: brain.ErrConflict},
		{name: "rejected", failure: brain.ErrRejected, want: brain.ErrRejected},
		{name: "timeout", failure: context.DeadlineExceeded, want: brain.ErrOutcomeUnknown},
		{name: "untyped failure", failure: errors.New("transport failed"), want: brain.ErrOutcomeUnknown},
		{name: "capability denied", ungranted: true, want: brain.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider := &testBrainProvider{caps: brain.Capabilities{Write: !tc.ungranted}}
			provider.write = func(_ context.Context, got brain.Access, gotDraft brain.AgentDraft) (brain.WriteReceipt, error) {
				if got != access || gotDraft != draft {
					t.Fatal("scope, principal, or draft changed on dispatch")
				}
				if tc.failure != nil {
					return brain.WriteReceipt{Note: note, Saved: true}, fmt.Errorf("%s: %w", canary, tc.failure)
				}
				return tc.receipt, nil
			}
			capability, logs := bindTestBrain(t, provider, access, time.Second)
			receipt, err := capability.writeBrain(context.Background(), draft)
			if !errors.Is(err, tc.want) || receipt.Saved != (tc.want == nil) || receipt.Indexed != (tc.want == nil && tc.receipt.Indexed) {
				t.Fatalf("receipt=%+v err=%v", receipt, err)
			}
			// The public projection also must not return a success note on rejection.
			publicNote, publicErr := capability.BrainWrite(context.Background(), draft)
			if !errors.Is(publicErr, tc.want) || (publicNote.Metadata.Slug != "") != (tc.want == nil) {
				t.Fatalf("note=%+v err=%v", publicNote, publicErr)
			}
			wantCalls := int32(2) // two explicit requests; no implicit retry
			if tc.ungranted {
				wantCalls = 0
			}
			if provider.writeCount.Load() != wantCalls {
				t.Fatalf("write calls=%d want=%d", provider.writeCount.Load(), wantCalls)
			}
			for _, private := range []string{canary, access.Scope, access.Principal, draft.Author, draft.Slug} {
				if strings.Contains(logs.String()+fmt.Sprint(publicErr), private) {
					t.Fatal("private provider data leaked to audit or errors")
				}
			}
		})
	}
}

func TestBrainProviderTimeoutAndSelectionWhileWriteIsInFlight(t *testing.T) {
	access := brain.Access{Scope: "work", Principal: "aeontra"}
	entered := make(chan struct{})
	provider := &testBrainProvider{caps: brain.Capabilities{Write: true}}
	provider.write = func(ctx context.Context, _ brain.Access, _ brain.AgentDraft) (brain.WriteReceipt, error) {
		close(entered)
		<-ctx.Done()
		return brain.WriteReceipt{}, ctx.Err()
	}
	capability, _ := bindTestBrain(t, provider, access, 25*time.Millisecond)
	other := &testBrainProvider{caps: brain.Capabilities{Write: true}}
	done := make(chan error, 1)
	go func() {
		_, err := capability.BrainWrite(context.Background(), brain.AgentDraft{Slug: "some-note"})
		done <- err
	}()
	<-entered
	if err := capability.BindBrainProvider(other, brain.Access{Scope: "other", Principal: access.Principal}, time.Second); err == nil {
		t.Fatal("reconfigured a live binding")
	}
	if err := <-done; !errors.Is(err, brain.ErrOutcomeUnknown) || provider.writeCount.Load() != 1 || other.writeCount.Load() != 0 {
		t.Fatalf("err=%v selected=%d other=%d", err, provider.writeCount.Load(), other.writeCount.Load())
	}
	if _, err := capability.BrainContext(context.Background(), 1); !errors.Is(err, brain.ErrUnsupported) {
		t.Fatalf("missing context capability: %v", err)
	}
	if _, err := capability.BrainIndex(context.Background(), "reindex"); !errors.Is(err, brain.ErrUnsupported) {
		t.Fatalf("missing reindex capability: %v", err)
	}
	if _, err := capability.BrainConsoleSnapshot(context.Background()); !errors.Is(err, brain.ErrUnsupported) {
		t.Fatalf("missing console capability: %v", err)
	}
}

func TestBrainProviderReadAndStatusStayInAuthorizedScope(t *testing.T) {
	access := brain.Access{Scope: "instance-a", Principal: "service-a"}
	provider := &testBrainProvider{caps: brain.Capabilities{Read: true, Status: true}}
	provider.read = func(ctx context.Context, got brain.Access, slug string) (brain.ReadResult, error) {
		if got != access || slug != "some-note" {
			t.Fatal("read received the wrong authority or slug")
		}
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("read received no configured deadline")
		}
		return brain.ReadResult{}, fmt.Errorf("private-read-detail: %w", context.DeadlineExceeded)
	}
	provider.status = func(_ context.Context, got brain.Access) (brain.IndexStatus, error) {
		if got != access {
			t.Fatal("status received the wrong authority")
		}
		return brain.IndexStatus{Ready: false, NoteCount: 1}, nil
	}
	capability, logs := bindTestBrain(t, provider, access, time.Second)
	if _, err := capability.BrainRead(context.Background(), "some-note"); err != context.DeadlineExceeded {
		t.Fatalf("opaque read timeout: %v", err)
	}
	if status, err := capability.BrainIndex(context.Background(), "status"); err != nil || status.Ready || status.NoteCount != 1 {
		t.Fatalf("provider-specific status=%+v err=%v", status, err)
	}
	if strings.Contains(logs.String(), "private-read-detail") {
		t.Fatal("read diagnostics appeared in audit data")
	}
}

func TestBrainProviderQueriesStayInTheirBinding(t *testing.T) {
	providerFor := func(name string) *testBrainProvider {
		p := &testBrainProvider{caps: brain.Capabilities{Search: true}}
		p.search = func(_ context.Context, access brain.Access, query string, _ int) ([]brain.SearchResult, error) {
			return []brain.SearchResult{{Title: strings.Join([]string{name, access.Scope, access.Principal, query}, "/")}}, nil
		}
		return p
	}
	a, b := providerFor("provider-a"), providerFor("provider-b")
	bindings := []struct {
		p    *testBrainProvider
		name string
		a    brain.Access
	}{
		{a, "provider-a", brain.Access{Scope: "scope-a", Principal: "principal-a"}},
		{b, "provider-b", brain.Access{Scope: "scope-a", Principal: "principal-a"}},
		{a, "provider-a", brain.Access{Scope: "scope-b", Principal: "principal-a"}},
		{a, "provider-a", brain.Access{Scope: "scope-a", Principal: "principal-b"}},
	}
	var caps []*BrainCapability
	for _, binding := range bindings {
		capability, _ := bindTestBrain(t, binding.p, binding.a, time.Second)
		caps = append(caps, capability)
	}
	// Repeat identical queries in arbitrary concurrent routing sequences.
	if err := quick.Check(func(sequence []byte) bool {
		var wg sync.WaitGroup
		var bad atomic.Bool
		for _, item := range sequence {
			i := int(item) % len(caps)
			wg.Go(func() {
				binding := bindings[i]
				want := binding.name + "/" + binding.a.Scope + "/" + binding.a.Principal + "/same-query"
				result, err := caps[i].BrainSearch(context.Background(), "same-query", 1)
				if err != nil || len(result) != 1 || result[0].Title != want {
					bad.Store(true)
				}
			})
		}
		wg.Wait()
		return !bad.Load()
	}, nil); err != nil {
		t.Fatal(err)
	}
}
