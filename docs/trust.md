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

::: warning 终端上的名字只是便利
同一台终端上，一个人完全可以输入两个名字。终端签字防的是**误操作**和**一个人顺手把生产变更点了**，不是合谋。要防合谋，得让签字发生在另一个人的机器上——这就是下一节。
:::

## 带外审批：票据、签名、信任清单

v0.5 把签字搬出了运行机。流程分四步，每一步都留下可以独立检查的东西：

```bash
# 1. 申请人给一个闸门开票据（不需要私钥）
drrehearsal approve request examples/07-two-person-approval.yaml \
  --step promote-standby --by 文总 --out ticket.json

# 2. 每位审批人在自己的机器上签同一张票据
drrehearsal approve sign ticket.json --key ~/.drrehearsal/alice.key \
  --name alice --out alice.json
drrehearsal approve sign ticket.json --key ~/.drrehearsal/bob.key \
  --name bob --out bob.json

# 3. 变更委员会把姓名和公钥指纹登记进信任清单（这一步不在运行机上）
#    alice 9c32d45fe808e0a5
#    bob   5eaed20836f69457

# 4. 运行机只验签，不弹提示
drrehearsal run examples/07-two-person-approval.yaml \
  --approval alice.json --approval bob.json --trust approvers.txt
```

票据长这样，没有秘密，可以走聊天工具或工单：

```json
{
  "version": "drrehearsal.dev/approval-ticket/v1",
  "drill": "two-person-rule",
  "specDigest": "5249f5bed146…（整份 YAML 的 SHA-256）",
  "step": "promote-standby",
  "stepName": "提升备节点",
  "requestedBy": "文总",
  "requestedAt": "2026-12-14T08:21:12Z",
  "expiresAt": "2026-12-15T08:21:12Z",
  "nonce": "…"
}
```

审批文件是 `票据 + 审批人 + 时间 + 公钥 + Ed25519 签名`。运行前 `LoadSet` 逐项检查：签名、票据版本、**剧本文件的 SHA-256**、过期时间、姓名是否在信任清单、指纹是否匹配、同一步骤是否重复签名。任何一项不对，整次运行在开跑前就停：

```text
error: alice.json: key 9c32d45fe808e0a5 does not match the fingerprint registered for "alice" (0000000000000000)
error: alice.json: approval: ticket is for drill 5249f5bed146…, not the file being run
error: signed approvals do not cover this drill: promote-standby needs 2, has 1
```

签字进证据时多两个字段：

```json
{
  "approvals": "2",
  "approval.1.by": "alice",
  "approval.1.at": "2026-12-14T08:21:16Z",
  "approval.1.key": "9c32d45fe808e0a5",
  "approval.1.via": "ticket",
  "approval.2.by": "bob",
  "approval.2.key": "5eaed20836f69457",
  "approval.2.via": "ticket"
}
```

`approve verify` 可以在开跑前单独检查一遍；不通过就不必占变更窗口：

```bash
drrehearsal approve verify --drill examples/07-two-person-approval.yaml \
  --trust approvers.txt alice.json bob.json
# ok  promote-standby  2/2  alice, bob
```

### 它证明了什么

- 签名由某把具体私钥做出，覆盖这张票据的全部字段
- 票据绑定的是一份**逐字节相同**的剧本文件；改一个注释都会让票据失效
- 签字发生在过期时间之前
- 这把钥匙的指纹，被信任清单映射到这个名字

### 它证明不了什么

- **信任清单本身谁改得动。** 如果运行者能编辑 `approvers.txt`，他就能把自己的钥匙登记成任何人。清单必须由运行者之外的人维护，或者以只读方式下发；工具无法替你判断一个本地文件的写入权限归谁。
- **姓名背后的真人。** 清单是"姓名 → 指纹"的映射，不是 SSO 身份。指纹对应的是哪个人，是变更委员会登记时的责任。
- **票据不是一次性的。** 票据在有效期内可以给同一份剧本的多次运行使用（工具不维护全局使用登记）。要一次一票，就缩短 TTL，或把票据当作一次变更窗口的授权，而不是一次执行的授权。
- **离线机器的时钟。** 过期判断用运行机的本地时间；时钟不准，有效期就不准。

`--yes` 与 `--approval` 互斥：自动通过意味着跳过闸门，不能和"我带了签名"一起用。带外审批没有引入 OIDC / OTP 服务；那需要身份提供方和网络，属于 v0.6 的可选审批服务。现在这版能在气隙环境里工作：票据和签名文件都是普通 JSON，U 盘拷过去也能验。

## 跨工具证明：in-toto 证明导出

前面那些签名和证据链都是 drrehearsal 自己的格式。想让不认识本工具的校验器也能判断"这次演练真的跑过、结果是什么"，用 `export --format in-toto`：

```bash
drrehearsal export <run-id> --format in-toto --out attestation.json
drrehearsal export <run-id> --format in-toto --key ~/.drrehearsal/drrehearsal.key --out attestation.dsse.json
drrehearsal verify-attestation attestation.dsse.json --pub ~/.drrehearsal/drrehearsal.key.pub
```

产出是 in-toto Statement v1：

- `subject`：`drrehearsal-run/<run-id>`，digest 是证据链头哈希（它承诺了前面每一条记录）
- `predicateType`：`https://drrehearsal.dev/attestation/v1`
- `predicate`：run id、剧本名、状态、起止时间、RTO/RPO、步骤数、链头与记录数、证据签名信息、confidence / assumptions / compliance

带 `--key` 时外面套一层 DSSE 信封（`payloadType: application/vnd.in-toto+json`，Ed25519 对 PAE 签名，`keyid` 是公钥指纹），可以交给读取 in-toto Statement / DSSE 的通用工具消费；不带 `--key` 就是一条未签名的 Statement。`verify-attestation` 对信封必须给 `--pub`：`keyid` 只是标签，签名验过才算数。

和别的签名一样，这层证明有边界：它证明"这份证据链的摘要被某把钥匙签过"，不证明链里的步骤真的在目标系统上发生过——那要靠证据链、目标侧日志和评审共同支撑。

## 一次演练的完整动作

```bash
drrehearsal run drills/mysql-failover.yaml     # 跑，签字进证据
drrehearsal verify <run-id>                    # 验链
drrehearsal sign <run-id> --signer 文总         # 盖章
drrehearsal export <run-id>                    # 打成一个可交付的 zip
drrehearsal export <run-id> --format in-toto --key ~/.drrehearsal/drrehearsal.key  # 跨工具的 in-toto 证明
```

导出包里带着公钥、签名、清单和 `verify.sh`，收到的人不需要装 `drrehearsal` 就能验。见[控制台与导出包](/console)。
