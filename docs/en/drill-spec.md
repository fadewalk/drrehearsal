# Drill specification

`apiVersion: drrehearsal.dev/v1alpha1`

A drill is one YAML file. It is validated strictly: an unknown field is an
error, not a warning. A typo in `rollbak` must never silently produce a drill
that cannot undo itself.

```bash
drrehearsal validate drills/mysql-failover.yaml
```

---

## Document

```yaml
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill

metadata:
  name: mysql-primary-failover        # required, stable identifier
  title: MySQL 主库故障切换             # human name, shown in reports
  description: ...                    # optional
  owner: dba                          # optional, who is accountable
  tags: [database, failover, p1]      # optional
  compliance:                         # optional, metadata only
    - framework: JR/T 0168-2020
      level: "5"
  annotations:                        # optional free-form
    change-ticket: CHG-2026-1213
  assumptions:                        # optional, what the drill takes for granted
    - standby capacity equals production
  confidence: high                    # optional: high | medium | low
  drillLevel: L2                      # optional: L1 | L2 | L3 | L4 (maturity ladder)

spec:
  targets: {...}
  objectives: {...}
  guards: [...]        # optional, read-only invariants checked before every switch step
  preflight: [...]
  steps: [...]
  rollback: {...}
  notify: [...]        # optional, terminal-state webhooks
```

---

## spec.targets

A map of logical name to endpoint. Steps reference targets by name. The
`executor` field decides how the rest of the fields are read.

### executor: ssh

| Field | Required | Description |
|---|---|---|
| `host` | yes | hostname or IP |
| `user` | yes | login user |
| `password` | one of | password auth |
| `privateKeyFile` | one of | path to a private key, `~` allowed |
| `port` | no | default 22 |
| `knownHostsFile` | no | host key database, defaults to `~/.ssh/known_hosts` |
| `hostKeyFingerprint` | no | pin a `SHA256:…` fingerprint; wins over known_hosts |
| `insecureSkipHostKey` | no | skip the check; only for hosts that are rebuilt hourly, and it is recorded in the evidence |

```yaml
targets:
  old-primary:
    executor: ssh
    host: 10.0.1.11
    user: ops
    privateKeyFile: ~/.ssh/id_ed25519
```

The remote command runs through the login shell. Exit code, stdout and stderr
are captured verbatim into the evidence record.

Host keys are verified by default. An unknown host, or a known host presenting
a different key, fails the connection: there is no trust-on-first-use. Skipping
the check requires writing `insecureSkipHostKey: true` explicitly, and the fact
is visible in the terminal, the evidence record and `plan --format json`.

### executor: winrm

Windows hosts are reached over WinRM, and `run` holds a PowerShell script.

| Field | Required | Description |
|---|---|---|
| `host` `user` `password` | yes | shared with ssh |
| `port` | no | 5985 for HTTP, 5986 when `https: true` |
| `https` | no | use the TLS listener |
| `insecureSkipTLSVerify` | no | accept a self-signed certificate; requires `https: true` |
| `caCertFile` | no | pin a CA instead of turning verification off |

The script is base64 UTF-16LE encoded and handed to PowerShell through
`-EncodedCommand`, so quotes, newlines and non-ASCII text inside the YAML
arrive byte for byte.

### executor: http

| Field | Required | Description |
|---|---|---|
| `baseURL` | yes | prefix for relative `path` values |
| `headers` | no | applied to every request from this target |

```yaml
targets:
  gslb:
    executor: http
    baseURL: https://gslb.internal/api
    headers:
      Authorization: Bearer ${GSLB_TOKEN}
```

A step may use an absolute `path` to leave the base URL behind.

### executor: sql

| Field | Required | Description |
|---|---|---|
| `driver` | yes | `mysql` or `pgx` (PostgreSQL) |
| `dsn` | yes | driver-specific connection string |

```yaml
targets:
  new-primary-sql:
    executor: sql
    driver: mysql
    dsn: ops:${MYSQL_PASSWORD}@tcp(10.0.1.12:3306)/mysql
```

The result set is rendered as tab-separated text with a header row, which is
what `expect` matches against. Use `sql` for proof, not for switching: DDL and
failover commands belong on `ssh` where the vendor's own tooling lives.

