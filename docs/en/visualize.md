# YAML as a diagram

A drill document is written for the engine first and for the reviewer second. Nobody on a change board wants to read YAML line by line. They want three answers: which systems get touched, in what order, and what happens when it fails.

All three can be generated from the same AST, so the picture cannot drift from the document.

## Two commands

```bash
drrehearsal plan drills/mysql-failover.yaml                     # text plan
drrehearsal plan drills/mysql-failover.yaml --format mermaid     # flowchart
drrehearsal plan drills/mysql-failover.yaml --format mermaid-seq # sequence diagram
```

The output is plain Mermaid text. GitHub, GitLab, Lark docs and Obsidian render it natively, with no plugin and no image host. Paste it into a pull request or a change ticket and the reviewer sees it immediately.

## Flowchart: what this drill would do

<img src="/screenshots/plan-flow.png" alt="Flowchart of the MySQL primary failover drill" width="560">

Four kinds of information share one picture:

- **Phase blocks**: preflight (grey), switch (orange), verify (blue), so inspection and real change never look alike
- **Metadata on every node**: target and transport (`old-primary (ssh)`), risk level, approval requirement, the assertion, whether it measures RPO
- **Two terminal states**: green PASSED, red ROLLED BACK
- **Failure paths as dashed edges**: any preflight failure aborts before production is touched; only a switch or verify failure unwinds what already ran

That last point is the core semantic of the tool and the thing a reviewer must see. **A gate failure and a change failure are different outcomes.** In YAML they differ by one level of indentation under `preflight:`. In the diagram they must be impossible to confuse.

## Sequence diagram: who gets touched, how often

<img src="/screenshots/plan-sequence.png" alt="Sequence diagram of the MySQL primary failover drill">

The sequence view answers a different question: which systems are involved, and how many times each one is called within a phase.

This is what change review actually asks. On the diagram `old-primary` shows up twice (one check, one fence) and `new-primary-sql` three times (three assertions), so the blast radius is visible at a glance. Assertions sit on the return arrows, no cross-referencing needed.

## The picture is never rosier than the run

Both renderers and the engine consume the same `spec.Drill`. A step that is not in the document does not appear in the diagram. A step with an empty `rollback` gets the note "steps without rollback are skipped".

The constraint is deliberate. A diagram that looks better than the actual run is a form of lying, so the renderer does not infer, does not invent steps, and does not soften the failure path.

## What it does not replace

- Not `validate`: a diagram implies nothing about document validity. Syntax and reference checks stay in `validate`.
- Not the text plan: the text carries full commands and timeouts. The diagram carries summaries.
- Not the drill itself: the diagram proves intent. Only the evidence chain proves it happened.

## On letting a model write the drill

Diagrams are a shared intermediate language between people and models. Letting a model emit YAML directly is risky, because one wrong command is a production incident. The loop that works:

1. The model reads the system inventory and drafts something `plan --format mermaid` can render.
2. A human reads the diagram and checks blast radius and ordering.
3. `validate` catches structural errors, `plan` catches missing environment variables.
4. The real gate is preflight plus approval, not the model's confidence.

The diagram's first reader is a person. The model is the second.
