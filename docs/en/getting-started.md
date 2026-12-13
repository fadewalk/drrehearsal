# Getting started

Goal: finish your first drill in five minutes, then understand what happened underneath.

## Install

**With Go** (1.24+):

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

All three paths give you the same static binary: no cgo, no external database, no daemon.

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
export NODE=node-3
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

**SSH refuses to connect / host keys**: v0.1 does not verify `known_hosts`. That is a known gap, closed in v0.2. Until then, run inside a trusted network or reach Windows and locked-down hosts through a jump host with the `local` executor.

**Windows targets**: WinRM is not implemented yet. Wrap a script and run it through `local`, or jump through a Linux bastion.

**Do I need an agent?** No. The engine runs wherever you can execute commands and reaches targets over SSH, HTTP or SQL.

**Can a drill damage production?** Yes, which is why there is `plan`, preflight gates, approval on `risk: high`, per-step timeouts and reverse rollback. The real protection is review: the drill lives in Git and travels with the change ticket.
