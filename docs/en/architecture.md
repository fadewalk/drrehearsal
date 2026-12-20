# Architecture

![drrehearsal architecture: drill layer, engine layer, transport layer, target systems](/architecture-en-light.svg){.dr-light-only .dr-wide}
![drrehearsal architecture: drill layer, engine layer, transport layer, target systems](/architecture-en-dark.svg){.dr-dark-only .dr-wide}

Three layers, one direction. The document is the contract, the engine is generic, the transports are dumb.

Both diagrams on this page are built from the repository by `docs/diagrams/build_diagrams.py` with Graphviz, in light and dark variants. Editing a label means editing the script, not an online diagramming tool.

## Why three layers

| Layer | Owns | Does not own |
|---|---|---|
| Drill document | what this exercise does, to which endpoints, what counts as success | how to connect |
| Engine | ordering, timeouts, approvals, rollback, timing, persistence | what product sits at the other end |
| Transports | delivering one command and returning its output | what the command means |

The split means adding a new class of system usually requires no code change: if it can be reached by SSH, HTTP, SQL, a local command or a human, it can be written into a drill.

It also blocks the instinct to add a connector per product, which is how these projects turn into unmaintainable monsters.

## Execution model

![Lifecycle of one run: preflight gate, switch, verify, rollback](/lifecycle-en-light.svg){.dr-light-only .dr-wide}
![Lifecycle of one run: preflight gate, switch, verify, rollback](/lifecycle-en-dark.svg){.dr-dark-only .dr-wide}

A `run` goes through:

1. **Load and validate**: strict YAML parsing, `${VAR}` expansion, target references, phase legality, rollback strategy.
2. **Create the run directory**: `<evidence-dir>/<run-id>/`, open the SQLite index.
3. **preflight**: executed in order. Any failure aborts immediately with status `ABORTED` and no rollback, because nothing changed.
4. **switch / verify**: executed in document order. Each step checks `approval`: with `--approval`, tickets are the only source: each is verified against the drill's SHA-256 and the trust list, and a missing one fails the run before any step starts rather than falling back to the terminal. Then the step runs under `timeout`, evaluates assertions, and appends a JSON record.
5. **Failure handling**: on error or `SIGINT`, unwind — reverse order, only steps actually attempted, no approval prompts, on a fresh context.
6. **Wrap up**: compute RTO, extract RPO, write the index, deliver notifications, print the summary, return the exit code.
7. **Afterwards**: `sign` stamps the chain head, `export` packs the report, records, public key and verify script into one file. Both work on the evidence directory and never touch a target.

Details that are easy to get wrong:

- **RTO starts at the first switch**, not at process start, and ends at the first passing verify. Approval waits and human actions are included.
- **Rollback only touches attempted steps.** The engine tracks `lastAttempted`, so an interrupt before step 4 does not unwind steps 5 and 6.
- **Rollback runs on `context.Background()`.** Ctrl-C cancels the main context; reusing it would make a cancelled drill unable to recover.
- **Rollback ignores approvals.** Restoring the previous state must never wait for a prompt.

## Code layout

```text
cmd/drrehearsal          main: calls cli and nothing else
internal/spec            document model, strict parsing, variable expansion, validation
internal/engine          ordering, phase semantics, approvals, timeouts, rollback, RTO clock
internal/executor        ssh / http / sql / local / manual plus a static registry
internal/assert          assertion evaluation: equals / contains / regex / jsonPath / status
internal/evidence        record writer, hash-chain verification, chain head summary
internal/signature       detached Ed25519 signing and verification
internal/approval        out-of-band approvals: tickets, approver signatures, trust list, one-time take
internal/bundle          compliance zip: manifest + SHA256SUMS + verify.sh
internal/store           SQLite / PostgreSQL index
internal/prom            Prometheus querying: one sample, not a PromQL engine
internal/diff            two runs compared by step id
internal/web             read-only console (html/template, no frontend build; viewer/auditor + audit log)
internal/report          terminal summary and single-file HTML
internal/text            display-width padding so CJK tables line up
internal/cli             cobra commands: validate / plan / run / list / report / verify /
                         diff / keygen / sign / approve / export / serve / executors / version
```

Dependencies point one way: `cli → engine → executor/assert/evidence/store`, with `report` depending only on `text`. `executor` does not know `engine` exists.

Executors register themselves in `init()` against a static table; `drrehearsal executors` prints that table. A new primitive touches `internal/executor` and nothing else.

## State and storage

```text
~/.drrehearsal/
├── drrehearsal.db            # SQLite: runs / steps, index only
└── evidence/
    └── 20261213-214012-9f3c/
        ├── 000-preflight.json   # one record per step, numbered by execution order
        ├── 001-switch.json
        ├── signature.sig          # appears after signing; .manifest/.bin/.pub allow outside checks
        ├── 002-switch.json
        └── 003-verify.json
```

**Evidence is the source of truth; the database is an index.** Deleting the `.db` does not weaken any run: `report` and `verify` work from the evidence directory alone. The first record carries `previousHash: ""`; every later record points at the one before it.

SQLite uses `modernc.org/sqlite`, a pure Go implementation, so `CGO_ENABLED=0` yields single-file binaries for six platforms. The first-run experience decides whether a project lives; `go install` should not require provisioning a database.

Two tables:

```sql
runs(id, drill_name, drill_title, status, started_at, finished_at,
     rto_ms, rpo_ms, total, passed, failed, evidence_dir)
steps(run_id, step_id, phase, target, status, duration_ms, exit_code, error, evidence)
```

`rpo_ms` stores `-1` for "not measured", which keeps it distinct from `0` (zero data loss).

## Reporting

Two outputs from one dataset:

- **Terminal summary**: for the person running the drill. Alignment is handled by `internal/text`, which counts CJK characters as two columns and never truncates in the middle of a UTF-8 sequence.
- **HTML report**: for everyone who was not there. Single file, inline CSS, zero JavaScript, zero external assets. Email it, attach it to a ticket, archive it for seven years.

![HTML report: PASSED badge, RTO / RPO metric cards, step table, evidence path](/screenshots/report.png)

The report never replaces the evidence; it summarises and points at it. The proof lives in the JSON records.

## Decisions at a glance

Full reasoning lives in [Design notes](/en/design).

| Decision | Why |
|---|---|
| No native Kubernetes executor | `local` + `kubectl` is enough; another executor means another RBAC surface and version matrix |
| No connector ecosystem | connector count always grows faster than maintenance capacity; six primitives plus an escape hatch cover reality |
| Read-only web UI, never a write UI | the console is for people who did not run the drill; anything that changes state belongs in the terminal, where evidence is written |
| YAML, not a UI-owned definition | drills must be reviewed next to runbooks and Terraform; UI ownership breaks that workflow |
| Hash chain plus optional signature | the chain catches edits, the signature catches truncation and says who. Signing stays opt-in because key management is a decision, not a default |
| Tickets, not a built-in approval service | a ticket plus a trust list gives real separation of duties on an air-gapped network, with no identity provider. OIDC/OTP becomes an optional backend in v0.8, never a default dependency |
| The trust list is a file, not a database | who may approve is a change-management fact that belongs to the organisation's existing system; the tool verifies signatures, it does not issue identities. The file has to live where the operator cannot edit it, and the docs say so |
| No branching or loops | sequence plus gates already expresses a real switchover; DAGs are a different product |
