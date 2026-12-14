# 设计取舍

这篇文档解释 drrehearsal 为什么长这样、借了什么、以及刻意不做什么。

## 没人开源的那一层

容灾演练不是混沌实验。它们共享词汇，其余什么都不共享。

混沌实验问：**这个组件坏掉时，我的系统会怎样？** 它注入故障然后观察，有价值的产出是一次发现。

容灾演练问：**我们能不能真的把生产挪到另一端，在承诺的时间内，不丢数据，并且向审计证明？** 有价值的产出是一份已完成的变更记录。

第二个问题是银行、支付、政务系统每年都被要求回答的。也是开源生态几乎没有碰的。Chaos Mesh、ChaosBlade、LitmusChaos 把第一个问题做得很好，对第二个没有概念；回答第二个的是商业产品（美创 DRCC、IStorM DR、Dell DRA），六位数起，且默认你买了它的复制栈。

所以缺口不是"又一个故障注入器"，而是 Word 里的 runbook 和凌晨两点有人照着敲命令之间的那一层：

- 到底执行什么，按什么顺序，对哪台机器
- 谁批准了
- 恢复实际花了多久
- 凭什么说业务真的好了
- 第 4 步失败时怎么退回去

这一层很小、很无聊、而且缺失。

## 连接器陷阱

最直觉的设计是一个系统一个连接器：Oracle、MySQL、PostgreSQL、Redis、Kafka、RabbitMQ、Nginx、F5、LVS、VMware、Ceph、AWS、Azure、阿里云、Kubernetes、DNS、对象存储……这个列表没有尽头。我见过的每一个内部演练平台都是这样变成不可维护的怪物的，也是它们大多没能离开建设它的那家公司的原因。

让小工具成立的关键洞察是：**数据中心里几乎每个系统，都能通过五种传输方式之一触达。**

| 传输 | 覆盖 |
|---|---|
| `ssh` | Linux / Unix 主机，以及主机上的一切数据库 CLI、中间件脚本、存储厂商 CLI、自研工具 |
| `winrm` | Windows 主机，只有 PowerShell 的那半边：域控、SQL Server 见证、IIS、文件服务 |
| `http` | 云 API、GSLB / DNS、Kubernetes Ingress、服务网格、特性开关、业务健康检查、Webhook |
| `sql` | 数据层证明：新主可写吗、备库追平了吗、行数对得上吗 |
| `local` | 逃生舱：任何 CLI、任何 `kubectl`、任何厂商二进制、任何脚本 |
| `manual` | 只有人能确认的事：机房控制台、NOC 电话、业务签字 |

Windows 走 `winrm`，这是第六个原语：`run` 里写 PowerShell，脚本以 `-EncodedCommand` 送过去，绕开 cmd.exe / WinRM / PowerShell 三层解析。

其余都是组合。F5 切换是 `http`；Oracle Data Guard switchover 是 `ssh` + `sql`；Ceph 降级是 `ssh`；VMware HA 准入控制是 `http` 打 vCenter；Kubernetes 排水是 `local` + `kubectl`。工具从来不需要知道 F5 是什么。

这是 Ansible 用模块、Terraform 用 provider 下过的同一个注，只是不要那个生态：小核心、宽逃生舱、不铺连接器。

## 三层，一个方向

```text
剧本（YAML，在 Git 里）
        │
        ▼
   引擎            顺序、超时、审批、回滚、RTO/RPO
        │
        ▼
   传输原语        ssh | http | sql | local | manual
        │
        ▼
   你的系统        VM、数据库、GSLB、存储、K8s、控制台
```

文档是契约，引擎是通用的，传输层是哑的。

一个 step 声明意图，从不声明某个产品的实现：

```yaml
- id: promote-replica
  phase: switch
  target: new-primary
  risk: high
  approval: true
  run: mysql -e "STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;"
  rollback: mysql -e "SET GLOBAL read_only=ON;"
```

这里没有一个字说"RHEL 8 上的 MySQL 8.0 用 systemd"。它只说执行什么，target 说在哪里。命令要变，文档变，引擎不变。

## 阶段是核心抽象

大多数演练工具把一次运行建模成"一串步骤"。这太弱，因为步骤的含义不同，失败语义也不同。

| 阶段 | 含义 | 失败时 |
|---|---|---|
| `preflight` | 闸门：能不能开始 | 中止。什么都没改，没有可撤销的 |
| `switch` | 改变世界状态 | 停止并回滚所有已尝试的步骤 |
| `verify` | 证明变更达成了目标 | 停止并回滚。切了但证明不了，不算成功 |
| `rollback` | 撤销，从 step 的 `rollback` 字段自动生成 | 大声报告，绝不静默继续 |

`switch` 和 `verify` 的区别就是全部要点。只跑命令的演练度量的是努力，带验证的演练度量的是结果。

preflight 单独存在，原因每个 SRE 都被咬过至少一次：用延迟中的备库做切换，演练会变成事故。一个拒绝开始的闸门，比一个能回滚的引擎更值钱。

## RTO 和 RPO：量出来，不是写出来

每份容灾方案里都有数字，几乎没有一个是量出来的。

