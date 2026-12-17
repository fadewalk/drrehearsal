# Transports

DR tooling is easily captured by "how many systems do you support". drrehearsal's answer: **it does not support systems, it supports six ways of getting a command to one.**

| Primitive | Reaches |
|---|---|
| `ssh` | Linux / Unix hosts, and everything on them: database CLIs, middleware scripts, storage vendor CLIs, in-house tools |
| `winrm` | Windows hosts where only PowerShell exists: domain controllers, the SQL Server witness, IIS, file services |
| `http` | cloud APIs, GSLB / DNS, Kubernetes ingress, service meshes, health endpoints, webhooks |
| `sql` | data-level proof: is the new primary writable, did the replica catch up, do row counts agree |
| `local` | the escape hatch: `kubectl`, `aws`, `govc`, any binary, any script |
| `manual` | things only a human can confirm: a console in a datacenter, a call to the NOC, a business sign-off |

An assertion can check any outcome, but **there are only six ways in**. That is not a capability gap; it is a maintenance boundary.

## ssh: the most general one

Almost everything in a datacenter eventually exposes a shell. Oracle's `sqlplus`, Ceph's `ceph` CLI, Keepalived's `systemctl`, a storage vendor's private CLI — all one command away.

```yaml
targets:
  db-host:
    executor: ssh
    host: ${DB_HOST}
    user: ops
    port: 22
    privateKeyFile: ~/.ssh/id_ed25519

steps:
  - id: demote-ceph-mon
    phase: switch
    target: db-host
    run: ceph osd set noout && systemctl stop ceph-mon@$(hostname -s)
    rollback: systemctl start ceph-mon@$(hostname -s) && ceph osd unset noout
    expect:
      contains: "marked"
```

Boundaries and traps:

- **Every execution is a fresh session.** `cd` and `export` do not persist between steps. If several commands must share an environment, make it one command or use `bash -lc '...'`.
- **Host keys are verified by default.** An unknown host is refused rather than trusted on first use. A disposable lab host can opt out with `insecureSkipHostKey: true`, which is recorded in the evidence; a production host should be pinned with `hostKeyFingerprint: SHA256:…`, which takes precedence over `known_hosts`.
- `$` in a command is interpreted by the remote shell. Escape it or pass values through environment variables.

## winrm: the Windows half

The hard part of enterprise DR is rarely Linux - that half has SSH, Ansible and
a decade of scripts. The hard part is Windows: domain controllers, the SQL
Server witness, the IIS front end, the file share the business actually uses.
Those hosts do not hand you a shell by default.

```yaml
targets:
  dc02:
    executor: winrm
    host: 10.20.0.12
    user: DOMAIN\\drill
    password: ${WINRM_PASSWORD}
    https: true
    insecureSkipTLSVerify: true

steps:
  - id: promote-witness
    phase: switch
    target: dc02
    run: |
      $w = Get-SqlWitnessInfo -ClusterName "BOS-CLUSTER"
      if ($w.State -ne 'Up') { throw "witness not up: $($w.State)" }
```

What to watch out for:

- **`run` holds PowerShell, not cmd.** Multi-line scripts, `throw` and object
  pipelines behave the way PowerShell behaves.
- **The script travels via `-EncodedCommand`.** Nested quotes, newlines and
  non-ASCII text survive intact, because the encoding sidesteps the three
  parsers a plain command line would pass through.
- **Ports default to 5985 (HTTP) and 5986 (HTTPS).** Picking the wrong one
  produces a timeout that looks exactly like a firewall problem.
- **Certificates are a real decision.** Self-signed certificates are normal in
  private datacenters; `insecureSkipTLSVerify` gets you through, and
  `plan --format json` marks the target `tls-insecure` so it shows up in the
  change ticket instead of the postmortem.

## http: the de facto control plane

Shifting traffic in a GSLB, failing over a cloud region, draining a service mesh, flipping a feature flag — the official interface for all of these is HTTP.

