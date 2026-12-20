# Roadmap and comparison

## Who it is for

- Teams with a **real active-active, primary/standby or multi-site architecture** that must prove "we can switch" every year
- SREs, DBAs and operations leads who have been asked "where are the drill records"
- Teams that want the switchover runbook in Git without buying a commercial DR platform
- Organisations already managing infrastructure with Terraform / Ansible, where changes go through pull requests

## Who it is not for

- Single-datacenter systems with no DR objective (solve high availability first)
- Buyers looking for a "one-click automated DR failover" product; this is a drill tool, the switch is still defined and approved by you
- Organisations that require a vendor 7×24 support contract before procurement
- Teams that want the tool to decide when to switch; that judgement belongs to a human

## Comparison

| | drrehearsal | Chaos Mesh / ChaosBlade / LitmusChaos | Commercial DR (DRCC / IStorM DR / Dell DRA) |
|---|---|---|---|
| Primary question | can we switch, and can we prove it | what breaks when X fails | can we switch, with vendor support |
| Core action | a real failover change | fault injection | replication + switchover |
| Environments | VMs, databases, storage, network, K8s, humans | mostly Kubernetes | the vendor's replication stack |
| Evidence | hash-chained, self-contained, offline-verifiable | experiment results | audit reports, vendor-defined format |
| Integration | six primitives plus an escape hatch | CRDs and probes | vendor connectors |
| Deployment | one binary | operator plus CRDs | a platform |
| Cost | free | free | six figures |
| Lock-in | none | medium (K8s ecosystem) | high |

The three compose rather than compete:

- use a chaos tool to find the weakness;
- use drrehearsal to practise the recovery, measure RTO/RPO and file the evidence;
- if a commercial replication stack is already running, drrehearsal can still drive its switchover API over `ssh` / `winrm` / `http`.

## Roadmap

