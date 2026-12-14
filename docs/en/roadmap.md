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

### v0.4 — trust and visibility (current)

- Signing: `drrehearsal sign`, a detached Ed25519 signature over "record count + chain head", closing the gap a hash chain cannot see (truncation). `verify --pub` checks it against a key you trust, and `openssl` checks it without this tool
- Multi-party approval: `requiredApprovals: N` needs N distinct names before the step runs; names and times land in the evidence `meta`
- Read-only web console: `serve`, for history, reports, live chain checks and run comparison
- Compliance bundle: `export`, one zip with the report, the original records, `manifest.json`, `SHA256SUMS` and `verify.sh`

### v0.5 — organisation scale

- An approval service with out-of-band identity (OIDC, OTP) for real separation of duties, instead of two names typed on one terminal
- Keyless signing (Sigstore / cosign) and a transparency log, solving public key distribution
- A permission model for the console beyond read-only (RBAC, access audit)
- A fixed-layout PDF bundle (today the report is HTML; printing gives PDF)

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
