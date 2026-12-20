# Getting started

Goal: finish your first drill in five minutes, then understand what happened underneath.

## Install

**One command (macOS / Linux)**:

```bash
curl -fsSL https://raw.githubusercontent.com/fadewalk/drrehearsal/main/install.sh | sh
```

The script picks the archive for your `uname`, downloads it from GitHub Releases, verifies it against `checksums.txt` and installs `~/.local/bin/drrehearsal` (no sudo). Set `VERSION=v0.5.1` to pin a release or `INSTALL_DIR=/usr/local/bin` to change the directory.

**Docker**:

```bash
docker run --rm ghcr.io/fadewalk/drrehearsal version
docker run --rm -v "$PWD":/work -w /work ghcr.io/fadewalk/drrehearsal validate examples/01-hello.yaml
```

**With Go** (1.26+):

```bash
go install github.com/fadewalk/drrehearsal/cmd/drrehearsal@latest
drrehearsal version
```

**From a release**: grab the archive for your platform from [Releases](https://github.com/fadewalk/drrehearsal/releases), unpack it and put the binary on `PATH`.

```bash
tar -xzf drrehearsal_*_linux_amd64.tar.gz
sudo install -m 0755 drrehearsal /usr/local/bin/
```

**From source**:

```bash
git clone https://github.com/fadewalk/drrehearsal
cd drrehearsal
make build          # produces bin/drrehearsal
make test
```

Every path gives you the same static binary: no cgo, no external database, no daemon.

## First drill: hello

`examples/01-hello.yaml` only uses the `local` executor and never touches a remote host:

```bash
drrehearsal validate examples/01-hello.yaml
drrehearsal plan     examples/01-hello.yaml    # show the plan, execute nothing
drrehearsal run      examples/01-hello.yaml
```

`plan` prints exactly what would happen: every step, target, phase, risk flag and literal command. It never connects to anything, and `run --dry-run` is the same thing.

`run` walks through preflight, switch and verify, then prints:

```text
status    PASSED
RTO       1.0s  (target 10.0s)  [met]
steps     3/3 passed
evidence  ~/.drrehearsal/evidence/20261213-190815-b48d
```

## Second drill: draining a Kubernetes node

`examples/03-k8s-node-drain.yaml` uses the `local` executor to drive `kubectl`, which is how a drill expresses a change inside an orchestrator:

```bash
export KUBECONFIG=~/.kube/config
export TARGET_NODE=node-3
drrehearsal plan examples/03-k8s-node-drain.yaml
drrehearsal run  examples/03-k8s-node-drain.yaml --yes
```

`--yes` skips the human approval gate, which is fine for CI and lab environments. Do not use it for a production exercise.

## Wiring in your own systems

1. **Split the flow into phases**: what must be true before starting (preflight), what actually changes state (switch), what proves it worked (verify).
2. **Pick the smallest primitive**: if one SSH command does it, do not wrap a script; if one HTTP call does it, do not write a program.
3. **Write `expect`**: a step without an assertion only proves a command ran. Add at least `equals`, `contains` or `status` where the output carries meaning.
4. **Give every switch a `rollback`**: it does not have to be perfect, but you must know how to get back. Steps without one are skipped during unwind and reported as such.
5. **Run `plan` three times**: the output should be something you are willing to read out loud in a change review.

A minimal SSH step:

```yaml
targets:
  old-primary:
    executor: ssh
    host: ${OLD_PRIMARY_HOST}
    user: ops
    privateKeyFile: ~/.ssh/id_ed25519

steps:
  - id: fence-old-primary
    name: fence the old primary
    target: old-primary
    phase: switch
    risk: high
    approval: true
    timeout: 30s
    run: systemctl stop mysqld
    rollback: systemctl start mysqld
    # with no expect block, exit code zero is the contract
```

## Running in CI

The exit code is the verdict: zero when every step passed and objectives were met, non-zero on failure, rollback failure or a broken evidence chain. That makes it pipeline-ready:

```yaml
- name: DR drill
  run: |
    drrehearsal run drills/mysql-failover.yaml --yes \
      --evidence-dir "$PWD/evidence" \
      --db "$PWD/runs.db"
- uses: actions/upload-artifact@v4
  if: always()
  with:
    name: drill-evidence
    path: evidence/
```

Point `--evidence-dir` at the workspace so the pipeline collects evidence as a build artifact instead of leaving it in the runner's home directory.

Two checks that fit a scheduled job:

- `drrehearsal status drills/ --fail-on-stale` lists each drill by its last passing run and exits non-zero when one is older than `--max-age` (default 90d) or never passed
- `drrehearsal plan drills/xx.yaml --live` runs only the read-only `preflight` steps to see whether the environment still matches what the drill assumes, without touching `steps`

### The release gate: `drrehearsal policy`

A passing drill says that one run succeeded. Before a release the question is sharper: did a run pass recently, inside the objective, with signed evidence? `policy` turns those questions into rules that can fail a build:

```yaml
# drills/production-gate.yaml
apiVersion: drrehearsal.dev/v1alpha1
kind: Policy
metadata:
  name: production-dr-gate
rules:
  window: 14d               # a passing run must fall inside the window (30d, 2w, 12h …)
  minPassed: 1              # how many passing runs the window needs
  latestMustPass: true      # the most recent run cannot be a failure
  mustMeetObjective: true   # measured RTO ≤ spec.objectives.rto
  maxRTO: 10m               # optional absolute cap independent of the drill
  requireVerify: true       # the passing run must include a passing verify step
  requireSigned: true       # evidence chain signed and self-consistent
  requireGuards: true       # the drill declares at least one guard
```

```yaml
- name: DR readiness gate
  run: drrehearsal policy drills/site-switch.yaml --policy drills/production-gate.yaml --db runs.db
```

Without `--policy` the built-in default applies (passing run in 30 days, latest run clean, RTO inside the objective, a verify step present). Every rule prints one `ok` / `FAIL` line with the number behind it; `--format json` is for other systems, and any failed rule exits non-zero.

### Announcing an unannounced drill (L3): `brief`

`metadata.drillLevel` places a drill on the L1–L4 maturity ladder: `L1` tabletop walkthrough, `L2` announced failover, `L3` unannounced failover, `L4` game day with injected faults. An L3 drill shares only its window beforehand, not the step commands:

```bash
drrehearsal brief drills/site-switch.yaml --window "2026-12-21 02:00-04:00 CST"
```

`brief` reads the drill structure only: owner, level, window, targets, step and approval counts — no commands, paths or URLs. It needs no credentials, so it runs on drills that reference `${VAR}` secrets.

## Where state lives

Everything defaults to `~/.drrehearsal/`:

```text
~/.drrehearsal/
├── drrehearsal.db              # SQLite index: runs / steps
└── evidence/
    └── <run-id>/               # one directory per run
        ├── 000-preflight.json  # one record per step, numbered by execution order
        ├── 001-switch.json
        └── 002-verify.json
```

`--db` and `--evidence-dir` override each independently. Moving machines or CI runners needs no migration: the index can be rebuilt, the evidence directory is the fact.

## Common questions

**SSH refuses to connect / host keys**: host keys are checked against `known_hosts` by default and unknown hosts are refused. Put the host in `knownHostsFile` (default `~/.ssh/known_hosts`), or pin it on the target with `hostKeyFingerprint: SHA256:…`. Lab machines can opt out with `insecureSkipHostKey: true`, and that fact is written into the evidence.

**Windows targets**: use the `winrm` executor (NTLM); see `examples/05-windows-ad-failover.yaml`.

**Do I need an agent?** No. The engine runs wherever you can execute commands and reaches targets over SSH, WinRM, HTTP or SQL.

**Can a drill damage production?** Yes, which is why there is `plan`, preflight gates, approval on `risk: high` with out-of-band signed tickets, per-step timeouts and reverse rollback. The real protection is review: the drill lives in Git and travels with the change ticket.

## Next

Once hello passes, read [A full drill, start to finish](/en/walkthrough): a MySQL failover from the YAML to the audit bundle, with a real rollback output.
