# 签名、审批与可审计性

证据链证明记录没有被改过，但它有两个说不清的地方：**这份链是不是跑完的那一刻的样子**，以及**是谁决定跑的**。签名回答第一个，多人审批回答第二个。

## 证据链管到哪一步

`drrehearsal verify` 逐条重算哈希，任何一条记录被改动都会被发现——因为后一条记录里存着前一条的哈希。

但它看不出**链被截断**：删掉最后两条记录，剩下的链依然自洽。这不是实现缺陷，是哈希链本身的边界，任何"只验链"的工具都有同样的问题。

签名补上这个缺口：签的不是某一条记录，而是 `(记录条数, 链头哈希, 剧本身份)`。少一条记录，条数变了；换一条记录，链头变了。两个都会让签名失效。

## 生成密钥

```bash
drrehearsal keygen
# private key  ~/.drrehearsal/drrehearsal.key  (0600)
# public key   ~/.drrehearsal/drrehearsal.key.pub
# fingerprint  3f6a91c2d0b84e17
```

Ed25519，PKCS#8 PEM。私钥写在用户目录、权限 0600，不随仓库走——一把钥匙对应一台执行机，而不是一个项目。

公钥可以随便发：贴进工单、写进 runbook、打印出来贴显示器。核对身份用指纹，16 个字符，电话里念一遍就够。

## 签名一次演练

```bash
drrehearsal sign 20261214-153535-567d --signer 文总
# signed  …/evidence/20261214-153535-567d/signature.sig
#         3 records, head 6031b4e71d74…
#         by 文总 at 2026-12-14 15:35:35 CST
```

`sign` 会先跑一遍链校验。**链本身不自洽就拒绝签名**——给一条已经被改过的链盖章，等于把篡改变成"有签名的事实"，比不签更糟。

签名目录里会多出四个文件：

| 文件 | 用途 |
| --- | --- |
| `signature.sig` | 完整签名文件（manifest + 公钥 + 签名），`verify` 读它 |
| `signature.sig.manifest` | 被签名的那串字节，原样保存 |
| `signature.sig.bin` | 原始签名字节 |
| `signature.sig.pub` | 公钥 PEM |

后三个是为了**不装这个工具也能验**。

## 校验

```bash
drrehearsal verify 20261214-153535-567d
# ok  evidence chain intact  …/20261214-153535-567d
# signature present  文总  3 records  head 6031b4e71d74…
#                    self-consistent, not anchored: pass --pub <key.pub> to verify identity
```

带信任锚：

```bash
drrehearsal verify 20261214-153535-567d --pub ~/.drrehearsal/drrehearsal.key.pub
# signature verified  文总  3 records  head 6031b4e71d74…  (3f6a91c2d0b84e17)
```

这两种输出的区别是刻意的：不带 `--pub` 时，用的是签名文件里自带的公钥，只能证明**文件自洽**；任何人都能重新生成一对密钥、重签一份伪造的链，所以那不叫验明身份。只有你手上那把公钥才能做这个判断。

不装 `drrehearsal` 也能验：

```bash
openssl pkeyutl -verify -pubin -inkey signature.sig.pub \
  -rawin -in signature.sig.manifest -sigfile signature.sig.bin
# Signature Verified Successfully
```

`openssl` 通过说明**字节和签名匹配**；它是否代表你信任的那个人，仍然取决于你从哪拿到 `signature.sig.pub`。

## 签名覆盖什么

覆盖：

- 记录条数与链头哈希（截断、追加、替换都会失效）
- 剧本身份（`drill` 名）与 `runId`
- 署名与签名时间

不覆盖：

- 索引数据库（`runs` / `steps` 表）——它只是目录，事实在证据里
- 证据目录之外的任何东西
- 署名本身的可信度。`--signer` 是一个标签，不是身份认证；身份由公钥负责

::: tip 先把公钥发出去
签名的价值来自"别人手上有你的公钥"。演练当天才生成密钥、当天才发公钥，等于自证。团队应该提前把公钥指纹写进 runbook。
:::

## 多人审批

高风险步骤可以要求不止一个人签字：

```yaml
- id: promote-standby
  phase: switch
  risk: high
  approval: true
  requiredApprovals: 2
  run: promote --to standby
```

`approval: true` 默认一个人；`requiredApprovals: 2` 要求两个**不同**的名字。执行时逐个询问：

```text
? Approval 1/2 for promote-standby: 提升备节点 — your name: alice
? alice approves promote-standby: 提升备节点? [y/N]: y
  [switch] 提升备节点   approved by alice (1/2)
? Approval 2/2 for promote-standby: 提升备节点 — your name: bob
? bob approves promote-standby: 提升备节点? [y/N]: y
  [switch] 提升备节点   approved by bob (2/2)
```

同一个人输两次会被拒绝：

```text
error  approval 2/2: "alice" already approved this step; approvers must be distinct
```

签字落在证据里，不是只打在屏幕上。`000-promote-standby.json` 的 `meta` 会长这样：

```json
{
  "approvals": "2",
  "approval.1.by": "alice",
  "approval.1.at": "2026-12-14T07:35:35Z",
  "approval.2.by": "bob",
  "approval.2.at": "2026-12-14T07:35:35Z"
}
```

`--approver alice,bob` 可以把名字预填进去，减少现场打字；`--yes` 会跳过所有审批门（CI 和 dry-run 用），跳过的门在证据里没有 `approvals` 字段，事后看得出来。

::: warning 它防什么，不防什么
同一台终端上，一个人完全可以输入两个名字。这个机制防的是**误操作**和**一个人独自决定生产变更**，不是合谋。真正的职责分离需要带外身份（审批系统、OTP、SSO），那属于 v0.5 的审批服务，不是命令行能做实的。
:::

## 一次演练的完整动作

```bash
drrehearsal run drills/mysql-failover.yaml     # 跑，签字进证据
drrehearsal verify <run-id>                    # 验链
drrehearsal sign <run-id> --signer 文总         # 盖章
drrehearsal export <run-id>                    # 打成一个可交付的 zip
```

导出包里带着公钥、签名、清单和 `verify.sh`，收到的人不需要装 `drrehearsal` 就能验。见[控制台与导出包](/console)。
