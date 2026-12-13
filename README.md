# rehearsal

**Disaster recovery drills as code, with evidence you can audit.**

A drill is a YAML file. Run it from a terminal or a CI job. You get a measured
RTO, a measured RPO, a reverse rollback when something fails halfway, and a
hash-chained record of every command that actually executed.

[中文说明](README.zh-CN.md) · [Design notes](docs/design.md) · [Drill spec](docs/drill-spec.md)

```bash
go install github.com/fadewalk/rehearsal/cmd/rehearsal@latest
rehearsal run examples/01-hello.yaml
```

```
run 20261213-190815-b48d  hello-rehearsal (三分钟跑通第一个演练)
  [preflight] 本机 shell 可用                    ✓  3ms
  [switch] 模拟一次切换动作                      ✓  1s
  [verify] 验证服务已在新端接管                  ✓  4ms
────────────────────────────────────────────────────────────────
status    PASSED
RTO       1.0s  (target 10.0s)  [met]
steps     3/3 passed
evidence  ~/.rehearsal/evidence/20261213-190815-b48d
```

## Why this exists

Chaos engineering answers *what breaks when this component fails*. A DR drill
answers a different question: *can we move production to the other site, in the
promised time, without losing data, and prove it to an auditor?*

The open source ecosystem is excellent at the first question — Chaos Mesh,
ChaosBlade and LitmusChaos all do it well. It has almost nothing for the second.
That layer lives in commercial DR products, internal platforms that never leave
the company that built them, and Word documents titled "切换手册 v3 最终版".

Rehearsal is that missing layer:

- **Drill as code.** A versioned YAML document, reviewed like any other change.
- **Not a fault injector.** Every step is a real change: fence, promote, shift
  traffic, drain, verify.
- **Five transports, not five hundred connectors.** `ssh`, `http`, `sql`,
  `local`, `manual` reach essentially everything in a datacenter.
- **Measured, not declared.** RTO is wall clock from first switch to first
  passing verify. RPO comes from the replication system, not from optimism.
- **Evidence, not logs.** Every step is a JSON record with the exact command,
  output, exit code and timing, chained with SHA-256. `rehearsal verify`
  detects an edited record.

## A real drill

```yaml
apiVersion: rehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: mysql-primary-failover
  title: MySQL 主库故障切换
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
      name: 备库复制延迟在阈值内
      target: new-primary
      run: mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behind_Source/{print $2}'
      expect:
        equals: "0"

  steps:
    - id: fence-old-primary
      name: 隔离旧主库，杜绝脑裂
      target: old-primary
      phase: switch
      risk: high
      approval: true
      run: systemctl stop mysqld
      rollback: systemctl start mysqld

    - id: promote-replica
      name: 提升备库为可写主库
      target: new-primary
      phase: switch
      risk: high
      approval: true
      run: mysql -e "STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;"
      rollback: mysql -e "SET GLOBAL read_only=ON;"

    - id: verify-writable
      name: 新主库可写
      target: new-primary-sql
      phase: verify
      run: SELECT @@read_only
      expect:
        equals: "0"
```

```bash
rehearsal plan drills/mysql-failover.yaml   # what would happen, touching nothing
rehearsal run  drills/mysql-failover.yaml   # do it, gate by gate
rehearsal report <run-id> --html out.html   # a single file you can attach
rehearsal verify <run-id>                   # re-hash the evidence chain
```

More examples: [hello](examples/01-hello.yaml), [MySQL failover](examples/02-mysql-failover.yaml),
[Kubernetes drain](examples/03-k8s-node-drain.yaml), [site switch](examples/04-site-switch.yaml).

## The access model

| Transport | Reaches |
|---|---|
| `ssh` | Linux/Unix hosts, and through them every database CLI, middleware console, storage vendor CLI and script |
| `http` | cloud APIs, GSLB/DNS, Kubernetes ingress, service mesh, business health endpoints, webhooks |
| `sql` | data-level proof: writability, replication position, row-count agreement |
| `local` | the escape hatch: `kubectl`, `aws`, `govc`, any binary, any script |
| `manual` | a human gate: console action, NOC sign-off, change approval |

There is no Oracle connector, no F5 connector, no VMware connector, and that is
the point. Oracle Data Guard switchover is `ssh` + `sql`. F5 failover is
`http`. Ceph demotion is `ssh`. Adding a connector per product is how these
projects die.

Windows (WinRM) is the honest gap and is on the roadmap.

## How it relates to other tools

| | rehearsal | Chaos Mesh / ChaosBlade / Litmus | Commercial DR (DRCC, IStorM, Dell DRA) |
|---|---|---|---|
| Primary question | can we switch and prove it | what breaks when X fails | can we switch, with vendor support |
| Core action | a real failover change | fault injection | replication + switchover |
| Environments | any: VM, DB, storage, network, K8s, console | mostly Kubernetes | vendor's replication stack |
| Evidence | hash-chained, self-contained | experiment results | audit reports, vendor lock-in |
| Cost | free | free | six figures |

They compose. Use a chaos tool to find the weakness, use rehearsal to practice
the recovery and file the proof.

## Commands

```
rehearsal validate <drill.yaml>          check the document
rehearsal plan <drill.yaml>              show the plan, touch nothing
rehearsal run <drill.yaml> [--yes]       execute
rehearsal list [--limit N]               recent runs
rehearsal report <run-id> [--html path]  terminal or single-file HTML
rehearsal verify <run-id>                re-hash the evidence chain
rehearsal executors                      list transports
rehearsal version                        print the version
```

State lives in `~/.rehearsal/` by default: `rehearsal.db` (SQLite, pure Go) for
the run index and `evidence/<run-id>/` for the records. Override with `--db`
and `--evidence-dir`.

## Safety model

- preflight gates abort before anything changes
- per-step timeouts (default 5m)
- approval gates on high-risk steps, with the step name in the prompt
- reverse rollback of attempted steps only
- rollback runs without prompts, on a fresh context, so a cancelled drill can
  still recover
- `plan` and `--dry-run` never touch a target

It does not guess. No `rollback` means the step is skipped during unwind and
reported. No RPO measurement means the report says `not measured`.

## Status

v0.1, usable. The document format is `rehearsal.dev/v1alpha1` and will stay
backwards compatible within the alpha line.

Roadmap: `known_hosts` verification, WinRM, parallel verify steps, PostgreSQL
store, run comparison, Prometheus assertions, signing, multi-user approvals,
read-only web console.

## Build

```bash
make build     # bin/rehearsal
make test      # unit tests
make lint      # go vet
```

Requires Go 1.24+. No cgo, no external services, no database to provision.

## License

Apache-2.0.
