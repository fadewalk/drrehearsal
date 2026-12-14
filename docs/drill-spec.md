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

`compliance` 是刻意设计的：它把"这次演练对应哪条合规要求"写进文件，而不是写在某个 Excel 里。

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
| `parallel` | bool | 允许和相邻的 verify 步骤同时跑，只能用在 verify 阶段 |

三条规则不是随手加的：

- **重试必须挂在幂等步骤上。** 重跑一个"把主库降级"的步骤，等于把事故跑第二遍。没有 `idempotent: true` 的步骤写 `retries`，`validate` 直接报错。
- **并行只对 verify 开放。** 切换步骤之间是有先后的，前一步造出后一步的前提；断言之间才是彼此独立的。
- **每次重试各有各的超时。** `timeout: 30s` + `retries: 2` 意味着三次各 30 秒，不是三次共 30 秒。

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
