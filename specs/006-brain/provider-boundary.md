# Brain provider boundary

Native Brain remains the default. The external contract-v1 adapter and acceptance
are covered by the [cutover runbook](../../docs/runbooks/external-brain-cutover.md).
Availability of the adapter does not establish data migration or production activation.

## Native dependencies

| Surface | Native dependency |
| --- | --- |
| Startup and shutdown | `internal/app/{serve_config,runtime}.go` validates the dedicated `MCP_DEVBOX_BRAIN_ROOT` outside repository roots, opens the private store, initializes Git and the console key, opens SQLite, reindexes, and closes the provider with the runtime. A configured broken store stops startup. |
| Truth, history, and writes | `internal/brain/{model,store,git,write}.go` validates Markdown/YAML, resolves curated/working slugs, and writes one working note. Author, curated collision, timestamps, review dates, secret screening, Git identity, transactions, and rollback remain native store rules. |
| Retrieval and index | `internal/brain/{index,context}.go` owns `.cache/brain.db`, FTS5, backlinks, graph metadata, incremental upserts, full reindex and digest. Native read combines a source note with bounded backlinks. Index status describes derived state. |
| Tools and authorization | `internal/mcpserver/catalog/brain.go` registers the same five tools regardless of availability. HTTP uses existing bearer/OAuth and session admission; stdio trusts the operator's process boundary. The native Brain is instance-scoped. Repository roots and `--mode` do not create Brain ACLs. Note `author` is declared provenance, not authenticated identity. |
| Agent context | `brain_context` returns a bounded, curated-first index projection, omitting bodies. `workspace_checkpoint` points to Brain tools; it does not fetch notes. Brain is not injected automatically. Repository `memory_*` and `notes_*` remain separate. |
| Console | `internal/brain/{console,console_identity}.go`, `internal/mcpserver/console_data.go`, and `web/console/src/{dataTypes.ts,GraphView.tsx}` depend on the native aggregate and graph. `/state/brain/console-node.key` keys opaque node IDs; the console returns only designated display metadata and bounded statistics. |
| Deployment and verification | `Dockerfile`, `config/mcp-devbox.env.sample` and `docs/deploy-coolify.md` assume private `/brain` and `/state` volumes. `internal/tools/coolify{,_p9_closure}.go` enforces the fixed native volume workflow. `cmd/brain-smoke` checks the native index schema and bounded context; the future adapter needs its own acceptance proof. |
| Operational state | Back up Markdown and local Git. SQLite is disposable; the console node key is private and separate from truth. Brain replies are not saved to the generic result archive. Historical results and volumes are unchanged. |

Use the [native runbook](../../docs/runbooks/brain-operations.md) for procedures and
the [configuration reference](../../docs/configuration.md) for settings.

## Provider contract

- Bind one provider to a server-assigned scope and service principal at startup.
  An MCP argument cannot replace either value. A change requires a new runtime.
  There is no router cache, mirrored write, retry, or fallback to the native store.
- Search, read, write and status require their corresponding capability. Context
  digest, reindex and console graph are optional. Unsupported operations fail
  explicitly; they cannot read from the backup or return an empty success.
- Require a confirmed save before returning the saved note. `Indexed` separately
  records confirmed search visibility for that write. The public result retains
  the existing note format and does not claim indexing. Reject partial or invalid
  receipts. After an ambiguous write timeout or transport loss, reconcile before
  retrying. Native critical commit/rollback behavior is unchanged.
- External adapters must enforce the authorized binding, deadline and limits,
  normalize remote errors, and validate/bound note, link and status fields. Keep
  credentials, endpoint, private scope/identity, note/query content, and raw remote
  replies out of logs and errors. If an adapter adds a cache, partition by provider
  endpoint, scope, principal and credential binding; discard it on configuration
  changes. A shared result archive is not a Brain cache.

## Required from the external server

1. Verified private transport, exact endpoint and version negotiation, TLS/trust
   and redirect rules, credential source/rotation, and authenticated mapping to
   one allowed scope and principal. No API credential in a URL or MCP arguments.
2. Exact operations and success/error schemas for capabilities, search, read,
   write, status and any optional digest, graph or maintenance. Include filtering,
   pagination, field limits, provenance, backlinks, curated content, permissions,
   missing/deleted notes and conflicts.
3. Write acknowledgement, version/preconditions and idempotency keys; timeout
   and ambiguous-outcome reconciliation; how to confirm a saved note is indexed.
4. Request/response limits, deadlines, retry guidance and integration fixtures.
   The remote service owns persistence, versions and idempotency. Aeontra must
   verify that the adapter transmits and respects that contract.

Before cutover, test both systems together, prove private transport and scope
enforcement, and verify rollback with the native volume intact. Review retained
private state (including historical result records) before enabling a new binding.
No migration, automatic failback, or production cutover is implied by this spec.
