# External Brain cutover and recovery

The external provider implements `brain-latency` contract v1 at
`5d4556f14254036997cb07048c6beef284e8a056`. The snapshot reader on `38181`
and its desktop tunnel on `18581` are independent. Do not reroute them.

## Candidate

1. Verify the release, lockfile, pinned Node runtime and checks. Provision a new
   service account, private release/home, and owner-only credentials. The synthetic
   candidate uses a distinct loopback port and an empty `aeontra-smoke` scope.
2. Run `TestExternalBrainCandidate` with the private candidate configuration,
   first with `AEONTRA_BRAIN_ACCEPT_PHASE=seed` and again with `restart` after
   restarting the service. This checks revisions, links, backlinks, search, scope,
   write permissions and durable replay. No synthetic fixture belongs in the
   production ledger.
3. Verify the actual private route from the backend UID before cutover. For same
   VPS deployment, a protected Unix socket in private state can forward to host
   loopback via `systemd-socket-proxyd`. Container loopback is not host loopback.
   Never publish the service or relay or use an operator SSH key as a service token.

## Client semantics

Set one expected Brain UUID, one scope and one server-assigned service principal.
Use a separate token scoped to that ledger/project. Startup checks the contract,
ledger and capabilities. Missing external operations do not read the archive.

Aeontra reads the current revision before writing complete editable fields. It
retries a transport/response failure at most once with the same UUID and payload.
A conflict requires reconciliation; there is no automatic retry against a new
revision. If the outcome is uncertain, check the current source before issuing
another logical change. The returned external revision is saved; lexical and
vector positions separately describe indexing. Lexical search capped at ten
matches rejects incomplete freshness. `brain_index status` reports pending counts.
External reindex, automatic digest and native graph projection are unsupported.

## Transfer

1. Encrypt the complete private native volume excluding only `.cache`. Preserve
   local Git and the console key. Retain an independent encrypted copy and validate
   a restore against the upstream inventory and `git fsck`.
2. Compare the previous capture to current sources by trust path and byte hash.
   Account for additions, changes and removals. Seed an empty production home from
   the full reconciled snapshot. Verify original bytes, metadata, counts and links.
3. Quiesce native writes before the final inventory comparison. If anything changed
   since pre-import, seed another empty home from the final capture. Abort on drift,
   unresolved writes, or incomplete lexical indexing. Keep the rollback ready.
4. Activate reading and writing through the same private external provider, retire
   any remaining native writer, and retain the original volume read-only/offline.
   Verify live identity, scope, reads and lexical freshness. Do not use the previous
   reader as fallback or delete any notes, backups, history, volumes or keys.

## Rollback without losing writes

Before the new writer has been enabled, restore native routing to the untouched
archive if acceptance fails. Once external writes may have committed, fence both
writers and make a fresh encrypted backup of the complete external home (including
SQLite, revisions, receipts and any WAL). The original native archive is stale.

Compare the preserved ledger with the cutover inventory. Read `project`, `id`,
`revision`, `hash`, `record` and `original` from the sealed copy's `revisions`
table. Exclude the initial imported revisions by the cutover inventory, not by
revision number: a note created after cutover starts at revision 1. Verify every
`original` against `record.sourceSha256` and retain the exact export.

Imported originals are Markdown; newly written originals are JSON with
`metadata` and `body`. For native replay, render the latter as strict YAML
frontmatter plus Markdown body. Map fields to the native schema, normalize UTC
timestamps to canonical RFC3339Nano, and validate the slug, trust, review date,
body and links before committing. Do not treat a JSON original as Markdown.
Replay in commit order, preserving per-note revision order and committing each
version to a **new private copy** of the native archive. Retain independent copies
of the exact export and external ledger, including all retry receipts.
Check each source and its history, run `git fsck`, rebuild the index, and verify
counts, links and search before enabling writes. Fence the external writer before
resuming the validated native copy. If reverse replay cannot be independently
verified, recover the external writer from its complete sealed ledger instead of
restoring a stale native writer.
