# 剧本规范

一份剧本（Drill）是一个 YAML 文档，和 Terraform、Kubernetes 清单一样进 Git：可评审、可追溯、可回滚。`drrehearsal.dev/v1alpha1` 是当前唯一版本。

## 骨架

```yaml
apiVersion: drrehearsal.dev/v1alpha1
kind: Drill
metadata:
  name: mysql-primary-failover
  title: MySQL 主库故障切换
  description: 华东 1 区主库故障，切到同城备库
  owner: dba
  tags: [mysql, ha, quarterly]
  compliance:
    - framework: 等保2.0
      level: "三级"
spec:
  targets:      # 可寻址的端点
  objectives:   # RTO / RPO 目标
  preflight:    # 闸门
  steps:        # 主体：switch 与 verify
  rollback:     # 回滚策略
  notify:       # 终态通知（可选）
```

解析是严格的：`KnownFields(true)`，出现规范里没有的字段直接报错，而不是静默忽略。拼错 `prefligt` 会在 `validate` 阶段就失败，不会等到线上。

## metadata

| 字段 | 必填 | 说明 |
|---|---|---|
| `name` | 是 | 稳定标识，出现在 run id 和报告里 |
| `title` | 否 | 人类可读标题，支持中文 |
| `description` | 否 | 这次演练的背景 |
| `owner` | 否 | 负责团队，出现在终端摘要 |
| `tags` | 否 | 检索用 |
| `compliance` | 否 | 映射到外部控制框架（框架名 + 级别）。引擎不解释，审计人员看 |
| `assumptions` | 否 | 这次演练的计时与通过标准默认成立的前提，逐条写出来 |
| `confidence` | 否 | 负责人的置信度评级：`high` / `medium` / `low`，进报告与合规映射 |
| `drillLevel` | 否 | 演练成熟度阶梯：`L1` 桌面推演 / `L2` 预告切换 / `L3` 不预告切换 / `L4` 带故障注入的 game day。仅元数据，`plan` 与 `brief` 会展示 |

`compliance` 是刻意设计的：它把"这次演练对应哪条合规要求"写进文件，而不是写在某个 Excel 里。`assumptions` 和 `confidence` 是给读报告的人看的：数字离开前提就没有意义，所以把前提和"这个结果有多可信"一起写进运行记录。

## targets

target 是端点，`executor` 字段决定其余字段怎么解释。这样 schema 保持扁平，不用为每个连接器长一个结构体。

### `executor: ssh`

| 字段 | 说明 |
|---|---|
| `host` | 主机名或 IP |
| `port` | 默认 22 |
| `user` | 登录用户 |
| `privateKeyFile` | 私钥路径，支持 `~` |
| `password` | 密码认证（不推荐，优先密钥） |
| `knownHostsFile` | 主机密钥库，默认 `~/.ssh/known_hosts` |
| `hostKeyFingerprint` | 直接钉住 `SHA256:…` 指纹，优先于 known_hosts |
| `insecureSkipHostKey` | 跳过校验，仅限随时可重建的实验机；用了会写进证据 |

主机密钥默认是要校验的。文件里的主机不认识、或者认识但密钥对不上，连接直接失败 —— 不会"第一次先信"。要临时放行，得显式写给 `insecureSkipHostKey: true`，终端、证据和 `plan --format json` 三处都会留下痕迹。

### `executor: winrm`

Windows 主机用 WinRM，`run` 里写的是 PowerShell 脚本（不是 cmd）。

| 字段 | 说明 |
|---|---|
| `host` `port` `user` `password` | 与 ssh 共用；端口默认 5985（HTTP）/ `https: true` 时 5986 |
| `https` | 走 TLS 的 5986 监听 |
| `insecureSkipTLSVerify` | 允许自签证书，需要 `https: true` |
| `caCertFile` | 指定 CA 证书，比关校验更接近生产 |

脚本是 base64 UTF-16LE 编码后通过 `-EncodedCommand` 交给 PowerShell 的，所以 YAML 里的引号、换行、中文都不会在传递过程中被打散。

