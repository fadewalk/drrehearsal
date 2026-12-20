# 架构

![drrehearsal 架构：剧本层、引擎层、传输层、目标系统](/architecture-zh-light.svg){.dr-light-only .dr-wide}
![drrehearsal 架构：剧本层、引擎层、传输层、目标系统](/architecture-zh-dark.svg){.dr-dark-only .dr-wide}

三层，一个方向。剧本是契约，引擎是通用的，传输层是"哑"的。

上图由 `docs/diagrams/build_diagrams.py` 用 Graphviz 从仓库直接生成，浅色 / 深色两份 SVG 都在 `docs/public/`，改词条改脚本即可，不依赖在线画图工具。

## 为什么是三层

| 层 | 负责 | 不负责 |
|---|---|---|
| 剧本 | 声明这次演练做什么、对谁做、怎么算成功 | 不关心怎么连 |
| 引擎 | 顺序、超时、审批、回滚、计时、落盘 | 不关心目标是什么产品 |
| 传输 | 把一条命令送到端点并拿回输出 | 不关心命令的业务含义 |

这个分法让新增一类系统通常不需要改代码：只要它能被 SSH、HTTP、SQL、本机命令或人触达，就能写进剧本。

反过来，任何"为某个产品加一个连接器"的冲动都会被挡在传输层之外——那是这类项目变成不可维护怪物的起点。

## 执行模型

![一次演练的生命周期：preflight 闸门、switch、verify、rollback](/lifecycle-zh-light.svg){.dr-light-only .dr-wide}
![一次演练的生命周期：preflight 闸门、switch、verify、rollback](/lifecycle-zh-dark.svg){.dr-dark-only .dr-wide}

一次 `run` 的步骤：

1. **加载与校验**：严格解析 YAML，展开 `${VAR}`，检查 target 引用、阶段合法性、rollback 策略。
2. **建 run 目录**：`<evidence-dir>/<run-id>/`，写入链头，打开 SQLite 索引。
3. **preflight**：按顺序执行。任一失败立即中止，状态 `ABORTED`，不回滚（因为什么都没改）。
4. **switch / verify**：按书写顺序执行。每步开始前检查 `approval`：传了 `--approval` 就只认票据：验签、比对剧本 SHA-256 和信任清单，缺票直接报错且不开始任何步骤，不会退回去问终端；执行时套 `timeout`，结束后跑断言，并把 JSON 落盘。
5. **失败处理**：任一步失败或收到 `SIGINT`，进入回滚——逆序、只针对"实际尝试过"的步骤、不询问审批、使用独立 context。
6. **收尾**：计算 RTO，提取 RPO，写索引，投递通知，打印摘要，返回退出码。
7. **之后**：`sign` 给链头盖章，`export` 把报告、记录、公钥和校验脚本打成一个包。两步都在证据目录上工作，不碰目标系统。

几个不显眼但重要的细节：

- **RTO 的起点是第一个 switch 的开始**，不是进程启动；终点是第一个通过的 verify。中间的审批等待、人工操作都算进去。
- **回滚只回滚尝试过的步骤**。`lastAttempted` 由引擎维护，中断发生在第 4 步之前时，第 5、6 步不会被误回滚。
- **回滚用 `context.Background()`**。Ctrl-C 取消的是主流程的 context，如果回滚复用同一个 context，取消中的演练将无法恢复现场。
- **回滚不触发审批**。恢复旧状态不应该等人点确认。

## 代码结构

```text
cmd/drrehearsal          main：只调用 cli
internal/spec            文档模型、严格解析、变量展开、校验
internal/engine          执行器：排序、阶段语义、审批、超时、回滚、RTO 计时
internal/executor        传输原语：ssh / http / sql / local / manual + 注册表
internal/assert          断言求值：equals / contains / regex / jsonPath / status
internal/evidence        证据写入、哈希链校验、链头摘要
internal/signature       Ed25519 分离签名与校验
internal/approval        带外审批：票据、审批签名、信任清单、一次性取用
internal/bundle          合规导出包（zip + manifest + SHA256SUMS + verify.sh）
internal/store           SQLite / PostgreSQL 索引
internal/prom            Prometheus 查询（只取一个样本，不做 PromQL 引擎）
internal/diff            两次演练按 step id 对比
internal/web             只读控制台（html/template，无前端构建；viewer/auditor + 审计日志）
internal/report          终端摘要与单文件 HTML 渲染
internal/text            按显示宽度对齐（中文占两格，避免表格错位）
internal/cli             cobra 命令：validate / plan / run / list / report / verify /
                         diff / keygen / sign / approve / export / serve / executors / version
```