### executor: local

| Field | Required | Description |
|---|---|---|
| `workDir` | no | working directory |
| `env` | no | extra environment variables |

```yaml
targets:
  kubectl:
    executor: local
    env:
      KUBECONFIG: /etc/kubernetes/admin.conf
```

This is the escape hatch. `kubectl`, `aws`, `govc`, a vendor binary, a Python
script — anything with a CLI is reachable with no new connector.

### executor: manual

A human gate. The step prompts on the terminal and blocks until answered.

```yaml
targets:
  noc-console:
    executor: manual
```

`--yes` auto-approves every manual gate, which is what CI uses. In an
interactive run the prompt shows the step name and description.

---

## spec.objectives

```yaml
objectives:
  rto: 10m    # first switch → first passing verify
  rpo: 30s    # measured by any step with a measure.rpo regex
```

Both optional. When absent, the report shows the measured value without a
verdict. When present, the run is marked failed if the measurement misses.

### RTO segments

The measured RTO is split into four segments that add up to it, shown in the
terminal and HTML report:

| Segment | Range |
|---|---|
| `prepare` | run start → first switch step (preflight, gates; before the RTO clock) |
| `authorize` | time waiting for human sign-off inside the RTO window |
| `switch` | the switching work itself |
| `verify` | last switch finishing → first passing verify finishing |

Set optional per-segment limits with `rtoSegments`:

```yaml
objectives:
  rto: 10m
  rtoSegments:
    authorize: 2m   # waiting on sign-off is not a switching problem
    verify: 2m
```

Segments are for display and target comparison only; pass/fail is still decided
by the overall `rto` / `rpo`.

---

## spec.preflight

A list of steps with identical schema to `spec.steps`, executed before
anything changes. Any failure aborts the run and **no rollback happens**,
because nothing was touched.

Use it for the checks that make a drill safe to start: replica caught up,
cluster healthy, change window open, on-call engineer present.

---

## spec.steps

```yaml
steps:
  - id: promote-replica            # required, unique across the document
    name: 提升备库为可写主库          # required-ish, defaults to id
    target: new-primary            # required, must exist in targets
    phase: switch                  # preflight | switch | verify | rollback
    risk: high                     # low | medium | high (default low)
    approval: true                 # block for confirmation
    requiredApprovals: 2           # how many distinct sign-offs (default 1)
    timeout: 120s                  # default 5m
    run: mysql -e "..."            # command (ssh/local/sql)
    method: POST                   # HTTP verb (http)
    path: /v1/failover             # URL or path (http)
    body: '{"site":"bj"}'          # request body (http)
    headers: {...}                 # per-step headers (http)
    expect: {...}                  # assertion
    measure: {...}                 # numeric extraction
    rollback: mysql -e "..."       # undo command
    continueOnError: false         # best-effort step
```

### phase

| Phase | Meaning | Failure behaviour |
|---|---|---|
| `preflight` | gate | abort the run, no rollback |
| `switch` | change the world | roll back attempted steps |
| `verify` | prove the change worked | roll back attempted steps |
| `rollback` | reserved for engine-generated undo steps | — |

`preflight` steps declared under `spec.preflight` get the phase automatically.

### retries and parallelism

| Field | Type | Meaning |
|---|---|---|
| `idempotent` | bool | running this step twice leaves the same state as running it once |
| `retries` | int | extra attempts after a failure; requires `idempotent: true` |
| `retryDelay` | duration | pause between attempts, default 3s |
| `waitFor` | duration | preflight/verify only: keep polling every `retryDelay` (default 5s) until the assertion holds or this window runs out; cannot be combined with `retries` |
| `parallel` | bool | may run alongside adjacent verify steps; verify phase only |

- **Retries require an idempotent step.** Retrying a "demote the primary"
  step would run the incident twice. `validate` rejects `retries` on a step
  without `idempotent: true`.
- **Only verify steps may be parallel.** Switch steps have an order because
  one creates the precondition for the next; assertions are independent.
- **Every attempt gets its own timeout.** `timeout: 30s` with `retries: 2`
  means three tries of 30 seconds each, not 30 seconds total.
