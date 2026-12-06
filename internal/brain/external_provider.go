package brain

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var externalID = regexp.MustCompile(`^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var externalHash = regexp.MustCompile(`^[a-f0-9]{64}$`)

type ExternalProvider struct {
	client  *externalTransport
	access  Access
	brainID string
	timeout time.Duration
	allowed Capabilities
}

type externalStatusReply struct {
	BrainID         string
	ContractVersion int
	Projects        []string
	Documents       int
	LexicalPending  int
	VectorPending   int
	Capabilities    struct {
		Read, Write, Search bool
		SearchModes         []string
	}
}

func OpenExternalProvider(ctx context.Context, opts ExternalOptions) (*ExternalProvider, error) {
	if !externalID.MatchString(opts.BrainID) || ValidateSlug(opts.Access.Scope) != nil || ValidateSlug(opts.Access.Principal) != nil ||
		opts.Timeout <= 0 || opts.Timeout > 30*time.Second || !opts.AllowRead {
		return nil, errors.New("brain: external authority or capabilities are invalid")
	}
	client, err := openExternalTransport(opts)
	if err != nil {
		return nil, err
	}
	p := &ExternalProvider{client: client, access: opts.Access, brainID: opts.BrainID, timeout: opts.Timeout}
	status, err := p.remoteStatus(ctx)
	if err != nil || !status.Capabilities.Read || !status.Capabilities.Search || (opts.AllowWrite && !status.Capabilities.Write) ||
		!slices.Contains(status.Capabilities.SearchModes, "lexical") {
		_ = p.Close()
		return nil, errors.New("brain: external authority or contract could not be verified")
	}
	p.allowed = Capabilities{Read: true, Search: true, Status: true, Write: opts.AllowWrite}
	return p, nil
}

func (p *ExternalProvider) Capabilities(access Access) Capabilities {
	if access != p.access {
		return Capabilities{}
	}
	return p.allowed
}

func (p *ExternalProvider) Close() error {
	p.client.client.CloseIdleConnections()
	return nil
}

func (p *ExternalProvider) remoteStatus(ctx context.Context) (externalStatusReply, error) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	var status externalStatusReply
	if err := p.client.call(ctx, "brain_status", struct{}{}, &status); err != nil {
		return externalStatusReply{}, err
	}
	if status.BrainID != p.brainID || status.ContractVersion != 1 || !slices.Equal(status.Projects, []string{p.access.Scope}) ||
		status.Documents < 0 || status.Documents > MaxIndexedNotes || status.LexicalPending < 0 || status.LexicalPending > status.Documents ||
		status.VectorPending < 0 || status.VectorPending > status.Documents {
		return externalStatusReply{}, errExternalResponse
	}
	return status, nil
}

func (p *ExternalProvider) Status(ctx context.Context, access Access) (IndexStatus, error) {
	if !p.Capabilities(access).Status {
		return IndexStatus{}, ErrUnsupported
	}
	status, err := p.remoteStatus(ctx)
	if err != nil {
		return IndexStatus{}, err
	}
	return IndexStatus{Ready: status.LexicalPending == 0, SchemaVersion: 1, NoteCount: status.Documents,
		Pending: &ExternalIndexPending{Lexical: status.LexicalPending, Vector: status.VectorPending}}, nil
}

type externalNote struct {
	Project, ID, Hash string
	Revision          int64
	Title, Body       string
	Type              NoteType
	Provenance        string
	ReviewBy, Author  string
	Trust             TrustLevel
	CreatedAt         string
	UpdatedAt         string
	Links             []string
}

type externalIndexState struct{ LexicalRevision, VectorRevision int64 }

const maxSafeRevision = 1<<53 - 1

func (state externalIndexState) valid(revision int64) bool {
	return state.LexicalRevision >= 0 && state.VectorRevision >= 0 && state.LexicalRevision <= revision && state.VectorRevision <= revision
}

func (n externalNote) note(scope, id string, expired bool) (Note, error) {
	if n.Project != scope || n.ID != id || ValidateSlug(id) != nil || !externalHash.MatchString(n.Hash) ||
		n.Revision < 1 || n.Revision > maxSafeRevision || !typeSet[n.Type] || !trustSet[n.Trust] ||
		validateAuthor(n.Author, n.Trust) != nil || len(n.Title) > MaxTitleBytes || len(n.Provenance) > MaxProvenanceBytes || len(n.Body) > MaxBodyBytes {
		return Note{}, errExternalResponse
	}
	for _, value := range []string{n.CreatedAt, n.UpdatedAt} {
		if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
			return Note{}, errExternalResponse
		}
	}
	if n.ReviewBy != "" {
		if _, err := parseReviewDate(n.ReviewBy); err != nil {
			return Note{}, errExternalResponse
		}
	}
	if !externalLinksValid(n.Links, MaxBodyBytes) {
		return Note{}, errExternalResponse
	}
	return Note{Metadata: Metadata{Slug: n.ID, Title: n.Title, Type: n.Type, Author: n.Author, Created: n.CreatedAt,
		Updated: n.UpdatedAt, Provenance: n.Provenance, ReviewBy: n.ReviewBy}, Body: n.Body, Trust: n.Trust, Links: n.Links,
		Expired: expired, Version: &ExternalVersion{Revision: n.Revision, Hash: n.Hash}}, nil
}

func externalLinksValid(links []string, limit int) bool {
	if len(links) > limit {
		return false
	}
	for _, link := range links {
		if ValidateSlug(link) != nil {
			return false
		}
	}
	return true
}

func (p *ExternalProvider) Read(ctx context.Context, access Access, slug string) (ReadResult, error) {
	if !p.Capabilities(access).Read {
		return ReadResult{}, ErrUnsupported
	}
	if ValidateSlug(slug) != nil {
		return ReadResult{}, ErrRejected
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	var reply struct {
		Note          externalNote
		Indexing      externalIndexState
		ReviewExpired bool
		Relations     struct {
			Revision                        int64
			Links, Backlinks, BrokenLinks   []string
			BacklinksTotal, BacklinksOffset int
			BacklinksMore                   bool
		}
	}
	if err := p.client.call(ctx, "brain_read", map[string]string{"project": access.Scope, "id": slug}, &reply); err != nil {
		return ReadResult{}, err
	}
	note, err := reply.Note.note(access.Scope, slug, reply.ReviewExpired)
	r := reply.Relations
	if err != nil || r.Revision != reply.Note.Revision || !reply.Indexing.valid(reply.Note.Revision) ||
		!externalLinksValid(r.Backlinks, 100) || !externalLinksValid(r.BrokenLinks, MaxBodyBytes) ||
		r.BacklinksOffset != 0 || r.BacklinksTotal < len(r.Backlinks) || r.BacklinksMore != (r.BacklinksTotal > len(r.Backlinks)) {
		return ReadResult{}, errExternalResponse
	}
	note.Version.LexicalRevision, note.Version.VectorRevision = reply.Indexing.LexicalRevision, reply.Indexing.VectorRevision
	return ReadResult{Note: note, Backlinks: r.Backlinks, Relations: &ExternalRelations{
		Revision: r.Revision, BrokenLinks: r.BrokenLinks, BacklinksTotal: r.BacklinksTotal, BacklinksMore: r.BacklinksMore}}, nil
}

func (p *ExternalProvider) Search(ctx context.Context, access Access, query string, topK int) ([]SearchResult, error) {
	if !p.Capabilities(access).Search {
		return nil, ErrUnsupported
	}
	query = strings.TrimSpace(query)
	if query == "" || len(query) > MaxQueryBytes || strings.ContainsAny(query, "\r\n\x00") || !utf8.ValidString(query) || topK < 0 || topK > MaxTopK {
		return nil, ErrRejected
	}
	if topK == 0 {
		topK = DefaultTopK
	}
	limit := min(topK, 10)
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	var reply struct {
		Results []struct {
			Note    externalNote
			Score   float64
			Excerpt string
		}
		Freshness *struct {
			LexicalPending, VectorPending int
			Complete                      bool
		}
	}
	if err := p.client.call(ctx, "brain_search", map[string]any{"project": access.Scope, "text": query, "limit": limit, "mode": "lexical"}, &reply); err != nil {
		return nil, err
	}
	if reply.Freshness == nil || len(reply.Results) > limit || reply.Freshness.LexicalPending < 0 || reply.Freshness.VectorPending < 0 {
		return nil, errExternalResponse
	}
	if !reply.Freshness.Complete || reply.Freshness.LexicalPending != 0 {
		return nil, ErrIndexPending
	}
	results := make([]SearchResult, 0, len(reply.Results))
	seen := make(map[string]bool, len(reply.Results))
	for _, hit := range reply.Results {
		n, err := hit.Note.note(access.Scope, hit.Note.ID, false)
		if err != nil || seen[n.Metadata.Slug] {
			return nil, errExternalResponse
		}
		seen[n.Metadata.Slug] = true
		results = append(results, SearchResult{Slug: n.Metadata.Slug, Trust: n.Trust, Title: n.Metadata.Title, Type: n.Metadata.Type,
			Author: n.Metadata.Author, Updated: n.Metadata.Updated, ReviewBy: n.Metadata.ReviewBy,
			Expired:    n.Metadata.ReviewBy != "" && n.Metadata.ReviewBy < time.Now().UTC().Format("2006-01-02"),
			Provenance: truncateUTF8(n.Metadata.Provenance, MaxSearchProvenanceBytes), Excerpt: truncateUTF8(hit.Excerpt, MaxExcerptBytes), Score: hit.Score})
	}
	return results, nil
}

type externalWriteReply struct {
	Receipt struct {
		Project, ID, Hash, CommittedAt, RequestID string
		Revision                                  int64
		Saved                                     bool
	}
	Indexing *externalIndexState
}

func (p *ExternalProvider) Write(ctx context.Context, access Access, draft AgentDraft) (WriteReceipt, error) {
	if !p.Capabilities(access).Write {
		return WriteReceipt{}, ErrUnsupported
	}
	note, err := BuildAgentNote(draft, nil, time.Now().UTC())
	if err != nil || strings.TrimSpace(note.Body) == "" {
		return WriteReceipt{}, ErrRejected
	}
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	prior, err := p.Read(ctx, access, draft.Slug)
	var expected int64
	switch {
	case err == nil:
		if prior.Note.Trust != TrustWorking || prior.Note.Version.Revision >= maxSafeRevision {
			return WriteReceipt{}, ErrRejected
		}
		expected = prior.Note.Version.Revision
	case errors.Is(err, ErrNotFound):
	default:
		return WriteReceipt{}, ErrRejected // No write has been dispatched.
	}
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return WriteReceipt{}, ErrRejected
	}
	key[6], key[8] = key[6]&0x0f|0x40, key[8]&0x3f|0x80
	requestID := fmt.Sprintf("%x-%x-%x-%x-%x", key[:4], key[4:6], key[6:8], key[8:10], key[10:])
	args := map[string]any{"project": access.Scope, "id": draft.Slug, "requestId": requestID, "expectedRevision": expected,
		"title": draft.Title, "type": draft.Type, "provenance": draft.Provenance, "reviewBy": draft.ReviewBy, "body": strings.TrimSpace(note.Body)}
	deadline, _ := ctx.Deadline()
	if ctx.Err() != nil {
		return WriteReceipt{}, ErrRejected
	}
	first, stopFirst := context.WithTimeout(ctx, time.Until(deadline)/2)
	var reply externalWriteReply
	err = p.client.call(first, "brain_write", args, &reply)
	stopFirst()
	if errors.Is(err, errExternalTransport) || errors.Is(err, errExternalResponse) || errors.Is(err, context.DeadlineExceeded) {
		if ctx.Err() != nil {
			return WriteReceipt{}, ErrOutcomeUnknown
		}
		// Retry only this exact logical write. The server owns the durable receipt.
		reply = externalWriteReply{}
		if err = p.client.call(ctx, "brain_write", args, &reply); err != nil {
			return WriteReceipt{}, ErrOutcomeUnknown
		}
	}
	if err != nil {
		return WriteReceipt{}, err
	}
	r := reply.Receipt
	committed, dateErr := time.Parse(time.RFC3339Nano, r.CommittedAt)
	if !r.Saved || r.Project != access.Scope || r.ID != draft.Slug || r.RequestID != requestID || r.Revision != expected+1 ||
		!externalHash.MatchString(r.Hash) || dateErr != nil {
		return WriteReceipt{}, ErrOutcomeUnknown
	}
	note.Metadata.Author = "agent:" + access.Principal
	note.Metadata.Created, note.Metadata.Updated = r.CommittedAt, r.CommittedAt
	if expected > 0 {
		note.Metadata.Created = prior.Note.Metadata.Created
	}
	note.Body = strings.TrimSpace(note.Body)
	note.Expired = draft.ReviewBy < committed.UTC().Format("2006-01-02")
	note.Version = &ExternalVersion{Revision: r.Revision, Hash: r.Hash, RequestID: requestID}
	if reply.Indexing != nil && reply.Indexing.valid(maxSafeRevision) {
		note.Version.LexicalRevision, note.Version.VectorRevision = reply.Indexing.LexicalRevision, reply.Indexing.VectorRevision
	}
	return WriteReceipt{Note: note, Saved: true, Indexed: note.Version.LexicalRevision == r.Revision}, nil
}
