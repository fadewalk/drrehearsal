# Design: connecting to everything without building 200 connectors

> This is the document I wished existed when I started. It explains why
> drrehearsal looks the way it does, what it borrows, and what it deliberately
> refuses to do.

## The problem nobody open-sourced

A disaster recovery drill is not a chaos experiment. They share vocabulary and
nothing else.

A chaos experiment asks: *what happens to my system when this component
breaks?* It injects a fault and watches. The valuable output is a discovery.

A DR drill asks: *can we actually move production to the other site, within the
promised time, without losing data, and can we prove it to an auditor?* The
valuable output is a signed record of a completed change.

The second question is what banks, payment companies and government systems are
required to answer every year. It is also the one the open source ecosystem
barely touches. Chaos Mesh, ChaosBlade and LitmusChaos are excellent at the
first question and have no concept of the second. The commercial products that
answer the second question (Veritas, 美创 DRCC, IStorM DR, Dell DRA) start at
six figures and assume you bought their replication layer.

So the gap is not "another fault injector". It is the layer between a runbook
in a Word document and a script someone runs by hand at 2am:

- what exactly runs, in what order, against which system
- who approved it
- how long recovery actually took
- what proves the business was healthy afterwards
- how to undo it when step 4 of 7 fails

That layer is small, boring, and missing.

## The connector trap

The obvious design is one connector per system: Oracle, MySQL, PostgreSQL,
Redis, Kafka, RabbitMQ, Nginx, F5, LVS, VMware, Ceph, AWS, Azure, Alibaba Cloud,
Kubernetes, DNS, object storage... That list never ends. It is also how every
internal drill platform I have seen turned into an unmaintainable monster, and
why most of them never leave the company that built them.

The insight that makes a small tool viable is this: **almost every system in a
datacenter is reachable through one of six transports.**

| Transport | Covers |
|---|---|
| `ssh` | Linux/Unix hosts, and therefore every database CLI, middleware console, storage vendor CLI and custom script on them |
| `winrm` | Windows hosts where only PowerShell exists: domain controllers, the SQL Server witness, IIS, file services |
| `http` | Cloud APIs, GSLB/DNS services, Kubernetes ingress, service meshes, feature flags, business health endpoints, webhooks |
| `sql` | Data-level proof: is the new primary writable, did the replica catch up, do row counts agree |
| `local` | The escape hatch. Any CLI, any kubectl, any vendor binary, any script |
| `manual` | Things only a human can confirm: a console in a datacenter, a phone call to the NOC, a business sign-off |

Windows goes through `winrm`, the sixth primitive: the step holds PowerShell,
and the script travels as `-EncodedCommand`, sidestepping the three parsers a
plain command line would pass through.

Everything else is composition. F5 failover is `http`. Oracle Data Guard
switchover is `ssh` plus `sql`. Ceph demotion is `ssh`. VMware HA admission
control is `http` against vCenter. Kubernetes drain is `local` plus `kubectl`.
The tool never needs to know what an F5 is.

This is the same bet Ansible made with modules and the same one Terraform made
with providers, minus the provider ecosystem: a small core, a wide escape
hatch, and no connector sprawl.

## Three layers, one direction

```
Drill document (YAML, in git)
        │
        ▼
   Execution engine          ordering, timeout, approval, rollback, RTO/RPO
        │
        ▼
   Transport primitives      ssh | http | sql | local | manual
        │
        ▼
   Your actual systems       VMs, databases, GSLB, storage, K8s, consoles
```

The document is the contract. The engine is generic. Transports are dumb.

A drill declares intent, never implementation of a specific product:

```yaml
- id: promote-replica
  phase: switch
  target: new-primary
  risk: high
  approval: true
  run: mysql -e "STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;"
  rollback: mysql -e "SET GLOBAL read_only=ON;"
```

Nothing in that step says "MySQL 8.0 on RHEL 8 with systemd". It says what to
run. The target says where. If the command needs to change, the document
changes; the engine does not.

## Phases are the core abstraction

Most drill tools model a run as "a list of steps". That is too weak, because
the steps have different meanings and different failure semantics.

| Phase | Meaning | On failure |
|---|---|---|
| `preflight` | A gate. Can we even start? | Abort. Nothing has changed, so nothing to undo. |
| `switch` | Change the state of the world. | Stop and roll back everything attempted. |
| `verify` | Prove the change achieved its objective. | Stop and roll back. A switch that cannot be verified is not a success. |
| `rollback` | Undo, generated automatically from step `rollback` fields. | Report loudly; never silently continue. |

The distinction between `switch` and `verify` is the whole point. A drill that
only runs commands measures effort. A drill that verifies measures outcome.

Preflight is separate for a reason that has bitten every SRE at least once:
running a failover with a lagging replica converts a drill into an incident.
A gate that refuses to start is worth more than a rollback that works.

## RTO and RPO, measured not declared

Every DR plan has numbers in it. Almost none of them are measured.

**RTO** here is wall clock from the first `switch` step to the first passing
`verify` step. That is what an operator actually promises: how long the service
was degraded, including the human phone call in the middle. Not the sum of
command durations, which is always flatteringly small.

**RPO** cannot be derived from timing. It depends on the replication technology:
GTID position, SCN, storage snapshot sequence, Kafka offset. So the document
declares where to read it:

