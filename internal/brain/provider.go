package brain

import (
	"context"
	"errors"
)

// Access is server-assigned. AgentDraft.Author is note provenance, not a principal.
type Access struct {
	Scope     string
	Principal string
}

// Capabilities describes operations supported by a provider for a binding.
type Capabilities struct {
	Search, Read, Write, Status bool
}

// WriteReceipt separates confirmed persistence from visibility in search. An error
// never confirms success. A caller must reconcile an unknown outcome before retrying.
type WriteReceipt struct {
	Note    Note
	Saved   bool
	Indexed bool
}

// Provider is the in-process Brain contract, not a remote wire schema. Providers
// must honor context deadlines and isolate operations by Access. The router never
// retries a write. Providers must not retry ambiguous writes without verified
// idempotency support.
type Provider interface {
	Capabilities(Access) Capabilities
	Search(context.Context, Access, string, int) ([]SearchResult, error)
	Read(context.Context, Access, string) (ReadResult, error)
	Write(context.Context, Access, AgentDraft) (WriteReceipt, error)
	Status(context.Context, Access) (IndexStatus, error)
	Close() error
}

// These optional operations need not be implemented by external providers.
type ContextProvider interface {
	Context(context.Context, Access, int) (string, error)
}

type ReindexProvider interface {
	Reindex(context.Context, Access) (IndexStatus, error)
}

type ConsoleProvider interface {
	ConsoleSnapshot(context.Context, Access) (ConsoleSnapshot, error)
}

var (
	ErrConflict       = errors.New("brain: write conflict")
	ErrRejected       = errors.New("brain: provider rejected the operation")
	ErrUnsupported    = errors.New("brain: operation is not supported by the selected provider")
	ErrOutcomeUnknown = errors.New("brain: write outcome is unknown; confirm state before retrying")
)

// NativeProvider adapts the initialized Markdown/Git/SQLite store. The store is
// already scoped to one instance by its dedicated, validated filesystem root.
type NativeProvider struct{ store *Store }

func NewNativeProvider(store *Store) *NativeProvider { return &NativeProvider{store: store} }

func (*NativeProvider) Capabilities(Access) Capabilities {
	return Capabilities{Search: true, Read: true, Write: true, Status: true}
}

func (p *NativeProvider) Search(ctx context.Context, _ Access, query string, topK int) ([]SearchResult, error) {
	return p.store.Search(ctx, query, topK)
}

func (p *NativeProvider) Read(ctx context.Context, _ Access, slug string) (ReadResult, error) {
	note, err := p.store.FindBySlug(slug)
	if err != nil {
		return ReadResult{}, err
	}
	backlinks, err := p.store.Backlinks(ctx, slug)
	if err != nil {
		return ReadResult{}, err
	}
	return ReadResult{Note: note, Backlinks: backlinks}, nil
}

func (p *NativeProvider) Write(ctx context.Context, _ Access, draft AgentDraft) (WriteReceipt, error) {
	return p.store.writeAgent(ctx, draft)
}

func (p *NativeProvider) Status(ctx context.Context, _ Access) (IndexStatus, error) {
	return p.store.IndexStatus(ctx)
}

func (p *NativeProvider) Reindex(ctx context.Context, _ Access) (IndexStatus, error) {
	return p.store.Reindex(ctx)
}

func (p *NativeProvider) Context(ctx context.Context, _ Access, limit int) (string, error) {
	return p.store.ContextDigest(ctx, limit)
}

func (p *NativeProvider) ConsoleSnapshot(ctx context.Context, _ Access) (ConsoleSnapshot, error) {
	return p.store.ConsoleSnapshot(ctx)
}

func (p *NativeProvider) Close() error { return p.store.Close() }
