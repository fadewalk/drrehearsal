# 快速开始

目标：五分钟内跑完第一个演练，然后看懂它在背后做了什么。

## 安装

**一条命令（macOS / Linux）**：

```bash
curl -fsSL https://raw.githubusercontent.com/fadewalk/drrehearsal/main/install.sh | sh
```

脚本按 `uname` 选平台包，从 GitHub Releases 下载并核对 `checksums.txt`，把二进制装到 `~/.local/bin/drrehearsal`（不需要 sudo）。`VERSION=v0.5.1` 指定版本，`INSTALL_DIR=/usr/local/bin` 换安装目录。

**Docker**：

```bash
docker run --rm ghcr.io/fadewalk/drrehearsal version
docker run --rm -v "$PWD":/work -w /work ghcr.io/fadewalk/drrehearsal validate examples/01-hello.yaml
```

**用 Go 安装**（需要 Go 1.26+）：

```bash
go install github.com/fadewalk/drrehearsal/cmd/drrehearsal@latest
drrehearsal version
```

**下载发布二进制**：到 [Releases](https://github.com/fadewalk/drrehearsal/releases) 取对应平台包，解压后把 `drrehearsal` 放进 `PATH`。

```bash
tar -xzf drrehearsal_*_linux_amd64.tar.gz
sudo install -m 0755 drrehearsal /usr/local/bin/
```

**从源码构建**：

```bash
git clone https://github.com/fadewalk/drrehearsal
cd drrehearsal
make build          # 产物在 bin/drrehearsal
make test
```

这些方式得到的是同一个静态二进制：不依赖 cgo，不需要外部数据库，不需要常驻进程。

## 第一个演练：hello

`examples/01-hello.yaml` 只用 `local` 执行器，不碰任何远端：

```bash
drrehearsal validate examples/01-hello.yaml
drrehearsal plan     examples/01-hello.yaml    # 只看计划，什么都不执行
drrehearsal run      examples/01-hello.yaml
```

`plan` 的输出就是将要发生的事：每一步的目标、阶段、风险标记和原样命令。它和 `run --dry-run` 等价，永远不会连接目标。

`run` 会依次经过 preflight、switch、verify，最后打印：

```text
status    PASSED
RTO       1.0s  (target 10.0s)  [met]
steps     3/3 passed
evidence  ~/.drrehearsal/evidence/20261213-190815-b48d
```

## 第二个演练：Kubernetes 节点排水

`examples/03-k8s-node-drain.yaml` 用 `local` 执行器调用 `kubectl`，演示"编排系统自身的变更"怎么表达：

```bash
export KUBECONFIG=~/.kube/config
export TARGET_NODE=node-3
drrehearsal plan examples/03-k8s-node-drain.yaml
drrehearsal run  examples/03-k8s-node-drain.yaml --yes
```

这里的 `--yes` 跳过人工审批闸门，适合 CI 或实验环境。生产演练不建议加。

## 接入你自己的系统

1. **把动作拆成阶段**：哪些是"开始前的检查"（preflight），哪些是"真的改状态"（switch），哪些是"证明改成功了"（verify）。
2. **给每个动作找最小原语**：能一条 SSH 命令完成就不要包脚本；能一次 HTTP 调用完成就不要写程序。
3. **写 `expect`**：没有断言的步骤只是执行了命令，不构成证明。至少要有一个 `equals`、`contains` 或 `status`。
4. **给每个 switch 写 `rollback`**：不要求完美，但要知道怎么退。没有 rollback 的步骤在失败时会被跳过并明确报告。
5. **先 `plan` 三遍**：计划输出应该让你敢在评审会上念出来。

一个最小的 SSH 步骤：

```yaml
targets:
  old-primary:
    executor: ssh
    host: ${OLD_PRIMARY_HOST}
    user: ops
    privateKeyFile: ~/.ssh/id_ed25519

steps:
  - id: fence-old-primary
    name: 隔离旧主库
    target: old-primary
    phase: switch
    risk: high
    approval: true
    timeout: 30s
    run: systemctl stop mysqld
    rollback: systemctl start mysqld
    # 没有 expect 时以退出码判定：systemctl 的退出码就是结果本身
```

## 在 CI 里跑

`run` 的退出码就是结论：全部通过返回 0，任何一步失败、回滚失败或校验失败返回非 0。所以它可以直接放进流水线：

```yaml
- name: DR drill
  run: |
    drrehearsal run drills/mysql-failover.yaml --yes \
      --evidence-dir "$PWD/evidence" \
      --db "$PWD/runs.db"
- uses: actions/upload-artifact@v4
  if: always()
  with:
    name: drill-evidence
    path: evidence/
```

建议把 `--evidence-dir` 指到工作目录，让流水线把证据当构建产物收走，而不是留在 runner 的 home 下。

两条适合定时任务的体检命令：

- `drrehearsal status drills/ --fail-on-stale`：按每个剧本上次成功演练的时间排队，超过 `--max-age`（默认 90d）或从未通过就返回非 0
- `drrehearsal plan drills/xx.yaml --live`：只执行只读的 `preflight` 步骤，看环境还是不是剧本假设的样子，不碰任何 `steps`

### 上线门禁：`drrehearsal policy`

演练通过只说明"那次成功过"。上线前真正要回答的是"最近有没有成功、是不是在目标内、证据签没签名"。`policy` 把这些写成一组可失败的规则：

```yaml
# drills/production-gate.yaml
apiVersion: drrehearsal.dev/v1alpha1
kind: Policy
metadata:
  name: production-dr-gate
rules:
  window: 14d               # 窗口内必须有通过记录（支持 30d / 2w 这类写法）
  minPassed: 1              # 窗口内至少几次通过
  latestMustPass: true      # 最近一次不能是失败
  mustMeetObjective: true   # 实测 RTO ≤ spec.objectives.rto
  maxRTO: 10m               # 可选：独立于剧本的绝对上限
  requireVerify: true       # 通过的那次必须有 verify 步骤通过
  requireSigned: true       # 证据链带签名且验得过
  requireGuards: true       # 剧本声明了 guard
```

```yaml
- name: DR readiness gate
  run: drrehearsal policy drills/site-switch.yaml --policy drills/production-gate.yaml --db runs.db
```

省略 `--policy` 时用内置默认规则（30 天内通过、最近一次通过、RTO 在目标内、有 verify 步骤）。每条规则输出一行 `ok` / `FAIL` 与证据数字，`--format json` 给其他系统消费；任何一条不满足退出码非 0。

### 惊喜演练（L3）的通告：`brief`

`metadata.drillLevel` 标出剧本在 L1–L4 成熟度阶梯上的位置（L1 桌面推演 / L2 预告切换 / L3 不预告切换 / L4 带故障注入的 game day）。L3 演练只提前公布时间窗、不提前下发步骤命令：

```bash
drrehearsal brief drills/site-switch.yaml --window "2026-12-21 02:00-04:00 CST"
```

`brief` 只读剧本结构，输出负责人、级别、窗口、涉及的系统、步骤与审批数量，不包含任何命令、路径或 URL，也不需要凭据（含 `${VAR}` 密钥占位符的剧本可直接运行）。

## 状态放在哪

默认都在 `~/.drrehearsal/`：

```text
~/.drrehearsal/
├── drrehearsal.db              # SQLite 索引：runs / steps
└── evidence/
    └── <run-id>/               # 每次演练一个目录
        ├── 000-preflight.json  # 每步一条记录，序号即执行顺序
        ├── 001-switch.json
        └── 002-verify.json
```

`--db` 和 `--evidence-dir` 可以分别覆盖。换机器、换 CI runner 都不需要迁移——索引可以重建，证据目录才是事实。

## 常见问题

**SSH 连不上 / 主机指纹**：默认校验 `known_hosts`，未知主机会被拒绝。把目标写进 `knownHostsFile`（默认 `~/.ssh/known_hosts`），或在 target 上用 `hostKeyFingerprint: SHA256:…` 直接钉住指纹。实验机可以 `insecureSkipHostKey: true` 放行，但这条会写进证据。

**Windows 目标**：用 `winrm` 执行器（NTLM），例子见 `examples/05-windows-ad-failover.yaml`。

**要不要装 Agent**：不要。引擎在你能执行命令的地方运行，通过 SSH / WinRM / HTTP / SQL 触达目标。

**演练会不会误伤生产**：会，所以有 `plan`、preflight 闸门、`risk: high` 的审批与带外签名票据、每步超时和逆序回滚。但根本保障是评审：剧本进 Git，和变更单一起走。

## 下一步

hello 跑通之后，看[完整走一遍：一次 MySQL 主备切换演练](/walkthrough)：从写剧本到导出审计证据包，含失败回滚的真实输出。