```yaml
targets:
  gslb:
    executor: http
    baseURL: https://gslb.internal/api/v1
    headers:
      Authorization: Bearer ${GSLB_TOKEN}

steps:
  - id: shift-traffic
    phase: switch
    target: gslb
    method: POST
    path: /pools/primary/members
    body: '{"site":"shanghai-b","weight":100}'
    rollback: |
      curl -fsS -X POST -H "Authorization: Bearer ${GSLB_TOKEN}" \
        -d '{"site":"shanghai-b","weight":0}' ${GSLB_BASE_URL}/pools/primary/members
    expect:
      status: 200
      jsonPath:
        "$.status": "ok"
```

An HTTP step's rollback is written as a shell command (usually `curl`) and runs through the `local` executor. That is deliberate: the undo action is rarely the same endpoint with an inverted payload. It might be a different endpoint, a different site, or a read-then-decide sequence.

There is a safety property here worth stating: **on rollback the engine clears the original Method / Path / Body**, so the request that changed production is never replayed.

Boundaries and traps:

- Synchronous requests only. No long polling, no WebSocket.
- No automatic retries. Retrying a switch can switch twice; failing loudly is better.
- `jsonPath` uses dotted paths, with numeric segments for arrays: `$.items.0.status`.

## sql: proving the data layer is actually healthy

"the service is up" and "the data is writable" are different claims. The SQL primitive proves the second one: read `read_only`, check the replication position, compare row counts.

```yaml
targets:
  new-primary-sql:
    executor: sql
    driver: mysql          # or postgres
    dsn: ops:${MYSQL_PASSWORD}@tcp(${NEW_PRIMARY_HOST}:3306)/mysql

steps:
  - id: verify-writable
    phase: verify
    target: new-primary-sql
    run: SELECT @@read_only
    expect:
      equals: "0"
```

Query results are rendered as TSV before assertions run, so `equals`, `contains` and `regex` all work. Multi-row output keeps its line breaks.

Boundaries and traps:

- Only `mysql` and `postgres` drivers. Oracle goes through `ssh` + `sqlplus`, not this primitive.
- One statement per step. No multi-statement transactions.
- Put `${VAR}` in the DSN. Never commit a password.

## local: the escape hatch

Some things can only happen on the machine running the engine: `kubectl`, `aws`, `govc`, an internal release tool.

```yaml
targets:
  kubectl:
    executor: local
    workDir: /opt/drills
    env:
      KUBECONFIG: /etc/kubernetes/admin.conf
```

Draining a Kubernetes node is a complete `local` drill: `kubectl drain` is the switch, `kubectl get pods -o wide` is the verify, `kubectl uncordon` is the rollback.

Boundaries and traps:

- `local` runs with the engine's own privileges. Do not run drills as root; give the drill account a sudoers allowlist.
- Cross-platform: `sh -c` on Linux and macOS, `cmd /C` on Windows.
- This is the primitive most likely to be abused as a dumping ground. Prefer `ssh` when possible: at audit time, "which machine executed this" should be unambiguous.

## manual: admitting that some steps are human

Pulling a cable, calling the NOC, getting the business to confirm orders are flowing — these are not technical actions, but they are part of the drill, and they are frequently the bulk of the RTO.

```yaml
steps:
  - id: confirm-business
    phase: verify
    target: noc
    approval: true
    run: "confirm order success rate is back at baseline, NOC sign-off"
```

Execution pauses and prints the step name, then waits for Enter. `--yes` auto-approves (for CI), and the time spent waiting still counts toward RTO.

## Cloud-native and traditional, one model

The engine does not distinguish environments: one `Drill`, the same `preflight → switch → verify → rollback` phases, the same evidence chain. What differs is only which primitive sits behind a target.

| Environment | Compute / control plane | Traffic | Data and proof |
|---|---|---|---|
| Traditional datacenter | `ssh` to VMs and hosts; `winrm` to Windows; `local` for `govc` and other CLIs | `http` to F5 / GSLB; `dig` via `local` to confirm the answer | `ssh` runs `sqlplus` or a database CLI; the `sql` primitive reads MySQL / PostgreSQL for write and replication proof |
| Cloud-native | `local` + `kubectl` (one `KUBECONFIG` per target) for drain, scale and rollout | `http` to cloud GSLB / DNS / Ingress; `kubectl patch` to switch a Service backend | Managed databases use `sql` for read-side proof too; `expect.prometheus`, ready replicas and PDB are the assertions |

