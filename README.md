<p align="center">
  <img src="docs/public/logo.svg" width="84" alt="drrehearsal">
</p>

<h1 align="center">drrehearsal</h1>

<p align="center"><b>Disaster recovery drills as code, with evidence you can audit.</b></p>

A drill is a YAML file. Run it from a terminal or a CI job. You get a measured RTO, a measured RPO, a reverse rollback when something fails halfway, and a hash-chained record of every command that actually executed.

[![ci](https://github.com/fadewalk/drrehearsal/actions/workflows/ci.yml/badge.svg)](https://github.com/fadewalk/drrehearsal/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/fadewalk/drrehearsal)](https://github.com/fadewalk/drrehearsal/releases)
[![license](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![go](https://img.shields.io/badge/go-1.26%2B-00ADD8.svg)](go.mod)

[中文说明](README.zh-CN.md) · [Documentation](https://fadewalk.github.io/drrehearsal/) · [Design notes](docs/en/design.md) · [Drill spec](docs/en/drill-spec.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/public/architecture-en-dark.svg">
  <img alt="drrehearsal architecture: drill document, engine, six transports, target systems" src="docs/public/architecture-en-light.svg">
</picture>

```bash
curl -fsSL https://raw.githubusercontent.com/fadewalk/drrehearsal/main/install.sh | sh   # macOS / Linux, checksum verified
drrehearsal run examples/01-hello.yaml
```

Go users: `go install github.com/fadewalk/drrehearsal/cmd/drrehearsal@latest`. Containers: `docker run --rm ghcr.io/fadewalk/drrehearsal version`.

```text
run       20261213-190815-b48d
drill     hello-drill (三分钟跑通第一个演练)
status    PASSED
RTO       1.0s  (target 10.0s)  [met]
steps     3/3 passed
evidence  ~/.drrehearsal/evidence/20261213-190815-b48d
```

## Why this exists

Chaos engineering answers *what breaks when this component fails*. A DR drill answers a different question: *can we move production to the other site, in the promised time, without losing data, and prove it to an auditor?*

The open source ecosystem is excellent at the first question — Chaos Mesh, ChaosBlade and LitmusChaos all do it well. It has almost nothing for the second. That layer lives in commercial DR products, internal platforms that never leave the company that built them, and Word documents titled "切换手册 v3 最终版".

drrehearsal is that missing layer:

- **Drill as code.** A versioned YAML document, reviewed like any other change.
- **Not a fault injector.** Every step is a real change: fence, promote, shift traffic, drain, verify.
- **Six transports, not five hundred connectors.** `ssh`, `winrm`, `http`, `sql`, `local`, `manual` reach essentially everything in a datacenter.
- **Measured, not declared.** RTO is wall clock from the first switch to the first passing verify. RPO comes from the replication system, not from optimism.
- **Bounded, not heroic.** Retries only on steps explicitly marked idempotent, parallelism only on assertions, both capped. The tool refuses the unsafe shortcut instead of trusting the author.
- **Evidence, not logs.** Every step is a JSON record with the exact command, output, exit code and timing, chained with SHA-256. `drrehearsal verify` detects an edited record.
- **Monitoring is an assertion source.** `expect.prometheus` asks Prometheus for a number and grades it, so "three replicas are up" is checkable without a shell one-liner.
- **Runs are comparable.** One SQLite file on a laptop, PostgreSQL for a team. `drrehearsal diff` pairs two runs step by step and names the step that got slower.
- **Signed, not just chained.** A hash chain cannot see its own tail being cut. An Ed25519 signature over the record count and chain head closes that, and `openssl` can check it without installing this tool.
- **Two names when it matters.** `requiredApprovals: 2` refuses to run a high-risk step until two distinct people sign off; the names and times go into the evidence, not the scrollback.
- **Sign-off that leaves the terminal.** A ticket binds one step to the SHA-256 of the drill file. Each approver signs it on their own machine. `run --approval … --trust` refuses any signature whose key the change board has not registered, so separation of duty is a key fact, not two keystrokes by the operator.
- **A console with roles and a bundle.** `serve` is a read-only console; `--tokens-file` (or `--token` for a quick test) splits what a reader may see and appends every request to an audit log. `export` produces one zip with the report, records, manifest, checksums and a `verify.sh`.
- **Guards before every change.** `spec.guards` are read-only invariant probes checked before each `switch` step. If "at least one site still serves" no longer holds, the next switch is refused and completed steps roll back; `--override-guard` lets an operator pass on purpose and writes the override into evidence.
- **Proof other tools can read.** `export --format in-toto` emits an in-toto Statement v1 whose subject is the evidence chain head, optionally wrapped in a DSSE envelope signed with your Ed25519 key; `verify-attestation` checks it without trusting the tool that produced it.
- **A rhythm, not an annual event.** RTO is split into `prepare / authorize / switch / verify` with optional per-segment targets; `metadata.confidence` and `metadata.assumptions` travel with the run; `status` lists drills overdue for a passing run; `plan --live` runs only the read-only preflight steps to catch drift; `report --framework dora|fca|nist-csf` maps a run onto the requirement it evidences.
- **A gate, not a report.** `drrehearsal policy` grades recent history against a policy — passing run in the window, latest run clean, RTO inside the objective, verify present, signed evidence, guards declared — and exits non-zero when a release should not ship.
- **Graded realism.** `metadata.drillLevel` places a drill on the L1–L4 ladder; `drrehearsal brief` prints a shareable announcement for an unannounced (L3) drill with the window and scope but none of the commands; a guard can be a bare Prometheus assertion (`expect.prometheus`) that stops the switch when the error budget is burning.

## A real drill

```yaml
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: mysql-primary-failover
  title: MySQL primary failover
  owner: dba

spec:
  targets:
    old-primary:
      executor: ssh
      host: ${OLD_PRIMARY_HOST}
      user: ops
      privateKeyFile: ~/.ssh/id_ed25519
    new-primary:
      executor: ssh
      host: ${NEW_PRIMARY_HOST}
      user: ops
      privateKeyFile: ~/.ssh/id_ed25519
    new-primary-sql:
      executor: sql
      driver: mysql
      dsn: ops:${MYSQL_PASSWORD}@tcp(${NEW_PRIMARY_HOST}:3306)/mysql

  objectives:
    rto: 5m
    rpo: 30s

  preflight:
    - id: replication-caught-up
      name: replica lag within threshold
      target: new-primary
      run: mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behind_Source/{print $2}'
      expect:
        equals: "0"

  steps:
    - id: fence-old-primary
      name: fence the old primary to prevent split brain
      target: old-primary
      phase: switch
      risk: high
      approval: true
      run: systemctl stop mysqld
      rollback: systemctl start mysqld

    - id: promote-replica
      name: promote the replica to writable primary
      target: new-primary
      phase: switch
      risk: high
      approval: true
      run: mysql -e "STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;"
      rollback: mysql -e "SET GLOBAL read_only=ON;"

    - id: verify-writable
      name: new primary accepts writes
      target: new-primary-sql
      phase: verify
      run: SELECT @@read_only
      expect:
        equals: "0"
```

```bash
drrehearsal plan   drills/mysql-failover.yaml   # what would happen, touching nothing
drrehearsal run    drills/mysql-failover.yaml   # do it, gate by gate
drrehearsal report <run-id> --html out.html     # a single file you can attach
drrehearsal verify <run-id>                     # re-hash the evidence chain
drrehearsal diff <run-a> <run-b>                # what drifted between two runs
```

More examples: [hello](examples/01-hello.yaml), [MySQL failover](examples/02-mysql-failover.yaml), [Kubernetes drain](examples/03-k8s-node-drain.yaml), [site switch](examples/04-site-switch.yaml), [Windows AD failover](examples/05-windows-ad-failover.yaml), [Prometheus-gated cutover](examples/06-prometheus-gated.yaml), [two-person approval](examples/07-two-person-approval.yaml), [Kubernetes multi-cluster failover](examples/08-k8s-multi-cluster-failover.yaml), [Oracle Data Guard switchover](examples/09-oracle-dataguard-switchover.yaml).

## The access model

| Transport | Reaches |
|---|---|
| `ssh` | Linux/Unix hosts, and through them every database CLI, middleware console, storage vendor CLI and script |
| `winrm` | Windows hosts, where PowerShell is the only shell: domain controllers, SQL Server witness, IIS, file services |
| `http` | cloud APIs, GSLB/DNS, Kubernetes ingress, service mesh, business health endpoints, webhooks |
| `sql` | data-level proof: writability, replication position, row-count agreement |
| `local` | the escape hatch: `kubectl`, `aws`, `govc`, any binary, any script |
| `manual` | a human gate: console action, NOC sign-off, change approval |

There is no Oracle connector, no F5 connector, no VMware connector, and that is the point. Oracle Data Guard switchover is `ssh` + `sql`. F5 failover is `http`. Ceph demotion is `ssh`. Adding a connector per product is how these projects die.

Windows hosts go through `winrm`, with the step's script written in PowerShell. Host keys are verified by default on `ssh`; an unknown host is refused rather than trusted on first connection.

See [the transport matrix](https://fadewalk.github.io/drrehearsal/transports) for how fifteen real systems map onto six primitives.

## How it relates to other tools

| | drrehearsal | Chaos Mesh / ChaosBlade / Litmus | Commercial DR (DRCC, IStorM, Dell DRA) |
|---|---|---|---|
| Primary question | can we switch and prove it | what breaks when X fails | can we switch, with vendor support |
| Core action | a real failover change | fault injection | replication + switchover |
| Environments | any: VM, DB, storage, network, K8s, console | mostly Kubernetes | vendor's replication stack |
| Evidence | hash-chained, self-contained | experiment results | audit reports, vendor lock-in |
| Cost | free | free | six figures |

They compose. Use a chaos tool to find the weakness, use drrehearsal to practise the recovery and file the proof.

## Install

macOS / Linux, one command — picks the archive for your platform, verifies `checksums.txt`, installs to `~/.local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/fadewalk/drrehearsal/main/install.sh | sh
```

Containers: `docker run --rm ghcr.io/fadewalk/drrehearsal version` (`ghcr.io/fadewalk/drrehearsal`). Prefer an archive by hand:

| Platform | amd64 | arm64 |
|---|---|---|
| Linux | `drrehearsal_*_linux_amd64.tar.gz` | `drrehearsal_*_linux_arm64.tar.gz` |
| macOS | `drrehearsal_*_darwin_amd64.tar.gz` | `drrehearsal_*_darwin_arm64.tar.gz` |
| Windows | `drrehearsal_*_windows_amd64.zip` | `drrehearsal_*_windows_arm64.zip` |

Each release ships `checksums.txt`. Or `go install github.com/fadewalk/drrehearsal/cmd/drrehearsal@latest`, or `make build` from source. No cgo, no external services, no database to provision.

## Commands

```text
drrehearsal validate <drill.yaml>          check the document
drrehearsal plan <drill.yaml>              show the plan, touch nothing
drrehearsal plan <drill.yaml> --format mermaid      flowchart of phases, risk, failure paths
drrehearsal plan <drill.yaml> --format mermaid-seq  sequence diagram: who gets touched, how often
drrehearsal plan <drill.yaml> --live       run only the read-only preflight steps (drift check)
drrehearsal run <drill.yaml> [--yes]       execute
drrehearsal run <drill.yaml> --approval alice.json --approval bob.json --trust approvers.txt   signed gates
drrehearsal run <drill.yaml> --override-guard id   continue past a failed guard (recorded)
drrehearsal list [--limit N]               recent runs
drrehearsal status drills/ [--max-age 90d] [--fail-on-stale]   last passing run per drill
drrehearsal policy <drill.yaml> [--policy file] [--format json]   grade recent runs against a release gate
drrehearsal brief <drill.yaml> [--window "…"]   shareable L3 announcement without step commands
drrehearsal report <run-id> [--html path]  terminal or single-file HTML
drrehearsal report <run-id> --framework dora|fca|nist-csf      requirement-to-evidence mapping
drrehearsal verify <run-id> [--pub key.pub]   re-hash the chain; check the signature
drrehearsal diff <run-a> <run-b> [--fail-on-regression]   compare two runs
drrehearsal keygen                         create an Ed25519 signing key
drrehearsal sign <run-id> [--signer name]  sign the chain head
drrehearsal approve request <drill> --step id          write a ticket for one gate
drrehearsal approve sign <ticket> --key k --name alice sign it on your own machine
drrehearsal approve verify --drill f --trust approvers.txt <files…>   check before running
drrehearsal export <run-id> [--out path]   one auditable zip with verify.sh
drrehearsal export <run-id> --format in-toto [--key k]   in-toto Statement v1 (+ DSSE envelope)
drrehearsal verify-attestation <file> [--pub key.pub]    check an attestation's signature
drrehearsal serve [--addr host:port] [--tokens-file path] [--audit path]   read-only console
drrehearsal executors                      list transports
drrehearsal version                        print the version
```

State lives in `~/.drrehearsal/` by default: `drrehearsal.db` (SQLite, pure Go) for the run index and `evidence/<run-id>/` for the records. Override with `--db` and `--evidence-dir`, or point `--store` / `DRREHEARSAL_STORE` at a PostgreSQL database to share the index with a team. See [the run index](https://fadewalk.github.io/drrehearsal/en/store).

## Safety model

- preflight gates abort before anything changes
- per-step timeouts (default 5m)
- approval gates on high-risk steps; `requiredApprovals` asks for distinct people, either typed at the terminal or signed out of band
- signed approvals are checked against a trust list of name + key fingerprint; an unregistered key is refused before the run starts
- the console needs a token off loopback; viewer and auditor are different roles, and every request is audited
- reverse rollback of attempted steps only
- rollback runs without prompts, on a fresh context, so a cancelled drill can still recover
- HTTP step rollback never replays the original request
- `plan` and `--dry-run` never touch a target

It does not guess. No `rollback` means the step is skipped during unwind and reported. No RPO measurement means the report says `not measured`.

## Documentation

Full documentation, in Chinese and English: **<https://fadewalk.github.io/drrehearsal/>**

- [Getting started](https://fadewalk.github.io/drrehearsal/en/getting-started)
- [Architecture](https://fadewalk.github.io/drrehearsal/en/architecture)
- [Transports](https://fadewalk.github.io/drrehearsal/en/transports)
- [Evidence](https://fadewalk.github.io/drrehearsal/en/evidence)
- [Index and comparison](https://fadewalk.github.io/drrehearsal/en/store)
- [Signatures and approvals](https://fadewalk.github.io/drrehearsal/en/trust)
- [Console and bundles](https://fadewalk.github.io/drrehearsal/en/console)
- [Drill spec](docs/en/drill-spec.md)
- [Design notes](docs/en/design.md)
- [Roadmap and comparison](https://fadewalk.github.io/drrehearsal/en/roadmap)

## Status

v0.7, usable. The document format is `drrehearsal.dev/v1alpha1` and stays backwards compatible within the alpha line.

v0.7 adds gates, maturity levels and observability: `drrehearsal policy` grades recent drill history against a release policy (window, latest run, RTO objective, verify step, signature, guards) and exits non-zero on a violation; `metadata.drillLevel` puts a drill on the L1–L4 ladder; `drrehearsal brief` prints an L3 announcement with the window and scope but no commands; a guard can be a bare `expect.prometheus` assertion. Still missing on purpose: keyless signing (Sigstore/cosign) with a transparency log, an OIDC/OTP approval service and a fixed-layout PDF bundle — v0.8 work rather than something to fake here.

## Build

```bash
make build     # bin/drrehearsal
make test      # unit tests
make lint      # go vet
make docs      # build the documentation site (needs Node 20+)
```

## License

Apache-2.0.
