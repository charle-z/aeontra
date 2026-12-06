package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/charle-z/mcp-devbox/internal/audit"
	brainpkg "github.com/charle-z/mcp-devbox/internal/brain"
)

// ErrBrainNotConfigured is intentionally identical for every disabled Brain action.
// It reveals no path, configuration name, or partial capability state.
var ErrBrainNotConfigured = errors.New("brain is not configured")

// BrainReadResult preserves the public alias while the domain owns its JSON shape.
type BrainReadResult = brainpkg.ReadResult

// BrainCapability owns one isolated Brain binding. It shares the service audit and
// redaction core but never receives or mutates repository roots.
type BrainCapability struct {
	*serviceCore
	mu      sync.RWMutex
	binding *brainBinding
	closed  bool
}

type brainBinding struct {
	provider brainpkg.Provider
	access   brainpkg.Access
	timeout  time.Duration
}

// BindBrainProvider fixes the startup selection. Reconfiguration requires a new
// runtime; a call in flight can never be redirected to a different provider.
func (c *BrainCapability) BindBrainProvider(provider brainpkg.Provider, access brainpkg.Access, timeout time.Duration) error {
	if provider == nil || strings.TrimSpace(access.Scope) == "" || strings.TrimSpace(access.Principal) == "" || timeout < 0 {
		return errors.New("brain: invalid provider binding")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.binding != nil || c.closed {
		return errors.New("brain: provider binding cannot be changed on a running service")
	}
	c.binding = &brainBinding{provider: provider, access: access, timeout: timeout}
	return nil
}

// Available reports only whether a provider was attached at startup.
func (c *BrainCapability) Available() bool {
	if c == nil {
		return false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.binding != nil
}

func (c *BrainCapability) acquire(ctx context.Context) (*brainBinding, context.Context, func(), error) {
	if c == nil {
		return nil, nil, nil, ErrBrainNotConfigured
	}
	c.mu.RLock()
	if c.binding == nil {
		c.mu.RUnlock()
		return nil, nil, nil, ErrBrainNotConfigured
	}
	if ctx == nil {
		c.mu.RUnlock()
		return nil, nil, nil, errors.New("brain: context is required")
	}
	if ctx.Err() != nil {
		c.mu.RUnlock()
		return nil, nil, nil, ctx.Err()
	}
	if c.binding.timeout == 0 {
		return c.binding, ctx, c.mu.RUnlock, nil
	}
	ctx, cancel := context.WithTimeout(ctx, c.binding.timeout)
	return c.binding, ctx, func() { cancel(); c.mu.RUnlock() }, nil
}

func (c *BrainCapability) Close() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	binding := c.binding
	c.binding = nil
	c.closed = true
	c.mu.Unlock()
	if binding == nil {
		return nil
	}
	return binding.safeError(binding.provider.Close(), false)
}

// Provider failures may contain arbitrary private material. Only preserve
// known classifications (or the native store's existing local diagnostics).
func (b *brainBinding) safeError(err error, write bool) error {
	if err == nil {
		return nil
	}
	if _, native := b.provider.(*brainpkg.NativeProvider); native {
		return err
	}
	if write && (errors.Is(err, brainpkg.ErrOutcomeUnknown) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
		return brainpkg.ErrOutcomeUnknown
	}
	for _, safe := range []error{brainpkg.ErrConflict, brainpkg.ErrRejected, brainpkg.ErrUnsupported, brainpkg.ErrNotFound, brainpkg.ErrIndexPending, context.DeadlineExceeded, context.Canceled} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	if write {
		return brainpkg.ErrOutcomeUnknown
	}
	return errors.New("brain: provider operation failed")
}

func finishBrainSpan(span *audit.Span, args string, err error) {
	decision := audit.Allow
	if err != nil {
		decision = audit.Error
		if errors.Is(err, ErrBrainNotConfigured) || errors.Is(err, brainpkg.ErrUnsupported) {
			decision = audit.Deny
		}
		// The provider error and input content are never audit data.
		err = errors.New("brain operation did not complete")
	}
	span.Finish(decision, args, nil, err)
}

// BrainSearch performs bounded demand-driven retrieval without auditing the query.
func (c *BrainCapability) BrainSearch(ctx context.Context, query string, topK int) (results []brainpkg.SearchResult, err error) {
	span := c.log.Start("brain_search")
	defer func() { finishBrainSpan(span, fmt.Sprintf("top_k=%d", topK), err) }()
	binding, ctx, release, err := c.acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if !binding.provider.Capabilities(binding.access).Search {
		return nil, brainpkg.ErrUnsupported
	}
	results, err = binding.provider.Search(ctx, binding.access, query, topK)
	if err != nil {
		return nil, binding.safeError(err, false)
	}
	results = slices.Clone(results)
	for index := range results {
		results[index].Title = c.redact(results[index].Title)
		results[index].Provenance = c.redact(results[index].Provenance)
		results[index].Excerpt = c.redact(results[index].Excerpt)
	}
	return results, nil
}

// BrainRead returns one redacted note and its bounded backlinks.
func (c *BrainCapability) BrainRead(ctx context.Context, slug string) (result BrainReadResult, err error) {
	span := c.log.Start("brain_read")
	defer func() { finishBrainSpan(span, "note", err) }()
	binding, ctx, release, err := c.acquire(ctx)
	if err != nil {
		return BrainReadResult{}, err
	}
	defer release()
	if !binding.provider.Capabilities(binding.access).Read {
		return BrainReadResult{}, brainpkg.ErrUnsupported
	}
	result, err = binding.provider.Read(ctx, binding.access, slug)
	if err != nil {
		return BrainReadResult{}, binding.safeError(err, false)
	}
	result.Note = c.redactBrainNote(result.Note)
	return result, nil
}

// BrainWrite creates or updates only one working note. The draft body/provenance are
// never included in audit args or returned errors.
func (c *BrainCapability) BrainWrite(ctx context.Context, draft brainpkg.AgentDraft) (note brainpkg.Note, err error) {
	span := c.log.Start("brain_write")
	defer func() { finishBrainSpan(span, "working note", err) }()
	receipt, err := c.writeBrain(ctx, draft)
	return receipt.Note, err
}

func (c *BrainCapability) writeBrain(ctx context.Context, draft brainpkg.AgentDraft) (brainpkg.WriteReceipt, error) {
	binding, ctx, release, err := c.acquire(ctx)
	if err != nil {
		return brainpkg.WriteReceipt{}, err
	}
	defer release()
	if !binding.provider.Capabilities(binding.access).Write {
		return brainpkg.WriteReceipt{}, brainpkg.ErrUnsupported
	}
	receipt, err := binding.provider.Write(ctx, binding.access, draft)
	if err != nil {
		return brainpkg.WriteReceipt{}, binding.safeError(err, true)
	}
	if !receipt.Saved || receipt.Note.Metadata.Slug != draft.Slug || receipt.Note.Trust != brainpkg.TrustWorking {
		return brainpkg.WriteReceipt{}, brainpkg.ErrOutcomeUnknown
	}
	receipt.Note = c.redactBrainNote(receipt.Note)
	return receipt, nil
}

func (c *BrainCapability) redactBrainNote(note brainpkg.Note) brainpkg.Note {
	note.Metadata.Title = c.redact(note.Metadata.Title)
	note.Metadata.Provenance = c.redact(note.Metadata.Provenance)
	note.Metadata.ConsoleLabel = c.redact(note.Metadata.ConsoleLabel)
	note.Metadata.ConsoleSummary = c.redact(note.Metadata.ConsoleSummary)
	note.Body = c.redact(note.Body)
	return note
}

// BrainIndex returns status or performs one serialized full reindex.
func (c *BrainCapability) BrainIndex(ctx context.Context, action string) (status brainpkg.IndexStatus, err error) {
	span := c.log.Start("brain_index")
	auditAction := "invalid"
	defer func() { finishBrainSpan(span, "action="+auditAction, err) }()
	binding, ctx, release, err := c.acquire(ctx)
	if err != nil {
		return brainpkg.IndexStatus{}, err
	}
	defer release()
	switch action {
	case "status":
		auditAction = "status"
		if !binding.provider.Capabilities(binding.access).Status {
			return brainpkg.IndexStatus{}, brainpkg.ErrUnsupported
		}
		status, err = binding.provider.Status(ctx, binding.access)
	case "reindex":
		auditAction = "reindex"
		provider, ok := binding.provider.(brainpkg.ReindexProvider)
		if !ok {
			return brainpkg.IndexStatus{}, brainpkg.ErrUnsupported
		}
		status, err = provider.Reindex(ctx, binding.access)
	default:
		return brainpkg.IndexStatus{}, errors.New("brain index action is invalid")
	}
	if err != nil {
		return brainpkg.IndexStatus{}, binding.safeError(err, false)
	}
	return status, nil
}

// BrainConsoleSnapshot returns aggregate cache state and an opaque bounded graph.
// It never exposes note metadata, slugs, titles, provenance, or bodies.
func (c *BrainCapability) BrainConsoleSnapshot(ctx context.Context) (snapshot brainpkg.ConsoleSnapshot, err error) {
	span := c.log.Start("brain_console_snapshot")
	defer func() { finishBrainSpan(span, "aggregate graph", err) }()
	binding, ctx, release, err := c.acquire(ctx)
	if err != nil {
		return brainpkg.ConsoleSnapshot{}, err
	}
	defer release()
	provider, ok := binding.provider.(brainpkg.ConsoleProvider)
	if !ok {
		return brainpkg.ConsoleSnapshot{}, brainpkg.ErrUnsupported
	}
	snapshot, err = provider.ConsoleSnapshot(ctx, binding.access)
	if err != nil {
		return brainpkg.ConsoleSnapshot{}, binding.safeError(err, false)
	}
	return snapshot, nil
}

// BrainContext returns the bounded one-line-per-note digest, never note bodies.
func (c *BrainCapability) BrainContext(ctx context.Context, limit int) (digest string, err error) {
	span := c.log.Start("brain_context")
	defer func() { finishBrainSpan(span, fmt.Sprintf("limit=%d", limit), err) }()
	binding, ctx, release, err := c.acquire(ctx)
	if err != nil {
		return "", err
	}
	defer release()
	provider, ok := binding.provider.(brainpkg.ContextProvider)
	if !ok || !binding.provider.Capabilities(binding.access).Read {
		return "", brainpkg.ErrUnsupported
	}
	digest, err = provider.Context(ctx, binding.access, limit)
	if err != nil {
		return "", binding.safeError(err, false)
	}
	return c.redact(digest), nil
}
