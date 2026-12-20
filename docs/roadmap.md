# 路线图与对比

## 它适合谁

- 有**真实的双活 / 主备 / 多站点架构**，且每年必须证明"能切"的团队
- 被审计问过"演练记录在哪"的 SRE、DBA、运维负责人
- 想把切换手册从 Word 搬进 Git，但不想买商业灾备平台的团队
- 已经在用 Terraform / Ansible 管基础设施，习惯"变更走 PR"的组织

## 它不适合谁

- 只有单机房、没有容灾目标的系统（先解决高可用，再谈容灾）
- 想要"一键自动容灾切换"的产品（这是演练工具，切换动作仍然由你定义和批准）
- 需要厂商 7×24 支持合同才能采购的组织
- 希望工具替它决定"什么时候该切"的团队（判断权应该在人手里）

## 与相邻方案对比

| | drrehearsal | Chaos Mesh / ChaosBlade / LitmusChaos | 商业灾备（DRCC / IStorM DR / Dell DRA） |
|---|---|---|---|
| 主要问题 | 能不能切、切完怎么证明 | 某个组件坏了会怎样 | 能不能切，带厂商支持 |
| 核心动作 | 真实的切换变更 | 故障注入 | 复制 + 切换，绑定自家复制栈 |
| 覆盖环境 | VM、数据库、存储、网络、K8s、人工 | 以 Kubernetes 为主 | 厂商的复制链路 |
| 证据 | 哈希链、自包含、可离线校验 | 实验结果 | 审计报告，格式由厂商定 |
| 接入方式 | 六个原语 + 逃生舱 | CRD / 探针 | 厂商连接器 |
| 部署 | 单二进制 | Operator + CRD | 一套平台 |
| 成本 | 免费 | 免费 | 六位数起 |
| 锁定 | 无 | 中（K8s 生态） | 高 |

三者是组合关系，不是替代关系：

- 用混沌工具找薄弱点；
- 用 drrehearsal 练恢复、量 RTO/RPO、留证据；
- 商业灾备的复制栈如果已经在跑，drrehearsal 照样可以通过 `ssh` / `winrm` / `http` 去驱动它的切换接口。

## 路线图

