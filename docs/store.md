# 运行索引与对比

演练产生两类东西：**证据**（每一步的 JSON 记录，带哈希链）和**索引**（哪次演练、什么时候、结果如何）。证据留在跑演练的那台机器上，索引可以共享。

## 两个存储后端

默认是 SQLite，文件在 `~/.drrehearsal/rehearsal.db`。纯 Go 实现，无 cgo，`go install` 出来的二进制在笔记本、跳板机、构建机上都能直接跑，不需要先准备数据库。

团队需要共享历史时，换成 PostgreSQL：

```bash
export DRREHEARSAL_STORE='postgres://drill:secret@db.internal:5432/drrehearsal?sslmode=require'
drrehearsal run drills/mysql-failover.yaml
```

或者一次性地传：

```bash
drrehearsal --store 'postgres://…/drrehearsal' run drills/mysql-failover.yaml
```

优先级：`--store` > `DRREHEARSAL_STORE` > `--db` > 默认 SQLite 文件。SQLite 路径也可以写成 `sqlite:///path/to/index.db`。

表结构很小，第一次连接时自动创建：

```sql
runs   (id, drill_name, drill_title, status, started_at, finished_at,
        rto_ms, rpo_ms, total, passed, failed, evidence_dir)
steps  (run_id, step_id, phase, target, status, started_at,
        duration_ms, exit_code, error, evidence_path)
```

同样的语句在两种后端上跑：SQLite 用 `?` 占位符，PostgreSQL 连接时自动重写成 `$1, $2`，两条路径不会漂移。

::: warning 证据不跟着索引走
索引里存的是证据目录的**路径**。`run` 在哪台机器上执行，证据就落在哪台机器上。共享索引用来看历史和对比；要核对哈希链，仍然要到那台机器上执行 `drrehearsal verify <run-id>`，或者把证据目录同步过去。
:::

## 对比两次演练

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

判定规则写死在一个地方，不靠感觉：

- 按 `step_id` 配对，不是按顺序。改了步骤顺序不会让整张表错位。
- 时间差超过 **100ms 且超过 10%** 才叫变慢或变快，低于这个量级是跳板机时钟噪声。
- 状态发生变化、步骤新增（尤其是新增的失败步骤）都计入 regression。
- 两个 run 不是同一个 drill 时，会打一行警告，但表照样出——有时候你就是要对比两个相似剧本。

合入流水线做门禁：

```bash
drrehearsal diff "$BASELINE" "$CURRENT" --fail-on-regression
```

有 regression 就以退出码 1 结束。`--format json` 输出结构化结果，字段固定：`a`、`b`、`steps[]`（含 `delta`、`change`）、`regressions`、`rtoDelta`。

::: tip diff 读的是索引，不是证据
只要两次 run 都在同一个索引里，`diff` 就能工作，不需要证据目录在场。这是把它放进 CI 的前提。
:::

## 什么时候该看 diff

单次报告的读者是执行演练的人；diff 的读者是**下一次**执行演练的人。

- 每周/每月固定演练的团队：把上周的 run 当基线，看哪一步在慢慢变慢。
- 切换窗口前：确认这次预演的 RTO 没有比上次差。
- 换版本之后：同一个剧本、同一套环境，只有软件版本变了，diff 会告诉你变化落在哪一步。