### `executor: http`

| 字段 | 说明 |
|---|---|
| `baseURL` | 例如 `https://gslb.internal/api` |
| `headers` | 附加请求头，常用于 token |

### `executor: sql`

| 字段 | 说明 |
|---|---|
| `driver` | `mysql` 或 `postgres` |
| `dsn` | 标准 DSN，建议通过环境变量注入 |

### `executor: local`

| 字段 | 说明 |
|---|---|
| `workDir` | 命令的工作目录 |
| `env` | 附加环境变量 |

### `executor: manual`

无字段。step 执行到此处暂停，等人确认后继续。加 `--yes` 时自动通过。

## objectives

```yaml
objectives:
  rto: 5m
  rpo: 30s
```

时长是 Go duration 字符串：`30s`、`5m`、`1h30m`。

- **RTO**：从第一个 `switch` 开始，到第一个通过的 `verify` 结束的墙钟时间。包含人工审批、电话、控制台操作的时间——那才是业务真实的中断时长。
- **RPO**：不由时间推导，必须从复制系统读数，见下面的 `measure`。

目标为空时，报告不显示对应行，也不做判定。没设目标不等于达标。

### RTO 分段

测量到的 RTO 会拆成四段，总和等于 RTO，终端和 HTML 报告直接展示：

| 段 | 范围 |
|---|---|
| `prepare` | run 开始 → 第一个 switch 步开始（preflight、前置等待；在 RTO 时钟之前） |
| `authorize` | RTO 窗口内等待人工签批的时间 |
| `switch` | 切换动作本身 |
| `verify` | 最后一个 switch 结束 → 第一个通过的 verify 结束 |

想给某一段单独设限，就用 `rtoSegments`：

```yaml
objectives:
  rto: 10m
  rtoSegments:
    authorize: 2m   # 等审批等太久，问题不在切换
    verify: 2m
```

分段只用于展示和目标对照；一次演练通过与否仍由整体 `rto` / `rpo` 判定。

## 阶段（phase）

阶段不是"怎么跑"，是"这一步意味着什么"。四种阶段各有不同的失败语义：

| 阶段 | 含义 | 失败时 |
|---|---|---|
| `preflight` | 闸门：能不能开始 | 直接中止。什么都没改，不需要回滚 |
| `switch` | 改变世界状态 | 停止，并逆序回滚所有已尝试的步骤 |
| `verify` | 证明目标达成 | 停止并回滚。切了但证明不了，不算成功 |
| `rollback` | 撤销，由引擎按 step 的 `rollback` 字段自动生成 | 大声报告，绝不静默继续 |

`switch` 和 `verify` 分开是整套设计的核心。只跑命令的演练度量的是"做了多少动作"，带验证的演练度量的才是"结果对不对"。

preflight 单独存在，是因为带延迟的备库直接切，演练会变成事故。一个拒绝开始的闸门，比一个能回滚的引擎更值钱。

```yaml
preflight:
  - id: replication-caught-up
    name: 备库复制延迟在阈值内
    target: new-primary
    run: mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behind_Source/{print $2}'
    expect:
      equals: "0"
```

## steps

一个 step 的完整字段：

| 字段 | 类型 | 说明 |
|---|---|---|
| `id` | string | 稳定标识，证据文件名用它 |
| `name` | string | 人类可读名称，出现在终端和报告 |
| `description` | string | 细节说明 |
| `target` | string | 引用 `spec.targets` 的键 |
| `phase` | string | `switch` / `verify`（`preflight` 写在 preflight 段） |
| `risk` | string | `low` / `medium` / `high`，默认 `low` |
| `approval` | bool | 为 true 且风险非 low 时，执行前停一次 |
| `requiredApprovals` | int | 需要几个不同的人签字，默认 1；要配 `approval: true` |
| `timeout` | duration | 单步超时，默认 5m |
| `run` | string | 命令（local / ssh / sql） |
| `method` `path` `body` `headers` | | HTTP 专用 |
| `expect` | object | 断言，见下 |
| `measure` | object | 观测提取，目前支持 RPO |
| `rollback` | string | 撤销命令 |
| `continueOnError` | bool | 失败是否继续（仅用于尽力而为的步骤） |
| `idempotent` | bool | 声明这步重跑一次和跑一次结果相同 |
| `retries` | int | 失败后额外重试次数，必须配 `idempotent: true` |
| `retryDelay` | duration | 两次尝试之间的间隔，默认 3s |
| `waitFor` | duration | 只用于 preflight / verify：断言没过就每 `retryDelay`（默认 5s）再查一次，直到通过或用完这个时间窗；不能与 `retries` 同用 |
| `parallel` | bool | 允许和相邻的 verify 步骤同时跑，只能用在 verify 阶段 |

