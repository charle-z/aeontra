package brain

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"testing"
	"time"
)

// Run only in the synthetic aeontra-smoke scope, on the private candidate.
// Phase seed records a nonsecret synthetic receipt for phase restart to replay.
func TestExternalBrainCandidate(t *testing.T) {
	phase := os.Getenv("AEONTRA_BRAIN_ACCEPT_PHASE")
	if phase == "" {
		t.Skip("requires the private writable Brain candidate")
	}
	if phase != "seed" && phase != "restart" {
		t.Fatal("invalid acceptance phase")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	access := Access{Scope: "aeontra-smoke", Principal: "aeontra-smoke-writer"}
	opts := ExternalOptions{Endpoint: os.Getenv("AEONTRA_BRAIN_ACCEPT_ENDPOINT"), Socket: os.Getenv("AEONTRA_BRAIN_ACCEPT_SOCKET"),
		BrainID: os.Getenv("AEONTRA_BRAIN_ACCEPT_ID"), CredentialFile: os.Getenv("AEONTRA_BRAIN_ACCEPT_WRITER_FILE"),
		Access: access, Timeout: 10 * time.Second, AllowRead: true, AllowWrite: true,
		MaxRequestBytes: 256 << 10, MaxResponseBytes: 1 << 20}
	provider, err := OpenExternalProvider(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = provider.Close() })
	stampPath := os.Getenv("AEONTRA_BRAIN_ACCEPT_RECEIPT")
	const anchor = "acceptance-anchor"
	const linked = "acceptance-linked"
	var replay struct {
		Args map[string]any
		Hash string
	}
	if phase == "seed" {
		status, err := provider.Status(ctx, access)
		if err != nil || status.NoteCount != 0 {
			t.Fatalf("candidate must begin empty: %v", err)
		}
		draft := AgentDraft{Slug: anchor, Title: "Acceptance anchor", Type: TypeNote, Author: "agent:synthetic",
			Provenance: "Synthetic Aeontra integration test", Body: "A fixed private smoke fixture.",
			ReviewBy: time.Now().UTC().AddDate(0, 1, 0).Format("2006-01-02")}
		saved, err := provider.Write(ctx, access, draft)
		if err != nil || !saved.Saved || saved.Note.Version.Revision != 1 {
			t.Fatalf("anchor write: %v", err)
		}
		replay.Args = map[string]any{"project": access.Scope, "id": anchor, "requestId": saved.Note.Version.RequestID,
			"expectedRevision": 0, "title": draft.Title, "type": draft.Type, "body": draft.Body,
			"provenance": draft.Provenance, "reviewBy": draft.ReviewBy}
		replay.Hash = saved.Note.Version.Hash
		payload, err := json.Marshal(replay)
		if err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(stampPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = file.Write(payload)
		closeErr := file.Close()
		if err != nil || closeErr != nil {
			t.Fatal("could not retain synthetic receipt")
		}
		draft.Slug, draft.Title, draft.Body = linked, "Acceptance relation", "amethystfixture links to [[acceptance-anchor]]."
		if receipt, err := provider.Write(ctx, access, draft); err != nil || !receipt.Saved || receipt.Note.Version.Revision != 1 {
			t.Fatalf("link creation: %v", err)
		}
		draft.Body += " A second committed revision."
		if receipt, err := provider.Write(ctx, access, draft); err != nil || !receipt.Saved || receipt.Note.Version.Revision != 2 {
			t.Fatalf("link update: %v", err)
		}
	} else {
		data, err := os.ReadFile(stampPath)
		if err != nil || json.Unmarshal(data, &replay) != nil || replay.Args["project"] != access.Scope || replay.Args["id"] != anchor {
			t.Fatal("invalid synthetic replay fixture")
		}
	}
	var duplicate externalWriteReply
	if err := provider.client.call(ctx, "brain_write", replay.Args, &duplicate); err != nil ||
		!duplicate.Receipt.Saved || duplicate.Receipt.Hash != replay.Hash || duplicate.Receipt.Revision != 1 || duplicate.Receipt.RequestID != replay.Args["requestId"] {
		t.Fatalf("durable idempotent receipt did not replay: %v", err)
	}
	read, err := provider.Read(ctx, access, anchor)
	if err != nil || read.Note.Metadata.Author != "agent:aeontra-smoke-writer" || read.Note.Version.Hash != replay.Hash ||
		!slices.Equal(read.Backlinks, []string{linked}) || read.Relations.BacklinksTotal != 1 {
		t.Fatalf("canonical read and backlinks: %v", err)
	}
	source, err := provider.Read(ctx, access, linked)
	if err != nil || source.Note.Version.Revision != 2 || !slices.Equal(source.Note.Links, []string{anchor}) || len(source.Relations.BrokenLinks) != 0 {
		t.Fatalf("current revision or outgoing relation: %v", err)
	}
	var ignored json.RawMessage
	if err := provider.client.call(ctx, "brain_read", map[string]string{"project": "not-authorized", "id": anchor}, &ignored); !errors.Is(err, ErrRejected) {
		t.Fatalf("remote scope denial: %v", err)
	}
	reader := opts
	reader.AllowWrite = false
	reader.Access.Principal = "aeontra-smoke-reader"
	reader.CredentialFile = os.Getenv("AEONTRA_BRAIN_ACCEPT_READER_FILE")
	ro, err := OpenExternalProvider(ctx, reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ro.Close() })
	if err := ro.client.call(ctx, "brain_write", replay.Args, &ignored); !errors.Is(err, ErrRejected) {
		t.Fatalf("remote write permission denial: %v", err)
	}
	for {
		results, err := provider.Search(ctx, access, "amethystfixture", 3)
		if err == nil && len(results) > 0 && results[0].Slug == linked {
			break
		}
		if err != nil && !errors.Is(err, ErrIndexPending) {
			t.Fatalf("lexical search: %v", err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("lexical index did not become ready")
		case <-time.After(250 * time.Millisecond):
		}
	}
	status, err := provider.Status(ctx, access)
	if err != nil || !status.Ready || status.NoteCount != 2 || status.Pending.Lexical != 0 {
		t.Fatalf("final scoped status: %v", err)
	}
	t.Logf("private %s: persistence, exact replay, canonical read, relations, permissions and fresh search PASS", phase)
}