**RTO** 在这里是墙钟时间：从第一个 `switch` 开始，到第一个通过的 `verify` 结束。这才是运维实际承诺的东西——业务中断了多久，包括中间那通电话。不是命令耗时的累加，那个数字总是漂亮得可疑。

**RPO** 不能从时间推导。它取决于复制技术：GTID 位点、SCN、存储快照序号、Kafka offset。所以文档声明的不是"RPO 是多少"，而是"去哪里读"：

```yaml
- id: record-rpo
  phase: verify
  run: mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behind_Source/{print $2}'
  measure:
    rpo: "^(\d+)$"
```

引擎提取数字、和目标比较、把两者都放进报告。测不到就写 `not measured`，不假装。诚实的空白好过舒服的谎言。

## 证据，不是日志

SRE 书里 8.6 节说事故响应是一场排练。对演练来说，推论更冷酷：**没留下证据的演练，不算发生过。**

日志是给调试的，证据是给不信任你的人的。区别是结构和抗篡改：

- 每步一条 JSON：原样命令、原样输出、退出码、开始时间、耗时、target、executor、risk
- 记录之间用 SHA-256 链接
- `drrehearsal verify <run>` 重算整条链，报出第一条断链
- HTML 报告是单文件、零外部资源，可以邮件、归档、附在变更单里七年

这借自供应链工具（in-toto、sigstore）和审计人员真正会问的问题：不是"成功了吗"，而是"证明这是当时发生的事的记录"。

密码学签名是显而易见的下一步，v0.1 刻意不做。哈希链能发现误改和随手篡改，但不能证明谁跑的。签名需要密钥管理，而"密钥放哪"这个决定不该在赶工时做。

## 安全模型

一场演练是一次名字很好听的生产变更。引擎假设它一定会出错：

1. **preflight 闸门**在坏前提下拒绝开始。
2. **每步超时**默认 5 分钟，卡住的 SSH 会话不能把演练冻住。
3. **审批闸门**加在 `approval: true` 且风险非低的步骤上，提示里是步骤名，不是泛泛的"确定吗"。
4. **逆序回滚**，用每个 step 自己的 `rollback` 命令，从最新往回。
5. **回滚不看审批**。恢复现场不应该等人点确认，而且用独立 context，取消中的演练也能恢复。
6. **Ctrl-C** 停止演练并走同一条回滚路径。
7. **`plan`** 展示每一步、目标、风险标记和命令，不碰任何东西；`run --dry-run` 等价。

引擎刻意**不做的**是猜。step 没有 `rollback`，回滚就跳过并说明；RPO 测不到，报告如实写。沉默的假设是演练变成事故的方式。

## 为什么是 Go，为什么 v0.1 没有 React

**Go** 因为产物是一个静态二进制，要能跑在笔记本、跳板机、没有包管理器的堡垒机、CI runner 上。交叉编译、无运行时依赖、成熟的 SSH / Kubernetes / 数据库生态，让它成为唯一无聊的选择。

**SQLite（纯 Go，无 cgo）** 因为第一次运行的体验决定项目生死。`go install` 必须直接得到一个能用的二进制，不应该要求先建库。存储只有两张表和一个小接口，团队需要共享历史时换成 PostgreSQL 的边界留在 `internal/store`。

**YAML** 因为演练应该和 runbook、Terraform 一起进 Git。评审、blame、pull request 就是工作流；一个拥有定义权的 UI 会破坏它。

**v0.1 不做 React**。Web 控制台是最容易花掉六个月然后什么都没交付的方式。第一个版本要能在终端里五分钟用起来。HTML 报告覆盖了"给我老板看"这个场景，零构建、零 JavaScript、零部署。等真的有多人需要一起浏览历史时，Web UI 才成立——不是在那之前。

## 借了什么，从哪借的

| 来源 | 借来的想法 |
|---|---|
| ChaosBlade | target + action + scope 模型；用少量原语覆盖巨大场景矩阵 |
| Ansible | inventory 式 target、无 Agent、一种传输一个模块 |
| Terraform | `plan` 先于 `apply`；声明式文档作为唯一真相 |
| Kubernetes | 阶段与 reconcile，状态与 spec 分开报告 |
| Google SRE（DiRT、Wheel of Misfortune） | 演练是组织行为，不是技术行为；度量响应，不是脚本 |
| Probavi、Tumult | 证据是一等输出；RTO / RPO 是实测事实 |
| in-toto / sigstore | 可验证的哈希链记录 |

## 刻意不做什么

- **不做混沌平台**。不注故障、不做稳态假设循环、不做实验调度。那是 Chaos Mesh 的地盘。drrehearsal 在故障之后，在有人必须决定"切不切"的那一刻。
- **不做备份产品**。不备份、不管保留策略、不跟存储阵列打交道。它验证恢复流程能不能走通。
- **不做 CMDB**。target 写在剧本里。四千台主机就从 CMDB 生成文档，不要让这个工具变成 CMDB。
- **不做工作流引擎**。没有任意 DAG、没有分支、没有循环。一场演练是带闸门的序列。唯一的并行是独立的 verify 断言：它们的成败互不影响，所以并发有意义；switch 步骤永远顺序执行，因为它们互相依赖。

## 版本与路线

见 [路线图与对比](/roadmap)。