There is no separate cloud-native DSL and no client-go or cloud SDK inside the binary: `kubectl`, `aws` and `curl` are commands, and `local` plus `http` already reach them. If an operation ever needs an SDK, that is the moment to consider a new primitive; until then it is just a new command.

Convergence uses the same step model: `waitFor` makes a preflight or verify step keep checking within a time window, so rollouts, GSLB propagation and replication catch-up need no guessed `sleep`. Example 08 uses it for probes and Pod counts, example 09 for the OPEN state and the MRP process.

Two matching examples: [Kubernetes multi-cluster failover](https://github.com/fadewalk/drrehearsal/blob/main/examples/08-k8s-multi-cluster-failover.yaml) and [Oracle Data Guard switchover](https://github.com/fadewalk/drrehearsal/blob/main/examples/09-oracle-dataguard-switchover.yaml).

## Mapping real systems

| System | Primitives | Key actions |
|---|---|---|
| MySQL primary/replica | `ssh` + `sql` | `systemctl stop mysqld` → `STOP REPLICA; RESET REPLICA ALL; read_only=OFF` → `SELECT @@read_only` |
| Oracle Data Guard | `ssh` + `sql` | `ALTER DATABASE COMMIT TO SWITCHOVER TO STANDBY` (sqlplus) → check `V$DATABASE.OPEN_MODE` |
| PostgreSQL streaming | `ssh` + `sql` | `pg_ctl promote` → `SELECT pg_is_in_recovery()` |
| Redis / Sentinel | `ssh` + `http` | `redis-cli -p 26379 SENTINEL failover mymaster` → `SENTINEL get-master-addr-by-name` |
| Kafka | `ssh` | `kafka-topics --describe` for ISR, `kafka-leader-election` to move leadership |
| RabbitMQ | `http` | management API `/api/queues`, `/api/nodes` |
| F5 GTM / LTM | `http` | iControl REST `POST /mgmt/tm/sys/failover`, or pool member weights |
| LVS / Keepalived | `ssh` | `systemctl stop keepalived`, verify with `ipvsadm -Ln` |
| DNS / GSLB | `http` | change records or weights, verify with `dig` (`local`) |
| VMware vSphere | `http` + `local` | vCenter REST or `govc vm.migrate`, check HA admission control |
| Ceph | `ssh` | `ceph osd set noout` → stop mon/osd → verify with `ceph -s` |
| Kubernetes | `local` + `kubectl` | `kubectl drain` → `kubectl get pods -o wide` → `kubectl uncordon` |
| Object storage / cloud | `http` | bucket policy, routing, health endpoints |
| Storage arrays | `ssh` | vendor CLI (`symcli`, `ontap`), then query array state |
| Windows hosts | `winrm` | run PowerShell directly after `Enable-PSRemoting`: restart services, flip the witness, check replication |
| Datacenter / humans | `manual` | on-site confirmation, sign-off, phone call |

Nothing in this table needs a connector. The differences live in the commands, not in the transport.

## Why no connector ecosystem

Every connector you add must maintain: authentication schemes, API versions, error codes, pagination, rate limits, timeouts, field changes, vendor deprecations. That road ends at "supports 200 systems, each used by exactly one person".

Ansible solved this with 3,000 modules. Terraform solved it with a repository per provider. drrehearsal's bet is: **a core small enough to read, an escape hatch wide enough to hold everything**.

The cost is that you write the commands. That is intentional — the person writing the command knows what is being switched. The person clicking a button may not.

## Credentials and permissions

- Every credential comes from environment expansion. Nothing secret in the document.
- Create a dedicated drill account: can stop services, can change weights, cannot drop databases.
- SSH keys over passwords; the key path supports `~`.
- HTTP tokens go in `headers`, injected via `${VAR}`.
- SQL DSNs are environment variables too.

The blast radius of the drill account is itself part of the DR plan. If the drill account can drop a database, so can a drill.