Versions follow [GitHub Releases](https://github.com/fadewalk/drrehearsal/releases).

### v0.1 — usable

- `drrehearsal.dev/v1alpha1` document model with strict parsing and variable expansion
- Four phases: preflight / switch / verify / rollback
- Six transports: ssh / winrm / http / sql / local / manual
- Ordered execution, per-step timeouts, approval gates, reverse rollback, Ctrl-C recovery
- Retries and parallelism, both bounded by what is safe: only idempotent steps retry, only assertions run in parallel
- Measured RTO, RPO extracted from replication state
- Hash-chained evidence with `verify`
- Terminal summary plus single-file HTML report
- SQLite index, pure Go, no cgo
- Six platform binaries: Linux / macOS / Windows × amd64 / arm64

### v0.2 — close the access gaps (done)

- `known_hosts` verification: unknown hosts are refused, fingerprints can be pinned, opt-outs are recorded
- `winrm` transport for Windows hosts, with PowerShell scripts passed through `-EncodedCommand`
- Per-step retry, restricted to `idempotent: true` steps, each attempt with its own timeout
- Parallel verify: adjacent `parallel: true` assertions run together, `--max-parallel` caps the width
- `plan --format json` for pipeline policy checks, with every credential redacted

### v0.3 — team workflows (done)

- PostgreSQL index backend: `--store` / `DRREHEARSAL_STORE`, sharing one set of statements with SQLite
- `drrehearsal diff <run-a> <run-b>`: pairs steps by id, marks slower steps, status flips and new steps; `--fail-on-regression` turns it into a gate
- Prometheus assertions: `expect.prometheus`, evaluated by Prometheus, compared by the tool
- Notification webhooks: `spec.notify`, filtered by terminal status, delivery recorded in the evidence chain, and a failed webhook never rewrites the verdict

### v0.4 — trust and visibility (done)

- Signing: `drrehearsal sign`, a detached Ed25519 signature over "record count + chain head", closing the gap a hash chain cannot see (truncation). `verify --pub` checks it against a key you trust, and `openssl` checks it without this tool
- Multi-party approval: `requiredApprovals: N` needs N distinct names before the step runs; names and times land in the evidence `meta`
- Read-only web console: `serve`, for history, reports, live chain checks and run comparison
- Compliance bundle: `export`, one zip with the report, the original records, `manifest.json`, `SHA256SUMS` and `verify.sh`

### v0.5 — organisation scale (current release)

- Out-of-band signed approvals: `approve request` writes a ticket, each approver runs `approve sign` **on their own machine**, and the ticket is bound to the drill file's SHA-256. `run --approval … --trust` accepts only a name + fingerprint the change board registered. Works air-gapped; tickets and signatures are plain JSON
- A console permission model: `--tokens-file` (one role and token per line, recommended) or temporary `--token viewer:… --token auditor:…`. A viewer reads runs, reports and diffs; an auditor also reads chain checks and raw evidence. Without tokens only loopback is accepted, and every request writes a JSONL audit line
- Approvers, key fingerprints and how the sign-off arrived (`ticket` / `terminal`) are read from the evidence `meta` and shown in the console's step table

This release deliberately does **not** add an OIDC/OTP approval service or keyless signing. The reason is in the next section, and it is not laziness: a ticket already gives real separation of duties on an air-gapped network, while OIDC needs an identity provider, callback URLs and key custody. Half of that is worse than none.

### v0.5.1 — waiting for convergence (done)

- `waitFor` on preflight / verify steps: when the assertion does not hold yet, poll every `retryDelay` (default 5s) until it passes or the window runs out. It is mutually exclusive with `retries` — one is a time window, the other an attempt budget — and the poll count lands in evidence `meta.attempts`
- Examples 08 / 09 use `waitFor` for convergence checks (rollout readiness, PDB, GSLB probe, OPEN state, MRP process) instead of guessing with `sleep`

### v0.6 — guardrails, attestations and cadence (done)

Absorbs the 2025–2026 resilience-engineering vocabulary: put safety rules in
the executor (AWS ARC safety rules), make evidence a verifiable attestation
(in-toto / SLSA), measure RTO in segments, and treat "when was this last
verified" as a first-class fact (runbook drift).

- `spec.guards`: read-only invariant probes checked before every switch step;
  a failure refuses the change and rolls back. `--override-guard <id>` records
  an explicit override in evidence `meta`
- `export --format in-toto` and `verify-attestation`: an in-toto Statement v1
  (subject is the evidence chain head); with `--key` a DSSE-signed envelope
  that any tool reading in-toto / DSSE can consume
- RTO segments: `prepare / authorize / switch / verify` add up to RTO, and
  `objectives.rtoSegments` sets optional limits per segment; shown in both the
  text and HTML report. RTO now uses wall-clock finish times, so `waitFor`
  polling counts
- `metadata.assumptions` and `metadata.confidence`: assumptions and a
  confidence rating land in the run record, report, bundle and attestation
- `status <drill|dir>`: lists overdue / never-passed drills by owner and last
  passing run (`--max-age`, `--fail-on-stale`, `--format json`); `plan --live`
  runs only the read-only preflight steps to check for drift
- `report <run-id> --framework dora|fca|nist-csf`: maps one run onto DORA,
  FCA PS21/3 and NIST CSF 2.0 Recover requirement-by-requirement. It is an
  indicator mapping, not legal advice

### v0.7 — gates, maturity levels and observability (done)

Moves the tool from "a drill can run" to "a drill can gate a release", and lands the other three threads from the 2026 survey in the CLI:

- `drrehearsal policy <drill> [--policy file]`: grades recent drill history — a passing run inside the window (`window` / `minPassed`), the latest run clean (`latestMustPass`), measured RTO inside the drill objective (`mustMeetObjective`) or an absolute cap (`maxRTO`), a passing verify step (`requireVerify`), signed and self-consistent evidence (`requireSigned`), declared guards (`requireGuards`). Each rule prints `ok`/`FAIL` with the number behind it; `--format json` is for pipelines and any failed rule exits non-zero. Example: `examples/policies/production-gate.yaml`
- `metadata.drillLevel: L1–L4`: the maturity ladder (L1 tabletop, L2 announced failover, L3 unannounced failover, L4 game day with injected faults), surfaced by `plan` text and JSON
- `drrehearsal brief <drill> [--window …]`: a shareable announcement for an L3 surprise drill — owner, level, window, targets, step and approval counts, no commands, paths or URLs, and no credentials needed
- Guards accept a pure `expect.prometheus` observability gate: no probe command, the switch is allowed or refused by a Prometheus error-ratio assertion; a failing gate still blocks the next switch and rolls back, and `--override-guard` still records the override

### v0.8 — external trust and layout

- Optional approval service: OIDC / OTP identities, moving the name-to-fingerprint registry from a file into an authenticated service
- Keyless signing (Sigstore / cosign) with a transparency log, for key distribution and long-term verifiability; needs OIDC identity and a public log
- A fixed-layout PDF bundle: needs an embeddable, redistributable CJK font licence plus deterministic pagination and subsetting. Today's HTML report prints to PDF honestly; there is no fake PDF
- Optional global single-use registry for tickets, so one approval cannot authorize several runs within its TTL

### v1.0 — stable

- Frozen document API with a backwards-compatibility promise
- Plugin SDK for out-of-tree transports
- Migration tooling (v1alpha1 → v1)

## Versioning policy

- During `v0.x`, the `drrehearsal.dev/v1alpha1` format stays backwards compatible within the alpha line.
- CLI flags may be added; existing flags do not change meaning.
- Breaking changes appear under **Breaking** in the release notes with migration steps.
- Schema changes migrate automatically at startup; old databases open directly.

## Contributing

- Have a real scenario? Open a [Discussion](https://github.com/fadewalk/drrehearsal/discussions) describing the system and the switchover flow.
- Found a bug? Open an issue with `drrehearsal version`, a redacted drill excerpt and the evidence record.
- Want to send code? Read [Design notes](/en/design) first and check the change fits the "small core, wide escape hatch" direction.
