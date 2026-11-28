# Runtime security rollout — 2026-11-28 UTC

The source refresh in [PR #358](https://github.com/charle-z/aeontra/pull/358)
passed all 18 exact-head checks and merged as
`99cecb59a2244dc27ae1680131b01c6ab3c91afd`. It replaces temporary libc/zlib
qualifications with corrected vendor packages, updates the runtime/toolchain
dependencies and scanner, and removes the expired policy from active image gates.
Historical policies, proofs and VEX remain in Git; none qualifies the new images.

The protected [sandbox image publication](https://github.com/charle-z/aeontra/actions/runs/46159434788)
scanned and smoke-tested the immutable manifests before promoting the same indexes.
The active private L3 workcell was independently verified on the VPS:

| Identity | Verified value |
| --- | --- |
| Index | `sha256:f14b9b806d696fee88dd673cdcdc0a376fa53490370950872ce4f5a1d4963350` |
| Linux/amd64 manifest | `sha256:23681091bb7d3ab01151154e417f80d063b1a7bf956db97ac8f2cb410f301a50` |
| OCI configuration / Podman image ID | `sha256:6f8e262cde17602b80a7258c9d59ccce30a023ecbcb1b86e927a5181596acebe` |
| Source Dockerfile SHA-256 | `89fab79acc760600fe363909a500ffede11811cf7b29f255b34630f1b94b5cbc` |

The rootless policy retains its default rejection and all previous rules. Only the
new workcell index and amd64 manifest scopes were added. Repository/state volumes,
the dedicated rootless socket and rollback images were retained.

## Deployment and connectivity

Coolify 4.7.9 rejected the previous JSON coordinator descriptions. The bounded
delimiter encoding in [PR #360](https://github.com/charle-z/aeontra/pull/360)
passed all 18 exact-head checks, retained legacy readers and merged as
`e044e6c684a2c7eed3fa97d0ac51a4329823446a`. The exact merge passed its applicable
checks; dependency review was not applicable to the push event.

The original queued request was preserved in full. After updating the coordinator,
it deployed backend `99cecb59…` and reached `succeeded/complete`. A second closed
request installed backend `e044e6c6…`, including the compatible status reader.
Its durable journal reached revision 736, `succeeded/complete`, at
2026-11-28 16:52:45 UTC. No direct or force backend deployment was used.

The resulting source identities were verified separately:

| Component | Running source revision |
| --- | --- |
| Backend and private coordinator | `e044e6c684a2c7eed3fa97d0ac51a4329823446a` |
| Public site and validation runner | `99cecb59a2244dc27ae1680131b01c6ab3c91afd` |
| Stable Front Door | `7b0bc4252b6412cb1e833c2928762a07f2ea6557` |
| Protected sandbox runner and workcell | `99cecb59a2244dc27ae1680131b01c6ab3c91afd` |

The real MCP returned backend `e044e6c6…`, protocol `2024-11-05`, 198 tools and
catalog `sha256:3959ea434bfb4f7e09ad054004169ee46abd5f1f0352757f0f17d8ab2910da2c`.
The Front Door reported `backend_ready=true`; public HTTPS health and OAuth discovery
responded successfully. The coordinator independently verified authenticated MCP
initialize, session continuity and `system_runtime_info` before accepting each rollout.

Real selected-workspace `sandbox_exec` calls passed with `/workspace`, UID 10001,
Node 24.22.3 / builtin Undici 7.30.2, Python 3.14.10 and Expat 2.11.0. They verified
Git access, read-only rootfs, absent host-home/engine sockets and denied external
egress. The private runner remained read-only, dropped all capabilities, had no-new-
privileges enabled and exposed no public ports. No workcell received credentials.

## Image security evidence and limitations

Ordinary High/Critical gates passed for all seven actual runtime components, using
Grype 0.122.1 and the current database. Coolify images were scanned from the deployed
image identities, not substituted with same-source CI builds. Registry and rootless
identity checks bound the protected workcell to the deployed configuration digest.
Raw reports, database provenance and Docker identity evidence remain private.
Passing these gates does not assert zero vulnerabilities or future database findings.

The daily inventory now references this observed workcell without an expired runtime
proof. A successful manual run on that committed inventory is separate acceptance;
the monitor does not discover production deployments.

Coolify's non-sensitive application API omits the coordinator's Docker options. Its
public contract diagnostic therefore remains `invalid` although the fixed options
were verified operationally and both durable rollouts completed. That diagnostic is
not used as proof of a valid contract, and its guard was not weakened. The operator
path preserved the fixed coordinator state machine without adding `read:sensitive`
or exposing credential values. A future automatic rollout still needs its normal
preflight or an explicit, bounded operational check.

The previous [2026-11-07 baseline](2026-11-07-workcell-rollout.md) remains historical.
No installed Windows, WSL or Flügel Edge was updated, restarted or reconfigured.
