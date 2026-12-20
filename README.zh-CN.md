<p align="center">
  <img src="docs/public/logo.svg" width="84" alt="drrehearsal">
</p>

<h1 align="center">drrehearsal</h1>

<p align="center"><b>容灾演练即代码，产出可审计的证据。</b></p>

一场演练就是一个 YAML 文件。在终端或 CI 里跑一次，得到实测的 RTO、实测的 RPO、失败时的逆序回滚，以及一份逐条哈希链接的、记录每条真实执行命令的证据链。

[![ci](https://github.com/fadewalk/drrehearsal/actions/workflows/ci.yml/badge.svg)](https://github.com/fadewalk/drrehearsal/actions/workflows/ci.yml)
[![release](https://img.shields.io/github/v/release/fadewalk/drrehearsal)](https://github.com/fadewalk/drrehearsal/releases)
[![license](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)
[![go](https://img.shields.io/badge/go-1.26%2B-00ADD8.svg)](go.mod)

[English](README.md) · [项目文档](https://fadewalk.github.io/drrehearsal/) · [设计取舍](docs/design.md) · [剧本规范](docs/drill-spec.md)

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/public/architecture-zh-dark.svg">
  <img alt="drrehearsal 架构：剧本层、引擎层、六个传输原语、目标系统" src="docs/public/architecture-zh-light.svg">
</picture>

```bash
curl -fsSL https://raw.githubusercontent.com/fadewalk/drrehearsal/main/install.sh | sh   # macOS / Linux，自动校验 checksum
drrehearsal run examples/01-hello.yaml
```

Go 用户：`go install github.com/fadewalk/drrehearsal/cmd/drrehearsal@latest`；容器：`docker run --rm ghcr.io/fadewalk/drrehearsal version`。

```text
run       20261213-190815-b48d
drill     hello-drill (三分钟跑通第一个演练)
status    PASSED
RTO       1.0s  (target 10.0s)  [met]
steps     3/3 passed
evidence  ~/.drrehearsal/evidence/20261213-190815-b48d
```

## 为什么做这个

混沌工程回答的是**某个组件坏掉时，系统会怎样**。容灾演练回答的是另一个问题：**我们能不能在承诺时间内把生产切到另一端，不丢数据，并且向审计证明做过？**

开源生态把第一个问题做得很好——Chaos Mesh、ChaosBlade、LitmusChaos 都很成熟；对第二个问题几乎空白。那一层长期存在于商业灾备产品、从不外流的内部平台，以及标题为"切换手册 v3 最终版"的 Word 文档里。

drrehearsal 补的就是这一层：

- **演练即代码。** 版本化的 YAML 文档，像任何一次变更一样评审。
- **不是故障注入器。** 每一步都是真实变更：隔离、提升、切流量、排水、验证。
- **六个传输原语，不是五百个连接器。** `ssh`、`winrm`、`http`、`sql`、`local`、`manual` 足以触达数据中心里几乎一切。
- **量出来的，不是写出来的。** RTO 是第一个 switch 开始到第一个 verify 通过的墙钟时间；RPO 从复制系统读数，不靠乐观。
- **有边界，不靠英雄主义。** 只有显式标了幂等的步骤才能重试，只有断言才能并行，两者都有上限。工具拒绝不安全的捷径，而不是相信作者。
- **证据，不是日志。** 每步一条 JSON，记录原样命令、输出、退出码与耗时，用 SHA-256 逐条链接。`drrehearsal verify` 能发现被改过的记录。
- **监控系统也是断言来源。** `expect.prometheus` 直接向 Prometheus 要一个数并判定，"三个副本都活着"不必再写 shell 一行流。
- **两次演练可以对比。** 笔记本上一个 SQLite 文件，团队用 PostgreSQL。`drrehearsal diff` 按步骤配对，指出是哪一步变慢了。
- **签名，而不只是哈希链。** 哈希链看不见自己被截断。对"记录数 + 链头"的 Ed25519 签名补上这一刀，`openssl` 不装本工具也能验。
- **该两个人签字的时候就两个人。** `requiredApprovals: 2` 让高风险步骤等到两个不同的人签字才执行，名字和时间进证据，不只留在终端回滚区。
- **控制台和导出包。** `serve` 是给没跑演练的人看的只读控制台：`viewer` 看运行、报告、对比，`auditor` 额外看链校验与原始证据，每个请求进审计日志；`export` 打出一个 zip，带报告、原始记录、清单、校验和与 `verify.sh`。
- **改之前先问系统。** `spec.guards` 是每个 `switch` 步之前执行的只读不变式探针：如果"至少一个站点还在服务"不再成立，下一步切换被拒绝、已完成的步骤回滚；`--override-guard` 允许显式放行，并把覆盖写进证据。
- **别的工具也读得懂的证明。** `export --format in-toto` 产出 in-toto Statement v1（subject 是证据链头哈希），带 `--key` 时套 DSSE 签名信封；`verify-attestation` 不依赖本工具即可校验。
- **节奏，不是一年一度。** RTO 拆成 `prepare / authorize / switch / verify` 四段，可对单段设目标；`metadata.confidence` 与 `metadata.assumptions` 随运行落盘；`status` 列出该复测的剧本；`plan --live` 只跑只读 preflight 查漂移；`report --framework dora|fca|nist-csf` 把一次运行映射到对应的合规要求。
- **门禁，不是一份报告。** `drrehearsal policy` 按策略给最近的演练历史打分——窗口内有通过记录、最近一次通过、RTO 在目标内、有 verify 步骤、证据签名且通过校验、剧本声明 guard——不满足就退出非 0，直接卡住上线。
- **有梯度的真实感。** `metadata.drillLevel` 标出 L1–L4 阶梯；`drrehearsal brief` 为不预告（L3）演练打印可分享通告，只给窗口与范围、不给命令；guard 可以只写一条 Prometheus 断言（`expect.prometheus`），错误率超标就拒绝切流。

## 一个真实的演练

```yaml
apiVersion: drrehearsal.dev/v1alpha1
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
drrehearsal plan   drills/mysql-failover.yaml   # 将要发生什么，不碰任何东西
drrehearsal run    drills/mysql-failover.yaml   # 真的执行，一道道闸门过
drrehearsal report <run-id> --html out.html     # 能直接附进工单的单文件报告
drrehearsal verify <run-id>                     # 重算证据链
```

更多示例：[hello](examples/01-hello.yaml)、[MySQL 切换](examples/02-mysql-failover.yaml)、[Kubernetes 排水](examples/03-k8s-node-drain.yaml)、[站点切换](examples/04-site-switch.yaml)、[Windows AD 切换](examples/05-windows-ad-failover.yaml)、[监控断言切换](examples/06-prometheus-gated.yaml)、[双人复核](examples/07-two-person-approval.yaml)、[Kubernetes 双集群切换](examples/08-k8s-multi-cluster-failover.yaml)、[Oracle Data Guard 切换](examples/09-oracle-dataguard-switchover.yaml)。

## 接入模型

| 传输 | 触达什么 |
|---|---|
| `ssh` | Linux/Unix 主机，以及主机上的一切数据库 CLI、中间件控制台、存储厂商 CLI 和脚本 |
| `winrm` | Windows 主机，那边只有 PowerShell：域控、SQL Server 见证、IIS、文件服务 |
| `http` | 云 API、GSLB/DNS、Kubernetes Ingress、服务网格、业务健康检查、Webhook |
| `sql` | 数据层证明：可写性、复制位点、行数一致性 |
| `local` | 逃生舱：`kubectl`、`aws`、`govc`、任何二进制、任何脚本 |
| `manual` | 人工闸门：控制台操作、NOC 签字、变更审批 |

没有 Oracle 连接器、没有 F5 连接器、没有 VMware 连接器，这正是重点。Oracle Data Guard 切换是 `ssh` + `sql`，F5 切换是 `http`，Ceph 降级是 `ssh`。为每个产品加连接器，就是这类项目死掉的方式。

Windows 主机走 `winrm`，`run` 里直接写 PowerShell。`ssh` 的主机密钥默认校验：不认识的主机直接拒绝，不做"首次连接先信一下"。

十五种真实系统怎么映射到六个原语，见[接入矩阵](https://fadewalk.github.io/drrehearsal/transports)。

## 和相邻工具的关系

| | drrehearsal | Chaos Mesh / ChaosBlade / Litmus | 商业灾备（DRCC、IStorM、Dell DRA） |
|---|---|---|---|
| 主要问题 | 能不能切、切完怎么证明 | 某个组件坏了会怎样 | 能不能切，带厂商支持 |
| 核心动作 | 真实的切换变更 | 故障注入 | 复制 + 切换 |
| 覆盖环境 | VM、DB、存储、网络、K8s、人工 | 以 Kubernetes 为主 | 厂商的复制栈 |
| 证据 | 哈希链、自包含 | 实验结论 | 审计报告，厂商锁定 |
| 成本 | 免费 | 免费 | 六位数起 |

它们不冲突：用混沌工具找薄弱点，用 drrehearsal 练恢复并把证据归档。

## 安装

macOS / Linux 一条命令——自动选平台包、核对 `checksums.txt`、装到 `~/.local/bin`：

```bash
curl -fsSL https://raw.githubusercontent.com/fadewalk/drrehearsal/main/install.sh | sh
```

容器：`docker run --rm ghcr.io/fadewalk/drrehearsal version`（`ghcr.io/fadewalk/drrehearsal`）。也可以手动下压缩包：

| 平台 | amd64 | arm64 |
|---|---|---|
| Linux | `drrehearsal_*_linux_amd64.tar.gz` | `drrehearsal_*_linux_arm64.tar.gz` |
| macOS | `drrehearsal_*_darwin_amd64.tar.gz` | `drrehearsal_*_darwin_arm64.tar.gz` |
| Windows | `drrehearsal_*_windows_amd64.zip` | `drrehearsal_*_windows_arm64.zip` |

每个 release 附带 `checksums.txt`。也可以 `go install github.com/fadewalk/drrehearsal/cmd/drrehearsal@latest`，或从源码 `make build`。无 cgo、无外部服务、不用先建数据库。

## 命令

```text
drrehearsal validate <drill.yaml>          校验文档
drrehearsal plan <drill.yaml>              展示计划，不碰目标
drrehearsal plan <drill.yaml> --format mermaid      流程图：阶段、风险、失败路径
drrehearsal plan <drill.yaml> --format mermaid-seq  顺序图：碰了哪些系统、各几次
drrehearsal plan <drill.yaml> --live       只跑只读 preflight 步骤（查环境漂移）
drrehearsal run <drill.yaml> [--yes]       执行
drrehearsal run <drill.yaml> --approval alice.json --approval bob.json --trust approvers.txt   带外签字闸门
drrehearsal run <drill.yaml> --override-guard id   带失败的 guard 继续（写入证据）
drrehearsal list [--limit N]               最近的运行
drrehearsal status drills/ [--max-age 90d] [--fail-on-stale]   每个剧本上次通过的记录
drrehearsal policy <drill.yaml> [--policy 文件] [--format json]   按上线门禁策略判定最近的演练历史
drrehearsal brief <drill.yaml> [--window "…"]   不含步骤命令的 L3 惊喜演练通告
drrehearsal report <run-id> [--html path]  终端摘要或单文件 HTML
drrehearsal report <run-id> --framework dora|fca|nist-csf      要求到证据的合规映射
drrehearsal verify <run-id> [--pub key.pub]  重算证据链；校验签名
drrehearsal diff <run-a> <run-b> [--fail-on-regression]  对比两次演练
drrehearsal keygen                         生成 Ed25519 签名密钥
drrehearsal sign <run-id> [--signer 名字]  给链头盖章
drrehearsal approve request <drill> --step id          为一个闸门开票据
drrehearsal approve sign <ticket> --key k --name alice 在自己的机器上签名
drrehearsal approve verify --drill f --trust approvers.txt <文件…>   跑之前先验
drrehearsal export <run-id> [--out 路径]   打成一个可审计的 zip（带 verify.sh）
drrehearsal export <run-id> --format in-toto [--key k]   in-toto Statement v1（可选 DSSE 信封）
drrehearsal verify-attestation <文件> [--pub key.pub]    校验证明的签名
drrehearsal serve [--addr host:port] [--tokens-file 路径] [--audit 路径]   只读控制台
drrehearsal executors                      列出传输原语
drrehearsal version                        版本
```

状态默认在 `~/.drrehearsal/`：`drrehearsal.db`（SQLite，纯 Go）存运行索引，`evidence/<run-id>/` 存记录。可用 `--db` 和 `--evidence-dir` 覆盖；要让团队共享历史，把 `--store` 或 `DRREHEARSAL_STORE` 指向 PostgreSQL。见[索引与对比](https://fadewalk.github.io/drrehearsal/store)。

## 安全模型

- preflight 闸门在任何变更发生前中止
- 每步超时（默认 5 分钟）
- 高风险步骤有审批闸门，提示里显示步骤名；`requiredApprovals` 要的是不同的人，终端敲名字或带外签名都行
- 带外签名按「姓名 + 公钥指纹」的信任清单校验，没登记过的钥匙在开跑前就被拒绝
- 控制台出了回环地址就必须带令牌；viewer 与 auditor 是两个角色，每个请求都进审计日志
- 只回滚实际尝试过的步骤，逆序执行
- 回滚不问审批、用独立 context，取消中的演练也能恢复
- HTTP 步骤回滚绝不重放原请求
- `plan` 和 `--dry-run` 从不接触目标

它不猜。没有 `rollback` 的步骤在回滚时会被跳过并报告；测不到 RPO，报告就写 `not measured`。

## 文档

完整文档，中英双语：**<https://fadewalk.github.io/drrehearsal/>**

- [快速开始](https://fadewalk.github.io/drrehearsal/getting-started)
- [架构](https://fadewalk.github.io/drrehearsal/architecture)
- [接入矩阵](https://fadewalk.github.io/drrehearsal/transports)
- [证据链](https://fadewalk.github.io/drrehearsal/evidence)
- [索引与对比](https://fadewalk.github.io/drrehearsal/store)
- [签名与审批](https://fadewalk.github.io/drrehearsal/trust)
- [控制台与导出](https://fadewalk.github.io/drrehearsal/console)
- [剧本规范](docs/drill-spec.md)
- [设计取舍](docs/design.md)
- [路线图与对比](https://fadewalk.github.io/drrehearsal/roadmap)

## 状态

v0.7，可用。文档格式是 `drrehearsal.dev/v1alpha1`，在 alpha 线内保持向后兼容。

v0.7 加的是门禁、成熟度分级与可观测性：`drrehearsal policy` 按上线策略判定最近的演练历史（窗口、最近一次结果、RTO 目标、verify 步骤、签名、guard），不满足就退出非 0；`metadata.drillLevel` 把剧本放到 L1–L4 阶梯；`drrehearsal brief` 打印只含窗口与范围、不含命令的 L3 通告；guard 可以只写一条 `expect.prometheus` 断言。仍然不做：keyless 签名（Sigstore/cosign）加透明日志、OIDC/OTP 审批服务和固定版式 PDF 包，都放到 v0.8 真做，不在这里糊一个假的。

## 构建

```bash
make build     # bin/drrehearsal
make test      # 单元测试
make lint      # go vet
make docs      # 构建文档站点（需要 Node 20+）
```

## 许可证

Apache-2.0。