四条规则不是随手加的：

- **重试必须挂在幂等步骤上。** 重跑一个"把主库降级"的步骤，等于把事故跑第二遍。没有 `idempotent: true` 的步骤写 `retries`，`validate` 直接报错。
- **并行只对 verify 开放。** 切换步骤之间是有先后的，前一步造出后一步的前提；断言之间才是彼此独立的。
- **每次重试各有各的超时。** `timeout: 30s` + `retries: 2` 意味着三次各 30 秒，不是三次共 30 秒。
- **等待是时间窗，不是重试次数。** 滚动更新、GSLB 生效、主从追平什么时候完成由系统说了算。`waitFor: 2m` 表示"断言过了立刻往下走，最多等两分钟"；`retries` 是固定次数的重试预算，用在本来就幂等的动作上。两者不能混写，`validate` 会直接报错。

```yaml
- id: verify-rollout
  phase: verify
  waitFor: 2m          # 每 retryDelay 再查一次，直到断言成立或 2 分钟用完
  retryDelay: 5s
  run: kubectl -n app get pods -l app=checkout --field-selector=status.phase=Running --no-headers | wc -l
  expect:
    regex: "^[3-9][0-9]*$"
```

轮询了多少次记在证据的 `meta.attempts` 里；终端在最终行写 `after N attempts`。

### 风险与审批

`risk` 是给人看的警示，不改变执行。`approval: true` 会让非 low 风险的步骤在动手前停下来等确认。确认可以来自终端，也可以来自带外票据（`run --approval … --trust`），后者不弹提示、只验签。`--yes` 可以跳过（CI、dry-run），但它和 `--approval` 互斥。

要两个人签字，加 `requiredApprovals`：

```yaml
- id: promote-standby
  phase: switch
  risk: high
  approval: true
  requiredApprovals: 2
  run: promote --to standby
```

名字必须不同，同一个人输两次会让这一步直接失败。签字人、时间、公钥指纹和来源（`ticket` / `terminal`）写进证据记录的 `meta.approval.N.by` / `.at` / `.key` / `.via`，事后可查。机制的边界见[签名与审批](/trust)。

## expect

断言决定"命令跑完"和"系统真的好了"的区别。

```yaml
expect:
  status: 200                 # HTTP 状态码
  equals: "0"                 # stdout 去空白后完全相等
  contains: "Synced"          # 包含子串
  notContains: "ERROR"        # 不包含子串
  regex: "^\\d+$"             # 正则匹配 stdout
  jsonPath:                   # 按点号路径取 JSON 字段
    "$.db.read_only": "false"
```

不写 `expect` 时的默认契约：退出码为 0；HTTP 目标额外要求 2xx。这个默认让简单步骤保持简短，但不至于没有牙齿。

多个断言同时存在时全部必须满足。

## expect.prometheus：向监控系统要一个数

有些目标没有可读的输出可以断言。副本数够不够、错误率有没有降下来、队列有没有排空——这些事实只存在于监控系统里。与其让人写一堆 curl 加 `jq` 再比字符串，不如直接把阈值写进剧本：

```yaml
expect:
  prometheus:
    url: http://prometheus.monitoring:9090
    query: sum(up{job="api",env="dr"})
    compare: gte
    value: 3
```

