# 完整走一遍：一次 MySQL 主备切换演练

[快速开始](/getting-started) 只跑了 hello。这一页把一次真正的数据库切换演练从头走到尾：写剧本 → 校验与预演 → 演练 → 失败时怎么回滚 → 把证据交给审计。

用的是仓库里的 [`examples/02-mysql-failover.yaml`](https://github.com/fadewalk/drrehearsal/blob/main/examples/02-mysql-failover.yaml)：一主一从两台 MySQL，目标 RTO 5 分钟、RPO 30 秒。

## 1. 剧本

剧本分三段，读起来就是切换手册本身：

| 阶段 | 步骤 | 做什么 |
|---|---|---|
| preflight | `replication-caught-up`、`old-primary-reachable` | 备库延迟为 0、旧主库当前可管理，否则不开始 |
| switch | `fence-old-primary`、`promote-replica` | 先停旧主库（杜绝脑裂），再把备库提升为可写主库 |
| verify | `verify-writable`、`verify-replica-position`、`verify-business-write` | 新主库 `@@read_only` 为 0、采集复制延迟作为 RPO 证据、业务写入探针成功 |

两个 switch 步骤是 `risk: high` + `approval: true`，没签字不会执行：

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

三条设计不是装饰：

- **先隔离，再提升。** `fence-old-primary` 排在 `promote-replica` 前面，顺序就是防脑裂的机制。
- **断言看业务可观察的事实。** `verify-writable` 读的是 `SELECT @@read_only`，不是"命令没报错"。
- **每个 switch 都写了 `rollback`。** 后面任何一步失败，引擎会按逆序把它们退回去。

## 2. 校验与预演

设好环境变量（剧本里的 `${VAR}` 在解析时展开）：

```bash
export OLD_PRIMARY_HOST=10.0.0.11 NEW_PRIMARY_HOST=10.0.0.12 \
       OPS_SSH_KEY=~/.ssh/id_ed25519 MYSQL_OPS_PASSWORD=...

drrehearsal validate examples/02-mysql-failover.yaml
# ok  mysql-primary-failover  (3 targets, 2 preflight, 5 steps)
```

`plan` 不连接任何目标，把将要发生的事原样列出来：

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

这份输出应该能在评审会上直接念出来。想看图，用 `drrehearsal plan --format mermaid examples/02-mysql-failover.yaml` 导出流程图或时序图，说明见 [YAML 可视化](/visualize)。

## 3. 演练

```bash
drrehearsal run examples/02-mysql-failover.yaml
```

走到两个 `risk: high` 的 switch 步骤时终端会停下来等确认；CI 里用 `--yes`，或者走带外签名票据 `--approval … --trust`（见 [签名与审批](/trust)）。

每一步都会打印一行结果，最后是按阶段汇总的报表。汇总大致长这样（耗时以你的环境为准）：

```text
status    PASSED
RTO       42.6s  (target 5m0s)  [met]
RPO       0s     (target 30s)   [met]
steps     7/7 passed
evidence  ~/.drrehearsal/evidence/<run-id>
```

`RTO` 是从第一个 switch 开始到第一个通过的 verify 之间的墙钟时间；`RPO` 来自 `verify-replica-position` 里 `measure.rpo` 抓到的复制延迟。两者都是量出来的，不是写上去的。

如果切换要等系统自己收敛（滚动发布完成、主从追平、GSLB 生效），把 `waitFor: 2m` 加在 verify 步骤上，见 [剧本规范](/drill-spec#steps)。

## 4. 中途失败会怎样

假设某个 verify 失败：引擎不会往下走，而是从最后执行过的那一步开始**逆序**执行 `rollback`。对这份剧本来说，就是先 `SET GLOBAL read_only=ON`，再 `systemctl start mysqld`。

下面用 `examples/01-hello.yaml` 的一个变体在本机真实跑一次失败（在 verify 里加了一步必然失败的断言），终端输出：

```text
  [verify] 验证新主库可写       running…
  [verify] 验证新主库可写       ✗  18ms  expected output "read_only=0", got "read_only=1"

rollback (reverse)
  [rollback] undo 模拟一次切换动作   running…
  [rollback] undo 模拟一次切换动作   ✓  19ms

status    ROLLED-BACK
steps     3/4 passed
```

回滚步骤同样进入证据链和报告；哪一步失败、退了哪几步、退得成不成功，事后都查得到。

## 5. 证据、报告与导出包

演练结束后，用 `run` 打印的 `<run-id>`（或 `drrehearsal list` 找）：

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

`bundle.zip` 里是给审计的东西：

```text
report.html
report.txt
evidence/*.json        # 每步一条记录：命令、输出、退出码、耗时、前一条哈希
manifest.json
SHA256SUMS
verify.sh              # 解压后 sh verify.sh 即可复验
```

- 想加签名：`drrehearsal sign <run-id>`，再 `drrehearsal verify <run-id> --pub <key.pub>`；导出包会带上签名（见 [证据链](/evidence)）。
- 想对比两次演练：`drrehearsal diff <run-a> <run-b>`，`--fail-on-regression` 可以直接做 CI 门禁（见 [索引与对比](/store)）。
- 想在浏览器里翻：`drrehearsal serve`（见 [控制台与导出](/console)）。

## 6. 下一步

- 把剧本放进 Git，和变更单一起评审——这是比任何工具都重要的防线。
- 在 CI 里装好二进制、跑 `validate` 和 `plan`；真正的 `run` 安排到演练窗口。
- 换一个系统的写法可以抄 [`examples/`](https://github.com/fadewalk/drrehearsal/tree/main/examples)：Kubernetes 双集群、Oracle Data Guard、Windows AD、Prometheus 门禁都有。