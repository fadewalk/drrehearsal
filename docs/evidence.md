# 证据链

> 没留下证据的演练，不算发生过。

这句话对 SRE 有点刺耳，但它决定了这个项目最核心的数据结构。

## 日志和证据的区别

日志是给调试的人看的：时间、级别、消息，可能被采样、被轮转、被清理。证据是给**不信任你的人**看的——审计、监管、出事故后追责的同事。它需要两个性质：**结构完整**、**改动可发现**。

drrehearsal 每次演练在 `<evidence-dir>/<run-id>/` 下写一串 JSON，每步一条，文件名是 `NNN-<step-id>.json`，序号就是执行顺序。

![证据链：每条记录带上前一条的 SHA-256](/evidence-zh-light.svg){.dr-light-only .dr-wide}
![证据链：每条记录带上前一条的 SHA-256](/evidence-zh-dark.svg){.dr-dark-only .dr-wide}

## 一条记录长什么样

```json
{
  "runId": "20261213-214012-9f3c",
  "drillName": "mysql-primary-failover",
  "stepId": "promote-replica",
  "stepName": "提升备库为可写主库",
  "phase": "switch",
  "target": "new-primary",
  "executor": "ssh",
  "risk": "high",
  "status": "passed",
  "command": "mysql -e \"STOP REPLICA; RESET REPLICA ALL; SET GLOBAL read_only=OFF;\"",
  "stdout": "",
  "stderr": "",
  "exitCode": 0,
  "startedAt": "2026-12-13T21:40:24.118+08:00",
  "durationNs": 8120000000,
  "previousHash": "9d1c…a7",
  "hash": "4f8b…e2"
}
```

字段的取舍：

| 字段 | 为什么在 |
|---|---|
| `command` | 原样保存执行的命令，不是摘要、不是模板。审计要看到"到底跑了什么" |
| `stdout` / `stderr` | 原样输出。成功时的输出同样重要——它证明查到了什么 |
| `exitCode` | 进程退出码，附带 `error` 字段说明断言为什么失败 |
| `target` / `executor` | 在哪台机器、用哪种方式。这两项决定了这条记录能证明什么 |
| `risk` | 风险级别，用于事后核对审批是否该存在 |
| `startedAt` / `durationNs` | 真实时间轴，RTO 的原始数据 |
| `previousHash` / `hash` | 链 |

没有"操作人"字段。人由 shell 历史、CI 的触发者、变更单记录；审批闸门的签字人会进 `meta.approval.N.by`。v0.4 加了 Ed25519 分离签名（`drrehearsal sign`，`openssl` 可验，不是 cosign 兼容格式），v0.5 加了带外签名的审批票据。

## 哈希链怎么算

```text
hash = SHA-256( JSON(record with hash="") )
```

计算时把自身的 `hash` 字段清空，其余字段（包括 `previousHash`）全部参与。第一条记录的 `previousHash` 是空字符串。

这带来两个性质：

- 改任何一条记录的内容 → 这条的 `hash` 对不上。
- 删掉中间一条 → 后一条的 `previousHash` 对不上。

`drrehearsal verify <run-id>` 会按文件名顺序重算整条链，返回**第一条**对不上的记录：

```text
$ drrehearsal verify 20261213-214012-9f3c
ok  evidence chain intact  /var/lib/drrehearsal/evidence/20261213-214012-9f3c
```

```text
$ drrehearsal verify 20261213-214012-9f3c
002-switch.json: record modified (hash mismatch)
```

这不能证明"是谁跑的"，但能证明"这份记录自写出后没有被改过"。对审计场景来说，这通常是第一个问题。

## 报告与证据的关系

`drrehearsal report <run-id> --html out.html` 生成的是**摘要**，不是证据本身：

- 摘要回答"这次演练过了没有、RTO 多少、哪步失败"。
- 证据回答"具体执行了什么、输出是什么、有没有被改过"。

报告里会印出证据目录路径。归档时两者一起走：HTML 给人看，JSON 给机器和审计复核。

HTML 报告是单文件：内嵌 CSS、零 JavaScript、零外部资源。十年后打开它，不需要联网，不需要装任何东西。

## 一个真实的审计对话

> **审计**：你们今年做过容灾演练吗？
>
> **你**：做过，Q3 一次 MySQL 主库切换，Q4 一次同城站点切换。
>
> **审计**：怎么证明？
>
> **你**：这是两次演练的报告和证据目录。报告里有 RTO 42.7 秒、RPO 0 秒，操作步骤、执行人所在团队、每步的命令和输出都在 JSON 里。`drrehearsal verify` 可以重算哈希链，确认记录没有被改过。
>
> **审计**：RPO 0 是怎么来的？
>
> **你**：从 `SHOW REPLICA STATUS` 的 `Seconds_Behind_Source` 读的，正则提取，原始输出在 `005-measure-rpo.json` 里。

最后一句是关键：**每个结论都能回到原始输出**。这是日志做不到的，也是 Excel 台账做不到的。

## 边界

诚实说明它不做什么：

- **哈希链本身不防蓄意重算**。有 root 权限的人可以重算整条链。签名能发现"链被截断或换了链头"，但拿不到私钥就伪造不了签名；外部时间戳仍未做，签名的时刻仍由本机时钟决定。
- **不证明执行者身份**。签名证明的是"某把私钥的持有者"，不是"某个真人"；带外审批把姓名和公钥指纹绑在一起，但指纹对应谁，取决于变更委员会的登记。
- **不替代监控**。证据证明"切换动作执行且验证通过"，不证明"业务在接下来 24 小时都健康"。
- **不自动上传**。证据留在你指定的目录，怎么归档由你决定（对象存储、工单附件、合规系统）。

## 目录与保留

一次演练一个目录，天然适合按保留策略归档：

```bash
# 归档到对象存储
aws s3 cp --recursive ~/.drrehearsal/evidence/20261213-214012-9f3c \
  s3://dr-evidence/2026/Q4/mysql-failover/

# 或者只留报告，证据按合规要求保留
drrehearsal report 20261213-214012-9f3c --html Q4-mysql-failover.html
```

SQLite 索引可以随时重建（`drrehearsal list` 依赖它，但删掉不影响证据）。这也是为什么索引和证据分开存：一个是便利，一个是事实。