| 字段 | 说明 |
|---|---|
| `url` | Prometheus 的 API 地址。写 `http://host:9090` 或完整的 `/api/v1/query` 都行 |
| `query` | PromQL 表达式，由 Prometheus 自己求值 |
| `compare` | `eq` / `ne` / `gt` / `gte` / `lt` / `lte`；有 `value` 时必填 |
| `value` | 阈值；不写表示"这条查询必须返回一个样本" |
| `tolerance` | 浮点比较的容差，仅对 `eq` / `ne` 生效 |
| `headers` | 额外的请求头，用于 basic auth 或 bearer token |
| `timeout` | 查询超时，默认 15s |

三条边界，说清楚比含糊好：

- **它不是 PromQL 引擎。** 表达式由 Prometheus 求值，这个工具只取回一个样本并做比较。想比 `rate(...[5m])` 就写 `rate(...[5m])`，但返回的必须是单值——range 查询会被拒绝，并提示你先聚合。
- **`NaN` 和瞬时向量为空都算失败。** 查询没结果时不会"乐观通过"，它会告诉你没有样本。
- **样本会进证据。** 原样文本、数值、查询语句和时间戳都写进 `meta`，审计时能看到当时监控系统到底返回了什么。

## measure：RPO

RPO 不能从时间推导，它取决于复制技术：GTID 位点、SCN、存储快照序号、Kafka offset。所以剧本声明的不是"RPO 是多少"，而是"去哪里读"：

```yaml
- id: measure-rpo
  name: 从复制状态读取 RPO
  phase: verify
  target: new-primary-sql
  run: mysql -N -e "SHOW REPLICA STATUS\G" | awk -F': ' '/Seconds_Behind_Source/{print $2}'
  measure:
    rpo: "^(\\d+)$"
```

`measure.rpo` 是一个正则，必须且只能有一个捕获组，捕获到的是秒数。引擎把它和目标比较，两者都写进报告。

测不到时，报告写 `not measured`，判定为 `unknown`。诚实的空白好过舒服的谎言。

## notify：演练结束后通知谁

演练的价值有一半在"有人知道结果"。`spec.notify` 在演练进入终态时把摘要推给 chat 或工单系统：

```yaml
spec:
  notify:
    - name: oncall
      url: https://hooks.example.com/services/T000/B000/${WEBHOOK_TOKEN}
      on: [failed, rolled-back]
      headers:
        X-Drill: drrehearsal
      timeout: 10s
```

| 字段 | 说明 |
|---|---|
| `name` | 报告里显示的名字，默认取 URL 的主机名 |
| `url` | POST 目标，必须是 `http://` 或 `https://` |
| `on` | 触发状态：`passed` / `failed` / `rolled-back` / `aborted`；不写表示全部 |
| `headers` | 附加请求头，token 用 `${VAR}` 展开 |
| `timeout` | 投递超时，默认 10s |

投递语义是刻意保守的：

- **失败不影响演练结论。** webhook 挂了不能让一次通过的演练变成失败——事情已经发生了，通知只是告知。
- **投递本身进证据链。** 每次投递写一条 `notify-*` 记录，里面有目标（去掉 query 和 userinfo）、HTTP 状态和响应摘要。报告里也会列出来，"通知了"和"以为通知了"是两件事。
- **正文只带摘要。** run id、drill、状态、RTO/RPO、步数、证据目录。不带凭据，也不带完整日志。

## guards：改之前先问系统

`guards` 是只读的不变式探针，在每个 `switch` 步之前执行。探针通过才允许继续改；不通过就拒绝这一步，如果前面已经改过则逆序回滚。审批问的是人，guard 问的是系统。

```yaml
guards:
  - id: beijing-warm
    description: 北京机房还没预热就不切流
    target: gslb
    method: GET
    path: /v1/pools/app/beijing
    expect:
      status: 200
      jsonPath:
        $.state: warm
```

字段与 step 的探针部分相同：`target` 必填，`run` 或 `method` 至少一个，可选 `path` `body` `headers` `expect` `timeout`。