依赖方向是单向的：`cli → engine → executor/assert/evidence/store`，`report` 只依赖 `text`。`executor` 不知道 `engine` 存在。

执行器通过 `init()` 注册到一张静态表里，`drrehearsal executors` 列出的就是这张表。新增一个原语只改 `internal/executor`，不动引擎。

## 状态与存储

```text
~/.drrehearsal/
├── drrehearsal.db            # SQLite：runs / steps 两张表，只做索引
└── evidence/
    └── 20261213-214012-9f3c/
        ├── 000-preflight.json   # 每步一条，序号即执行顺序
        ├── 001-switch.json
        ├── signature.sig          # 签名后出现；.manifest/.bin/.pub 供外部校验
        ├── 002-switch.json
        └── 003-verify.json
```

链头是第一条记录的 `previousHash: ""`，之后每条指向前一条的 `hash`。目录里只有记录文件，没有额外的清单文件——清单会变成第二个真相源。

**证据是事实源，数据库是索引。** 删掉 `.db` 不影响任何一次演练的证明力；`report` 和 `verify` 都可以只靠证据目录工作。

SQLite 选型用 `modernc.org/sqlite`：纯 Go 实现，`CGO_ENABLED=0` 可以交叉编译出六个平台的单文件二进制。第一次运行的体验决定项目生死，`go install` 之后不该再要求用户装数据库。

表结构只有两张：

```sql
runs(id, drill_name, drill_title, status, started_at, finished_at,
     rto_ms, rpo_ms, total, passed, failed, evidence_dir)
steps(run_id, step_id, phase, target, status, duration_ms, exit_code, error, evidence)
```

`rpo_ms` 用 `-1` 表示"未测量"，和 `0`（零丢失）区分开。

## 报告

两条输出，同一份数据：

- **终端摘要**：给正在操作的人看。宽度对齐由 `internal/text` 处理，中文按两格计算，`Truncate` 不会切碎 UTF-8。
- **HTML 报告**：给不在现场的人看。单文件、内嵌 CSS、零 JavaScript、零外部资源。可以直接邮件发送、放进工单、归档七年。

![HTML 报告示例：PASSED、RTO / RPO 指标卡、逐步表格、证据链路径](/screenshots/report.png)

报告不覆盖原始证据，只做摘要并指向证据目录。真正的证明在 JSON 里。

## 关键决策

完整论证在 [设计取舍](/design)，这里只列结论：

| 决策 | 原因 |
|---|---|
| 不做 K8s 原生执行器 | `local` + `kubectl` 已经够，多一个执行器就多一套 RBAC 和版本兼容 |
| 不做连接器生态 | 连接器数量增长的速度永远快过维护能力，六个原语加逃生舱覆盖绝大多数场景 |
| v0.1 不做 Web UI | 终端五分钟能用，比六个月做出一个控制台更有价值；历史浏览排到 v0.4 |
| YAML 而不是 UI 定义 | 演练要和 runbook、Terraform 一起评审，UI 拥有定义权会破坏这个流程 |
| 哈希链 + 可选签名 | 链负责"记录有没有被改"，签名负责"这是不是跑完的那一份"（截断）。签名默认不开，因为密钥管理是个决定，不该由工具替你做 |
| 审批用票据，而不是内置审批服务 | 票据 + 信任清单能在气隙环境里做完职责分离，不需要网络和身份提供方；OIDC / OTP 服务放到 v0.8，作为一个可选后端，而不是默认依赖 |
| 信任清单是文件，不是数据库 | 「谁有权批」属于变更流程，属于组织的既有系统；工具只负责验签，不负责发身份。清单必须放在运行者改不到的地方，这一点文档里说清楚 |
| 不做分支和循环 | 顺序 + 闸门已经能表达真实切换流程；DAG 是另一个产品 |