- **A wait is a window, not a count.** Rollouts, GSLB propagation and replica
  catch-up finish on the system's schedule. `waitFor: 2m` means "move on as
  soon as the assertion holds, give up after two minutes"; `retries` is a
  fixed attempt budget for actions that are already idempotent. `validate`
  rejects a step that sets both.

```yaml
- id: verify-rollout
  phase: verify
  waitFor: 2m          # re-check every retryDelay until the assertion holds or 2m is up
  retryDelay: 5s
  run: kubectl -n app get pods -l app=checkout --field-selector=status.phase=Running --no-headers | wc -l
  expect:
    regex: "^[3-9][0-9]*$"
```

The number of polls is stored as `meta.attempts` in the evidence record, and
the terminal summary ends the line with `after N attempts`.

### risk and approval

`risk` is documentation and a warning device; it does not change execution.
`approval: true` on a non-low-risk step blocks for a terminal confirmation
unless `--yes` is passed. Use it on every step that removes capacity or
redirects traffic.

`requiredApprovals` asks for that many distinct names; the same person twice
fails the step. The sign-off can be typed at the terminal or arrive as an
out-of-band ticket (`run --approval … --trust`), which prompts for nothing and
only verifies signatures. `--yes` skips gates, and cannot be combined with
`--approval`. Who signed, when, with which key and how (ticket or terminal)
lands in the evidence record under `meta.approval.N.by` / `.at` / `.key` / `.via`.
See [signatures and approvals](/en/trust) for what the mechanism does and does
not prove.

### expect

```yaml
expect:
  status: 200                 # HTTP status (http steps)
  equals: "0"                 # exact match, whitespace trimmed
  contains: "primary"         # substring
  notContains: "read_only=ON" # inverse substring
  regex: "^[0-9]+$"           # regular expression
  jsonPath:                   # dotted paths into a JSON body
    $.db.primary: 10.0.1.12
    $.ok: "true"
```

All present assertions must pass. With no `expect` block the contract is:
exit code zero, and for HTTP a 2xx status.

### expect.prometheus

Some objectives produce no stdout worth asserting on. How many replicas are up,
whether the error rate dropped, whether the queue drained: those facts live in
the monitoring system. Instead of asking people to write curl plus jq and
compare strings, the threshold goes into the drill:

```yaml
expect:
  prometheus:
    url: http://prometheus.monitoring:9090
    query: sum(up{job="api",env="dr"})
    compare: gte
    value: 3
```

| Field | Meaning |
|---|---|
| `url` | Prometheus API base, e.g. `http://host:9090`; a full `/api/v1/query` also works |
| `query` | PromQL expression, evaluated by Prometheus |
| `compare` | `eq`, `ne`, `gt`, `gte`, `lt`, `lte`; required when `value` is set |
| `value` | threshold; omit it to assert only that a sample exists |
| `tolerance` | float tolerance, used by `eq` and `ne` |
| `headers` | extra request headers, for basic auth or bearer tokens |
| `timeout` | query timeout, 15s by default |

Three boundaries, stated because vague ones cost trust later:

- **It is not a PromQL engine.** Prometheus evaluates the expression; this tool
  fetches one sample and applies the comparison. Range queries are refused with
  a hint to aggregate first.
- **`NaN` and an empty vector are failures.** A query that returns nothing does
  not pass optimistically; it fails with "no series".
- **The sample goes into the evidence.** Raw text, number, expression and
  timestamp land in `meta`, so an auditor can see what the monitoring system
  actually answered at that moment.

### measure

```yaml
measure:
  rpo: "^(\\d+)$"   # exactly one capture group, seconds
```

Applied to stdout after trimming. The measured value is compared with
`objectives.rpo` and recorded in the report.

### rollback

A shell command executed by the same target and executor as the step. The
engine runs rollbacks in reverse order of attempted steps, on a fresh context,
without approval prompts.

A step without `rollback` is skipped during unwind and reported as such.

### continueOnError

Marks a best-effort step: a failure is recorded but does not abort the drill or
trigger rollback. Use it for optional evidence collection, never for a switch.

---

## spec.notify

