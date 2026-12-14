# Run index and comparison

A drill produces two different things: **evidence** (one JSON record per step, hash-chained) and an **index** (which run, when, with what outcome). Evidence stays on the machine that ran the drill; the index can be shared.

## Two backends

The default is SQLite, at `~/.drrehearsal/rehearsal.db`. Pure Go, no cgo: a `go install` binary works on a laptop, a jump host and a build agent with no database to provision.

When a team needs shared history, point it at PostgreSQL:

```bash
export DRREHEARSAL_STORE='postgres://drill:secret@db.internal:5432/drrehearsal?sslmode=require'
drrehearsal run drills/mysql-failover.yaml
```

Or pass it once:

```bash
drrehearsal --store 'postgres://…/drrehearsal' run drills/mysql-failover.yaml
```

Precedence: `--store` > `DRREHEARSAL_STORE` > `--db` > the default SQLite file. A SQLite path may also be written as `sqlite:///path/to/index.db`.

The schema is small and is created on first connection:

```sql
runs   (id, drill_name, drill_title, status, started_at, finished_at,
        rto_ms, rpo_ms, total, passed, failed, evidence_dir)
steps  (run_id, step_id, phase, target, status, started_at,
        duration_ms, exit_code, error, evidence_path)
```

The same statements run on both backends: SQLite uses `?` placeholders, and the PostgreSQL path rebinds them to `$1, $2` at call time, so the two cannot drift apart.

::: warning Evidence does not travel with the index
The index stores the **path** of the evidence directory. Wherever `run` executed, that is where the evidence lives. A shared index is for history and comparison; to re-check the hash chain you still run `drrehearsal verify <run-id>` on that machine, or sync the directory over.
:::

## Comparing two runs

```bash
drrehearsal diff 20261214-140135-ae23 20261214-140136-de7f
```

```
A  20261214-140135-ae23  passed  2026-12-14 14:01  RTO 1.1s
B  20261214-140136-de7f  passed  2026-12-14 14:01  RTO 1.1s  (0s)

STEP                       PHASE      A         B         TIME A   TIME B   CHANGE
switch-primary             switch     passed    passed    31s      62s      slower
verify-serving             verify     passed    passed    39ms     29ms
```

The rules are written down once, not felt:

- **Steps pair by `step_id`, not by position.** Reordering the drill does not
  misalign the table.
- **A duration change must exceed 100ms and 10%** to be called slower or faster.
  Below that, the jump host's clock is the louder signal.
- **A status flip, or a newly added step (especially a failing one), counts as
  a regression.**
- Two runs of different drills produce a warning line but still a table. Sometimes
  comparing two sibling scripts is exactly what you want.

As a pipeline gate:

```bash
drrehearsal diff "$BASELINE" "$CURRENT" --fail-on-regression
```

Exit status 1 when anything regressed. `--format json` emits stable keys: `a`, `b`, `steps[]` (with `delta` and `change`), `regressions`, `rtoDelta`.

::: tip diff reads the index, not the evidence
As long as both runs are in the same index, `diff` works without the evidence directories. That is what makes it usable in CI.
:::

## When diff earns its keep

A single report is read by the person who ran the drill. A diff is read by the person who runs it **next**.

- Teams drilling weekly or monthly: use last week's run as the baseline and watch a step drift.
- Before a switch window: confirm this rehearsal's RTO is not worse than last time.
- After a version bump: same drill, same environment, only the software changed — the diff says which step absorbed it.