版本以 [GitHub Releases](https://github.com/fadewalk/drrehearsal/releases) 为准。

### v0.1 — 可用

- 剧本模型 `drrehearsal.dev/v1alpha1`，严格解析、变量展开
- 四个阶段：preflight / switch / verify / rollback
- 六个传输原语：ssh / winrm / http / sql / local / manual
- 顺序执行、每步超时、审批闸门、逆序回滚、Ctrl-C 恢复
- 重试与并行（受约束：幂等才能重试，断言才能并行）
- 实测 RTO、从复制状态提取 RPO
- 哈希链证据 + `verify` 校验
- 终端摘要 + 单文件 HTML 报告
- SQLite 索引（纯 Go，无 cgo）
- 六个平台二进制：Linux / macOS / Windows × amd64 / arm64

### v0.2 — 补齐接入的短板（已完成）

- `known_hosts` 校验：默认拒绝未知主机，可钉指纹，放行要留痕
- `winrm` 传输原语，覆盖 Windows 主机（PowerShell 走 `-EncodedCommand`）
- 单步重试：只对 `idempotent: true` 的步骤开放，每次尝试独立超时
- 并行 verify：`parallel: true` 的相邻断言同时跑，`--max-parallel` 控宽度
- `plan --format json`：给流水线做策略检查，凭据全部脱敏

### v0.3 — 团队协作（已完成）

- PostgreSQL 索引后端：`--store` / `DRREHEARSAL_STORE`，与 SQLite 共用同一套语句
- `drrehearsal diff <run-a> <run-b>`：按 step id 配对，标出变慢、状态翻转、新增步骤，`--fail-on-regression` 可直接做门禁
- Prometheus 指标断言：`expect.prometheus`，Prometheus 求值，工具只比一个数
- 通知 Webhook：`spec.notify`，按终态触发，投递本身进证据链，失败不影响演练结论

### v0.4 — 可信与可视（已完成）

- 签名：`drrehearsal sign`，Ed25519 分离签名，签的是"记录数 + 链头"，补上哈希链看不见截断的缺口；`verify --pub` 用你信任的公钥验，`openssl` 不装本工具也能验
- 多人审批：`requiredApprovals: N`，N 个不同的人签字才执行，签字人与时间写进证据 `meta`
- 只读 Web 控制台：`serve`，浏览历史、看报告、现场验链、对比两次演练
- 合规导出包：`export`，一个 zip 带报告、原始记录、`manifest.json`、`SHA256SUMS` 和 `verify.sh`

### v0.5 — 组织级（当前发布）

- 带外签名审批：`approve request` 开票据，审批人在**自己的机器**上 `approve sign`，票据绑死剧本文件的 SHA-256；`run --approval … --trust` 只认变更委员会登记过的「姓名 + 指纹」。气隙环境可用，票据和签名都是普通 JSON
- 控制台权限模型：`--tokens-file`（每行一个角色一个令牌，推荐）或临时 `--token viewer:… --token auditor:…`；viewer 看运行/报告/对比，auditor 额外看链校验与原始证据。不开令牌时只允许回环地址；每个请求写 JSONL 审计日志
- 审批人、公钥指纹和签字来源（`ticket` / `terminal`）从证据 `meta` 直接显示在控制台步骤表里

这一版**没有**加 OIDC / OTP 审批服务，也没有 keyless 签名。原因写在下面，不是为了省事：带外票据已经能在没有网络的气隙环境里做实职责分离，而 OIDC 需要身份提供方、回调地址和密钥托管，做半个不如不做。

### v0.5.1 — 等待收敛（已完成）

- 等待断言 `waitFor`：preflight / verify 步骤的断言没通过时，按 `retryDelay`（默认 5s）轮询直到通过或时间窗用完。它与 `retries` 互斥——一个是时间窗，一个是次数预算；轮询次数写进证据 `meta.attempts`
- 示例 08 / 09 的收敛检查（滚动就绪、PDB、GSLB 探针、OPEN 状态、MRP 进程）改用 `waitFor`，不再用 `sleep` 猜时间

### v0.6 — 护栏、证明与节奏（已完成）

把 2025–2026 年国外韧性工程新形成的一套口径落进来：安全护栏写进执行器（AWS ARC safety rules）、证据做成可验证证明（in-toto / SLSA）、RTO 分段度量、把"上次验证是什么时候"当成一等公民（runbook drift）。

- `spec.guards`：只读不变式探针，在每个 switch 步之前执行；不通过就拒绝继续并回滚。`--override-guard <id>` 显式覆盖，失败记录与覆盖标记都进证据 `meta`
- `export --format in-toto` + `verify-attestation`：in-toto Statement v1（subject 为证据链头哈希），带 `--key` 输出 DSSE 签名信封，可交给读取 in-toto / DSSE 的通用工具消费
- RTO 分段：`prepare / authorize / switch / verify` 四段之和等于 RTO，`objectives.rtoSegments` 可给单段设目标；文本与 HTML 报告都会展示；RTO 改为墙钟计时，`waitFor` 的轮询等待计入
- `metadata.assumptions` / `metadata.confidence`：前提与置信度评级写进运行记录、报告、导出包与证明
- `status <drill|dir>`：按 owner 与上次成功演练时间列出过期 / 从未通过的剧本（`--max-age`、`--fail-on-stale`、`--format json`）；`plan --live` 只跑只读 preflight 检查漂移
- `report <run-id> --framework dora|fca|nist-csf`：把单次运行映射到 DORA、FCA PS21/3、NIST CSF 2.0 Recover 的「要求 → 证据」对照。它是指示性映射，不是法律意见

### v0.7 — 门禁、分级与可观测性（已完成）

把「演练能跑」推进到「演练能当上线门禁」，并把这轮调研里另外三股做法落进 CLI：

- `drrehearsal policy <drill> [--policy file]`：按策略判定最近的演练历史——窗口内是否有通过记录（`window` / `minPassed`）、最近一次是否通过（`latestMustPass`）、实测 RTO 是否在剧本目标内（`mustMeetObjective`）或绝对上限内（`maxRTO`）、通过的那次是否有 verify 步骤（`requireVerify`）、证据链是否签名且验得过（`requireSigned`）、剧本是否声明 guard（`requireGuards`）。每条规则输出 `ok`/`FAIL` 与依据数字，`--format json` 供流水线消费，任一失败退出码非 0；示例见 `examples/policies/production-gate.yaml`
- `metadata.drillLevel: L1–L4`：演练成熟度阶梯（L1 桌面推演 / L2 预告切换 / L3 不预告切换 / L4 带故障注入的 game day），`plan` 文本与 JSON 都会展示
- `drrehearsal brief <drill> [--window …]`：L3 惊喜演练的可分享通告——负责人、级别、窗口、目标、步骤与审批数量，不含任何命令、路径或 URL，也不需要凭据
- guard 支持纯 `expect.prometheus` 可观测性门控：不写探针命令，切流前由 Prometheus 的错误率断言决定是否放行；失败同样拒绝下一步并回滚，`--override-guard` 同样留痕

### v0.8 — 外部信任与版式

- 可选审批服务：OIDC / OTP 出带外身份，把「姓名 → 指纹」的登记从文件搬到有认证的服务上
- keyless 签名（Sigstore / cosign）与透明日志，解决公钥分发和长期可验证性；需要 OIDC 身份与公共日志服务
- 固定版式 PDF 合规包：需要可嵌入、可再分发的中文字体授权，以及确定的分页与字体子集化；现在的 HTML 报告可直接打印成 PDF，不假装有 PDF
- 审批的全局一次性登记（可选）：防止票据在有效期内被多次运行复用

### v1.0 — 稳定

- 文档 API 冻结，承诺向后兼容
- 插件 SDK：允许 out-of-tree 传输原语
- 迁移工具（v1alpha1 → v1）

## 版本策略

- `v0.x` 期间，文档格式 `drrehearsal.dev/v1alpha1` 在 alpha 线内保持向后兼容。
- CLI 参数可能增加，但已有参数不改变语义。
- 破坏性变更会出现在 release notes 的 **Breaking** 段落，并给出迁移说明。
- 数据库 schema 变更在启动时自动迁移，旧库可直接打开。

## 参与

- 有真实场景想验证：开一个 [Discussion](https://github.com/fadewalk/drrehearsal/discussions)，描述你的系统和切换流程。
- 发现 bug：开 Issue，附 `drrehearsal version`、剧本片段（脱敏）和证据记录。
- 想贡献代码：先看 [设计取舍](/design)，确认改动符合"小核心、宽逃生舱"的方向。