```yaml
- id: record-rpo
  phase: verify
  run: mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behind_Source/{print $2}'
  measure:
    rpo: "^(\d+)$"
```

The engine extracts the number, compares it with the objective, and puts both
in the report. If a drill cannot measure RPO, it says `not measured` instead of
pretending. An honest gap is better than a comfortable lie.

## Evidence, not logs

Point 8.6 of the SRE book says incident response is a rehearsal. The corollary
for drills is harsher: **a drill that leaves no evidence did not happen.**

Logs are for debugging. Evidence is for someone who does not trust you. The
difference is structure and tamper resistance:

- one JSON record per step: exact command, exact stdout/stderr, exit code,
  start time, duration, target, executor, risk
- records are chained: each carries the SHA-256 of the previous record
- `drrehearsal verify <run>` re-hashes the chain and reports the first broken link
- the HTML report is a single file with no external assets, so it survives
  being emailed, archived, or attached to a change ticket for seven years

This is borrowed from supply chain tooling (in-toto, sigstore) and from what
auditors actually ask for: not "did it succeed", but "prove that this is the
record of what happened".

Cryptographic signing is the obvious next step and is deliberately not in
v0.1. A hash chain detects accidental edits and casual tampering; it does not
prove who ran it. Signing needs key management, and key management needs a
decision about where keys live that should not be made in a hurry.

## Safety model

A drill is a production change with a friendly name. The engine assumes it will
go wrong:

1. **Preflight gates** refuse to start on a bad precondition.
2. **Timeouts** on every step, default 5 minutes, so a hung SSH session cannot
   freeze a drill forever.
3. **Approval gates** on steps marked `approval: true` with non-low risk. The
   prompt shows the step name, not a generic "are you sure".
4. **Reverse rollback** unwinds attempted steps, using each step's own
   `rollback` command, newest first.
5. **Rollback ignores approvals.** Restoring the previous state must never wait
   for a prompt, and it runs on a fresh context so a cancelled drill can still
   recover.
6. **Ctrl-C** stops the drill and triggers the same rollback path.
7. **`plan`** shows every step, target, risk flag and command without touching
   anything. `run --dry-run` is the same thing.

What the engine deliberately does **not** do: guess. If a step has no
`rollback`, rollback skips it and says so. If RPO cannot be measured, the
report says so. Silent assumptions are how drills become incidents.

## Why Go, and why no React

**Go** because the artifact is a single static binary that must run on a laptop,
a jump host, a bastion with no package manager, and a CI runner. Cross
compilation, no runtime, and a mature SSH/Kubernetes/database ecosystem make it
the only boring choice.

**SQLite (pure Go, no cgo)** because the first-run experience decides whether a
project lives. `go install` must produce a working binary with no database to
provision. The store is one table pair and an interface small enough to swap for
PostgreSQL when a team needs shared history.

**YAML** because drills belong in git next to the runbooks and the Terraform.
Review, blame, and pull request are the workflow; a UI that owns the definition
would break it.

**No React in v0.1.** A web console is the most seductive way to spend six
months and ship nothing. The first version needs to be useful from a terminal
in five minutes. The HTML report covers the "show my manager" case with zero
build step, zero JavaScript and zero deployment. A web UI becomes justified
when multiple people need to browse history together, and not before.

## What was borrowed, and from whom

| Source | Idea taken |
|---|---|
| ChaosBlade | target + action + scope model; a small set of primitives over a huge scenario matrix |
| Ansible | inventory-style targets, no agent, module-per-transport |
| Terraform | `plan` before `apply`; declarative document as the source of truth |
| Kubernetes | phases and reconciliation, status reported separately from spec |
| Google SRE (DiRT, Wheel of Misfortune) | drills are organizational, not technical; measure the response, not the script |
| Probavi, Tumult | evidence as a first-class output; RTO/RPO as measured facts |
| in-toto / sigstore | hash-chained, verifiable records |

## What is deliberately out of scope

- **Being a chaos platform.** No fault injection, no steady-state hypothesis
  loops, no experiment scheduling. Use Chaos Mesh for that. Rehearsal is the
  layer after the fault, when someone has to decide to switch.
- **Being a backup product.** It does not take backups, manage retention, or
  talk to storage arrays. It verifies that the recovery procedure works.
- **Being a CMDB.** Targets are declared in the drill. If you have 4,000 hosts,
  generate the document from your CMDB; do not make this tool one.
- **Being a workflow engine.** No arbitrary DAGs, no branching, no loops. A
  drill is a sequence with gates. The one exception is independent verify
  assertions: their outcomes cannot affect each other, so running them
  concurrently is honest. Switch steps stay ordered, because they depend on
  each other.

## Roadmap

- v0.2 — done: `known_hosts` verification, WinRM transport, per-step retries,
  `--parallel` for independent verify steps
- v0.3 — Postgres store, run comparison (`drrehearsal diff <a> <b>`), Prometheus
  metric assertions, notification webhooks
- v0.4 — done: detached Ed25519 signing, multi-person approval records,
  read-only web console, compliance bundle
- v0.5 — done: out-of-band signed approval tickets, console roles and audit log
- v1.0 — stable document API, plugin SDK for out-of-tree transports
