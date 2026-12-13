# rehearsal

**把容灾演练写成代码，产出可以交给审计的证据。**

一个演练就是一个 YAML 文件。终端里一条命令跑完，得到实测 RTO、实测 RPO、失败时的逆序回切，以及每一步命令的哈希链记录。

[English](README.md) · [设计说明](docs/design.md) · [剧本规范](docs/drill-spec.md)

```bash
go install github.com/fadewalk/rehearsal/cmd/rehearsal@latest
rehearsal run examples/01-hello.yaml
```

```
run 20261213-190815-b48d  hello-rehearsal (三分钟跑通第一个演练)
  [preflight] 本机 shell 可用                    ✓  3ms
  [switch] 模拟一次切换动作                      ✓  1s
  [verify] 验证服务已在新端接管                  ✓  4ms
────────────────────────────────────────────────────────────────
status    PASSED
RTO       1.0s  (target 10.0s)  [met]
steps     3/3 passed
evidence  ~/.rehearsal/evidence/20261213-190815-b48d
```

## 为什么做这个

混沌工程回答的是"这个组件挂了会发生什么"。容灾演练回答的是另一个问题：**能不能把生产切到另一个机房，在承诺的时间内，不丢数据，并且拿得出证据。**

开源生态在第一个问题上很成熟——Chaos Mesh、ChaosBlade、LitmusChaos 都做得很好。第二个问题几乎是空白：能力要么在商业灾备产品里（美创 DRCC、IStorM DR、Dell DRA，六位数起步），要么在各个公司自己写的、永远不对外的那套平台里，要么就是一份《切换手册 v3 最终版.docx》。

rehearsal 补的是中间这一层：

- **演练即代码。** YAML 进 Git，和 runbook、Terraform 一起评审。
- **不是故障注入器。** 每一步都是真实变更：隔离、提升、切流、排空、验证。
- **五个传输原语，不是五百个连接器。** `ssh`、`http`、`sql`、`local`、`manual` 基本能摸到机房里所有东西。
- **实测，不是声明。** RTO 是第一次切换动作到第一次验证通过的实际墙钟时间；RPO 来自复制系统，不来自乐观。
- **证据，不是日志。** 每一步一条 JSON 记录：原始命令、完整输出、退出码、耗时，SHA-256 逐条链接。`rehearsal verify` 能查出被改过的记录。

## 一个真实演练

```yaml
apiVersion: rehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: mysql-primary-failover
  title: MySQL 主库故障切换
  owner: dba

spec:
  targets:
    old-primary:
      executor: ssh
      host: ${OLD_PRIMARY_HOST}
      user: ops
      privateKeyFile: ~/.ssh/id_ed25519
    new-primary:
      executor: ssh
      host: ${NEW_PRIMARY_HOST}
      user: ops
      privateKeyFile: ~/.ssh/id_ed25519
    new-primary-sql:
      executor: sql
      driver: mysql
      dsn: ops:${MYSQL_PASSWORD}@tcp(${NEW_PRIMARY_HOST}:3306)/mysql

  objectives:
    rto: 5m
    rpo: 30s

  preflight:
    - id: replication-caught-up
      name: 备库复制延迟在阈值内
      target: new-primary
      run: mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behind_Source/{print $2}'
      expect:
        equals: "0"

  steps:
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
      run: mysql -e "STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;"
      rollback: mysql -e "SET GLOBAL read_only=ON;"

    - id: verify-writable
      name: 新主库可写
      target: new-primary-sql
      phase: verify
      run: SELECT @@read_only
      expect:
        equals: "0"
```

```bash
rehearsal plan drills/mysql-failover.yaml   # 只出计划，不碰环境
rehearsal run  drills/mysql-failover.yaml   # 逐道闸门执行
rehearsal report <run-id> --html out.html   # 单文件报告，可直接附工单
rehearsal verify <run-id>                   # 重算证据链，查篡改
```

更多示例：[最小演练](examples/01-hello.yaml)、[MySQL 主从切换](examples/02-mysql-failover.yaml)、[K8s 节点排空](examples/03-k8s-node-drain.yaml)、[双机房切换](examples/04-site-switch.yaml)。

## 接入模型

| 原语 | 覆盖 |
|---|---|
| `ssh` | Linux/Unix 主机，以及主机上的一切：数据库 CLI、中间件控制台、存储厂商 CLI、自定义脚本 |
| `http` | 云平台 API、GSLB/DNS、K8s Ingress、服务网格、业务健康检查、Webhook |
| `sql` | 数据层验证：新主库是否可写、复制位点是否追平、两边行数是否一致 |
| `local` | 逃生舱：`kubectl`、`aws`、`govc`、任何二进制、任何脚本 |
| `manual` | 人工闸门：机房现场操作、NOC 确认、变更审批 |

没有 Oracle 连接器，没有 F5 连接器，没有 VMware 连接器——这正是设计。Oracle Data Guard 切换是 `ssh` + `sql`；F5 切换是 `http`；Ceph 降级是 `ssh`。一个产品一个连接器，是这类项目死掉的典型方式。

Windows（WinRM）是目前明确的缺口，在路线图上。

## 和其他工具的关系

| | rehearsal | Chaos Mesh / ChaosBlade / Litmus | 商业灾备（DRCC、IStorM、Dell DRA） |
|---|---|---|---|
| 回答的问题 | 能不能切、切完能不能证明 | 某个组件挂了会发生什么 | 能不能切，带厂商支持 |
| 核心动作 | 真实切换变更 | 故障注入 | 复制 + 切换 |
| 环境覆盖 | VM、数据库、存储、网络、K8s、现场 | 以 Kubernetes 为主 | 厂商自己的复制栈 |
| 证据 | 哈希链、自包含 | 实验结论 | 审计报告，绑定厂商 |
| 成本 | 免费 | 免费 | 六位数起 |

它们是组合关系：用混沌工具找薄弱点，用 rehearsal 练恢复、留证据。

## 命令

```
rehearsal validate <drill.yaml>          校验剧本
rehearsal plan <drill.yaml>              只输出计划
rehearsal run <drill.yaml> [--yes]       执行
rehearsal list [--limit N]               最近的执行记录
rehearsal report <run-id> [--html path]  终端报告或单文件 HTML
rehearsal verify <run-id>                重算证据链
rehearsal executors                      列出传输原语
rehearsal version                        版本号
```

状态默认落在 `~/.rehearsal/`：`rehearsal.db`（纯 Go SQLite）存执行索引，`evidence/<run-id>/` 存证据。可用 `--db` 和 `--evidence-dir` 覆盖。

## 安全模型

- preflight 闸门不过，什么都不碰
- 每步超时，默认 5 分钟
- 高风险步骤默认要求确认，提示里带步骤名
- 失败只回切"真正尝试过"的步骤
- 回切不问审批、用独立 context，Ctrl-C 中断后仍能恢复
- `plan` 和 `--dry-run` 绝不触碰目标

它不猜。没写 `rollback` 的步骤在回切时跳过并如实报告；测不到 RPO 就写 `not measured`。

## 状态

v0.1，可用。文档格式 `rehearsal.dev/v1alpha1`，alpha 线内保证向后兼容。

路线图：`known_hosts` 校验、WinRM、验证步骤并行、PostgreSQL 存储、多次演练对比、Prometheus 指标断言、签名、多人审批记录、只读 Web 控制台。

## 构建

```bash
make build     # bin/rehearsal
make test      # 单元测试
make lint      # go vet
```

需要 Go 1.24+。无 cgo，无外部服务，不需要装数据库。

## 许可证

Apache-2.0.