guard 也可以是一道**纯可观测性门控**：不写探针命令，只留一条 Prometheus 断言。引擎用 `true` 作为空探针，判定完全交给监控系统：

```yaml
guards:
  - id: error-budget-ok
    description: 切流前错误率必须低于 5%
    target: edge          # 任意目标（推荐 local），断言本身不需要探针
    expect:
      prometheus:
        url: ${PROM_URL}
        query: sum(rate(http_requests_total{code=~"5.."}[5m])) / sum(rate(http_requests_total[5m]))
        compare: lt
        value: 0.05
```

当 `run` 与 `method` 都为空时，必须带 `expect.prometheus`，否则 `validate` 报错。

- 每个 guard 都以 `phase: guard` 记入证据链，步骤 id 是 `guard:<id>`，不算进步骤通过率
- 失败时演练停在下一个 switch 之前：之前的切换进回滚，之后的切换不执行
- 确实要带着失败的 guard 往前跑，用 `--override-guard <id>`（可重复）。覆盖必须显式给出，失败记录保留，证据 `meta` 写 `guard: <id>` 与 `overridden: "true"`

## 回滚

每个 `switch` 步骤可以带一条 `rollback` 命令。演练失败或收到 Ctrl-C 时，引擎按**逆序**对**实际尝试过**的步骤执行回滚。

`spec.rollback.strategy` 控制整体行为：

| 值 | 行为 |
|---|---|
| `reverse`（默认） | 逆序撤销已尝试的步骤 |
| `none` | 保留现场，不做任何撤销 |

没有 `rollback` 字段的步骤会被跳过，并在报告里标注。引擎不猜"这一步应该怎么退"。

回滚本身失败时，演练状态是 `ROLLBACK_FAILED`，退出码非 0，且证据里保留失败输出。这是最需要人接手的时刻，不能被静默吞掉。

## 变量展开

字符串字段里的 `${VAR}` 会在加载时用环境变量替换：

```yaml
host: ${OLD_PRIMARY_HOST}
dsn: ops:${MYSQL_PASSWORD}@tcp(${NEW_PRIMARY_HOST}:3306)/mysql
```

两种模式：

- **strict**（`run` / `plan` 默认）：变量缺失直接报错，避免把空字符串当成主机名去连。
- **static**（`validate` 默认）：保留占位符，用于 CI 里不注入密钥也能校验语法。

`drrehearsal validate` 默认就是 static，所以 PR 流水线不需要生产密码。

## 执行顺序

1. `preflight` 按书写顺序执行。任一失败 → 中止，不回滚。
2. `steps` 按书写顺序执行，`switch` 和 `verify` 可以交错。
3. 任一失败 → 进入回滚，逆序撤销已尝试步骤。
4. 全部通过 → `PASSED`，计算 RTO，从 measure 提取 RPO。

## 完整示例

见仓库 [examples/](https://github.com/fadewalk/drrehearsal/tree/main/examples)：

- `01-hello.yaml` — 只依赖本机 shell
- `02-mysql-failover.yaml` — SSH + SQL，真实的 fence / promote / verify，含 RPO 测量
- `03-k8s-node-drain.yaml` — `local` + `kubectl` 的编排系统变更
- `04-site-switch.yaml` — GSLB HTTP 切换 + 人工闸门 + 回滚 + RPO
- `05-windows-ad-failover.yaml` — `winrm` 触达 Windows 域控：切 AD 站点链接、提升见证节点、并行验证鉴权/订单/复制
- `06-prometheus-gated.yaml` — `expect.prometheus` 用监控数据做 go/no-go 断言
- `07-two-person-approval.yaml` — `requiredApprovals: 2` 双人审批闸门
- `08-k8s-multi-cluster-failover.yaml` — 云原生：双集群 kubeconfig、备集群扩容、GSLB 灰度+全量切流、PDB 与探针验证
- `09-oracle-dataguard-switchover.yaml` — 传统核心库：`ssh` + `sqlplus` 做 Data Guard 主备 switchover，查数据字典而非退出码
