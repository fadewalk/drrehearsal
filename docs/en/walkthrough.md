# A full drill, start to finish: MySQL primary failover

[Getting started](/en/getting-started) only runs hello. This page walks one real database failover drill from the first line of YAML to the evidence bundle: write the drill, validate and plan it, run it, see what a failure rolls back, and hand the result to an auditor.

It uses [`examples/02-mysql-failover.yaml`](https://github.com/fadewalk/drrehearsal/blob/main/examples/02-mysql-failover.yaml) from the repo: one MySQL primary, one replica, a stated target of RTO 5 minutes and RPO 30 seconds.

## 1. The drill

Three phases, and reading it is reading the runbook:

| Phase | Steps | What happens |
|---|---|---|
| preflight | `replication-caught-up`, `old-primary-reachable` | replica lag is 0 and the old primary is manageable, or nothing starts |
| switch | `fence-old-primary`, `promote-replica` | stop the old primary first (no split brain), then promote the replica to a writable primary |
| verify | `verify-writable`, `verify-replica-position`, `verify-business-write` | `@@read_only` is 0, replica lag is captured as RPO evidence, a business write probe succeeds |

Both switch steps are `risk: high` with `approval: true`; nothing runs without a sign-off:

```yaml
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
  run: |
    mysql -e "STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;"
  rollback: mysql -e "SET GLOBAL read_only=ON;"
```

Three choices in there are not decoration:

- **Fence first, then promote.** `fence-old-primary` sits before `promote-replica`; the order *is* the split-brain protection.
- **Assertions use what the business can observe.** `verify-writable` reads `SELECT @@read_only`, not "the command printed no error".
- **Every switch has a `rollback`.** When a later step fails, the engine unwinds them in reverse order.

## 2. Validate and plan

Set the environment variables (the `${VAR}` references expand when the drill is parsed):

```bash
export OLD_PRIMARY_HOST=10.0.0.11 NEW_PRIMARY_HOST=10.0.0.12 \
       OPS_SSH_KEY=~/.ssh/id_ed25519 MYSQL_OPS_PASSWORD=...

drrehearsal validate examples/02-mysql-failover.yaml
# ok  mysql-primary-failover  (3 targets, 2 preflight, 5 steps)
```

`plan` connects to nothing and prints exactly what would happen:

```text
drill     mysql-primary-failover (MySQL 主库故障切换)
owner     dba
objectives  RTO 5m0s / RPO 30s
rollback  reverse

preflight
   1.   replication-caught-up        preflight  10.0.0.12          mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behi…
   2.   old-primary-reachable        preflight  10.0.0.11          systemctl is-active mysqld

steps
   3.   fence-old-primary            switch     10.0.0.11          systemctl stop mysqld [high-risk] [approval]
   4.   promote-replica              switch     10.0.0.12          mysql -e "STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only… [high-risk] [approval]
   5.   verify-writable              verify     mysql              SELECT @@read_only
   6.   verify-replica-position      verify     10.0.0.12          mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behi…
   7.   verify-business-write        verify     mysql              CREATE DATABASE IF NOT EXISTS rehearsal_probe; CREATE TABLE IF …

nothing was executed (plan mode)
```

That output should be readable aloud in a change review. For a diagram, `drrehearsal plan --format mermaid examples/02-mysql-failover.yaml` emits a flowchart or sequence diagram; see [YAML as a diagram](/en/visualize).

## 3. Run it

```bash
drrehearsal run examples/02-mysql-failover.yaml
```

At the two `risk: high` switch steps the terminal stops and waits for confirmation. In CI pass `--yes`, or use the out-of-band signed tickets `--approval … --trust` (see [Signatures and approvals](/en/trust)).

Each step prints one line and the run ends with a summary. It looks roughly like this (timings depend on your environment):

```text
status    PASSED
RTO       42.6s  (target 5m0s)  [met]
RPO       0s     (target 30s)   [met]
steps     7/7 passed
evidence  ~/.drrehearsal/evidence/<run-id>
```

`RTO` is wall clock from the first switch to the first passing verify; `RPO` comes from the replica lag captured by `measure.rpo` in `verify-replica-position`. Both are measured, not declared.

When a switch has to wait for the system to converge (a rollout finishing, replication catching up, a GSLB record propagating), put `waitFor: 2m` on the verify step; see the [drill spec](/en/drill-spec#retries-and-parallelism).

## 4. What a failure does

If a verify fails, the engine stops instead of going on, and runs the `rollback` commands of the steps already attempted, **in reverse order**. For this drill that means `SET GLOBAL read_only=ON` first, then `systemctl start mysqld`.

Here is a real failure run on a laptop, using a variant of `examples/01-hello.yaml` with one assertion that cannot pass:

```text
  [verify] 验证新主库可写       running…
  [verify] 验证新主库可写       ✗  18ms  expected output "read_only=0", got "read_only=1"

rollback (reverse)
  [rollback] undo 模拟一次切换动作   running…
  [rollback] undo 模拟一次切换动作   ✓  19ms

status    ROLLED-BACK
steps     3/4 passed
```

Rollback steps go into the evidence chain and the report too: which step failed, what was undone, and whether the undo worked are all facts you can look up later.

## 5. Evidence, report and export bundle

After the run, take the `<run-id>` printed by `run` (or find it with `drrehearsal list`):

```bash
drrehearsal verify <run-id>
# ok  evidence chain intact  ~/.drrehearsal/evidence/<run-id>
# no signature (run "drrehearsal sign <run-id>" to add one)

drrehearsal report <run-id> --html report.html
# wrote report.html

drrehearsal export <run-id> --out bundle.zip
# bundle   bundle.zip
#          5 records, head c7d0d9f2df10…
#          unsigned: the bundle verifies by digest only
#          verify with: sh verify.sh (inside the zip)
```

`bundle.zip` contains what an auditor asks for:

```text
report.html
report.txt
evidence/*.json        # one record per step: command, output, exit code, timing, previous hash
manifest.json
SHA256SUMS
verify.sh              # unpack and run: sh verify.sh
```

- To sign it: `drrehearsal sign <run-id>`, then `drrehearsal verify <run-id> --pub <key.pub>`; the bundle carries the signature (see [Evidence](/en/evidence)).
- To compare two runs: `drrehearsal diff <run-a> <run-b>`; `--fail-on-regression` works as a CI gate (see [Index and comparison](/en/store)).
- To browse in a browser: `drrehearsal serve` (see [Console and bundles](/en/console)).

## 6. Next

- Put the drill in Git and review it with the change ticket — that gate matters more than any tool.
- Install the binary in CI, run `validate` and `plan`; schedule the real `run` for the drill window.
- For other systems, copy from [`examples/`](https://github.com/fadewalk/drrehearsal/tree/main/examples): Kubernetes multi-cluster, Oracle Data Guard, Windows AD and Prometheus gates are all there.