Half the value of a drill is that someone knows the result. `notify` posts the
summary when the run reaches a terminal state:

```yaml
spec:
  notify:
    - name: oncall
      url: https://hooks.example.com/services/T000/B000/${WEBHOOK_TOKEN}
      on: [failed, rolled-back]
      headers:
        X-Drill: drrehearsal
      timeout: 10s
```

| Field | Meaning |
|---|---|
| `name` | what the report calls it; defaults to the URL host |
| `url` | POST target, `http://` or `https://` |
| `on` | `passed`, `failed`, `rolled-back`, `aborted`; empty means all |
| `headers` | extra headers; tokens expand from `${VAR}` |
| `timeout` | delivery timeout, 10s by default |

Delivery is deliberately unheroic:

- **A failed webhook never fails the drill.** The drill already happened; losing
  the announcement must not rewrite the verdict.
- **Delivery joins the evidence chain.** Each attempt writes a `notify-*`
  record with the destination (query string and userinfo stripped), the HTTP
  status and the error. "We told on-call" and "we assumed we told on-call" are
  different claims.
- **The body is a summary.** Run id, drill, status, RTO/RPO, step counts, evidence
  directory. No credentials, no full logs.

## spec.guards

`guards` are read-only invariant probes checked before every `switch` step.
A guard must pass before the next change is allowed; when it fails the step is
refused and, if anything already changed, completed steps are rolled back in
reverse. Approval asks a person; a guard asks the system.

```yaml
guards:
  - id: beijing-warm
    description: do not shift traffic until Beijing is warm
    target: gslb
    method: GET
    path: /v1/pools/app/beijing
    expect:
      status: 200
      jsonPath:
        $.state: warm
```

Fields are the same probe fields a step uses: `target` is required, `run` or
`method` is needed, and `path` `body` `headers` `expect` `timeout` are optional.

A guard can also be a pure **observability gate**: no probe command, only a
Prometheus assertion. The engine runs `true` as a no-op probe and the number
from Prometheus decides:

```yaml
guards:
  - id: error-budget-ok
    description: error ratio must stay under 5% before the switch
    target: edge          # any target (local recommended); the assertion needs no probe
    expect:
      prometheus:
        url: ${PROM_URL}
        query: sum(rate(http_requests_total{code=~"5.."}[5m])) / sum(rate(http_requests_total[5m]))
        compare: lt
        value: 0.05
```

When both `run` and `method` are empty, `expect.prometheus` is required;
`validate` rejects the guard otherwise.

`metadata.drillLevel` places the drill on the L1–L4 maturity ladder: `L1`
tabletop walkthrough, `L2` announced failover, `L3` unannounced failover, `L4`
game day with injected faults. Metadata only; `plan` and `brief` surface it.

- Each guard is recorded in the evidence chain under `phase: guard` with step id
  `guard:<id>`; guards are not counted in the step pass rate
- A failed guard stops the drill before the next switch: earlier switches are
  rolled back, later ones do not run
- To continue past a failed guard explicitly, pass `--override-guard <id>`
  (repeatable). The failed record stays, and evidence `meta` records
  `guard: <id>` plus `overridden: "true"`

## spec.rollback

```yaml
rollback:
  strategy: reverse   # default
```

- `reverse` — unwind attempted steps newest first
- `none` — leave the environment as it is after a failure, for drills that are
  themselves the disaster (a real evacuation) or for debugging

---

## Environment variables

Any string field may reference `${VAR}`. Expansion happens at load time, before
validation. A referenced variable that is not set is a hard error: expanding a
missing credential to an empty string is how drills take down production.

Secrets therefore never enter the document or the evidence. The evidence
records the expanded command, so prefer passing secrets through the
environment of the target rather than inlining them in `run`.

---

## Validation rules

`drrehearsal validate` fails on:

- wrong `apiVersion` or `kind`
- missing `metadata.name`
- no targets, no steps
- unknown executor, missing required target fields
- unknown `target` reference
- duplicate `step.id`
- invalid `phase`, `risk` or `rollback.strategy`
- a step with neither `run` nor `method`
- an invalid `expect.regex`
- a `measure.rpo` without exactly one capture group
- any unknown YAML field
