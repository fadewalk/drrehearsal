# Evidence

> A drill that leaves no evidence did not happen.

That sentence is uncomfortable for SREs, and it drives the most important data structure in this project.

## Logs versus evidence

Logs are for debugging: timestamps, levels, messages, sampled, rotated, deleted. Evidence is for **people who do not trust you**: auditors, regulators, a colleague doing a postmortem. It needs two properties: **structural completeness** and **detectable tampering**.

Every run writes a series of JSON records under `<evidence-dir>/<run-id>/`, one per step, named `NNN-<step-id>.json`, where the number is execution order.

![Evidence chain: each record carries the previous SHA-256](/evidence-en-light.svg){.dr-light-only .dr-wide}
![Evidence chain: each record carries the previous SHA-256](/evidence-en-dark.svg){.dr-dark-only .dr-wide}

## One record

```json
{
  "runId": "20261213-214012-9f3c",
  "drillName": "mysql-primary-failover",
  "stepId": "promote-replica",
  "stepName": "promote the replica to writable primary",
  "phase": "switch",
  "target": "new-primary",
  "executor": "ssh",
  "risk": "high",
  "status": "passed",
  "command": "mysql -e \"STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;\"",
  "stdout": "",
  "stderr": "",
  "exitCode": 0,
  "startedAt": "2026-12-13T21:40:24.118+08:00",
  "durationNs": 8120000000,
  "previousHash": "9d1c…a7",
  "hash": "4f8b…e2"
}
```

Why each field is there:

| Field | Reason |
|---|---|
| `command` | the literal command, not a summary or a template; an auditor wants to see what ran |
| `stdout` / `stderr` | literal output. Output on success matters too — it proves what was observed |
| `exitCode` | process exit code, with an `error` field explaining why an assertion failed |
| `target` / `executor` | which machine, through which primitive. These decide what the record can prove |
| `risk` | risk level, so approvals can be audited after the fact |
| `startedAt` / `durationNs` | the real timeline, and the raw material for RTO |
| `previousHash` / `hash` | the chain |

There is no "operator" field. The human is recorded in shell history, in the CI trigger, in the change ticket; approval gates add `meta.approval.N.by`. v0.4 added detached Ed25519 signing (`drrehearsal sign`, verifiable with `openssl`, not a cosign-compatible format), and v0.5 added out-of-band approval tickets.

## How the chain is computed

```text
hash = SHA-256( JSON(record with hash="") )
```

The record's own `hash` is cleared before hashing; every other field, including `previousHash`, participates. The first record has `previousHash: ""`.

Two properties follow:

- Edit any record's content → its `hash` no longer matches.
- Delete a record in the middle → the next record's `previousHash` no longer matches.

`drrehearsal verify <run-id>` re-hashes the whole chain in filename order and reports **the first** broken record:

```text
$ drrehearsal verify 20261213-214012-9f3c
ok  evidence chain intact  /var/lib/drrehearsal/evidence/20261213-214012-9f3c
```

```text
$ drrehearsal verify 20261213-214012-9f3c
002-switch.json: record modified (hash mismatch)
```

It cannot prove **who** ran it. It proves the record has not been edited since it was written. For most audit conversations, that is the first question.

## Reports versus evidence

`drrehearsal report <run-id> --html out.html` produces a **summary**, not the evidence:

- The summary answers "did it pass, what was the RTO, which step failed".
- The evidence answers "what exactly ran, what did it print, has it been modified".

The report prints the evidence directory path. Archive them together: HTML for humans, JSON for machines and re-verification.

The HTML report is a single file: inline CSS, zero JavaScript, zero external assets. Opening it ten years from now needs no network and no tooling.

## An audit conversation

> **Auditor**: did you run a DR exercise this year?
>
> **You**: two. A MySQL primary failover in Q3, a site switch in Q4.
>
> **Auditor**: prove it.
>
> **You**: here are the reports and the evidence directories. The report shows RTO 42.7s and RPO 0s, plus the steps, the owning team, and every command with its output in JSON. `drrehearsal verify` re-hashes the chain and confirms nothing was edited.
>
> **Auditor**: where does RPO 0 come from?
>
> **You**: `Seconds_Behind_Source` from `SHOW REPLICA STATUS`, extracted by regex; the raw output is in `005-measure-rpo.json`.

That last sentence is the point: **every number traces back to raw output**. Logs cannot do that, and neither can a spreadsheet.

## Boundaries

What it deliberately does not do:

- **The chain alone is not proof against a deliberate rewrite.** Anyone with root can recompute it. A signature catches truncation and a swapped head, and cannot be forged without the private key; external timestamping is still missing, so the signing time is the local clock's claim.
- **It does not prove the operator's identity.** A signature proves who holds a key, not which human they are. Out-of-band approvals bind a name to a key fingerprint, but which person holds that key is the change board's registration.
- **It does not replace monitoring.** It proves the switch executed and verified; it does not prove the business stayed healthy for the next 24 hours.
- **It does not upload anything.** Evidence stays in the directory you chose; archiving is your policy.

## Layout and retention

One directory per run maps cleanly onto retention policies:

```bash
# archive to object storage
aws s3 cp --recursive ~/.drrehearsal/evidence/20261213-214012-9f3c \
  s3://dr-evidence/2026/Q4/mysql-failover/

# or keep just the report and retain the evidence to policy
drrehearsal report 20261213-214012-9f3c --html Q4-mysql-failover.html
```

The SQLite index can be rebuilt at any time (`drrehearsal list` depends on it, but deleting it does not affect evidence). That is why index and evidence are separate: one is convenience, the other is fact.
