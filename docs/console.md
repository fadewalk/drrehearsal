# 控制台与导出包

命令行是给执行演练的人用的。控制台和导出包是给**不执行演练的人**用的：主管、审计、事故复盘会上那个问"上次切换到底多久"的人。

## 只读控制台

```bash
drrehearsal serve
# console  http://127.0.0.1:8088  (sqlite index, /Users/me/.drrehearsal/evidence)
# read-only; Ctrl-C to stop
```

默认只监听本机。索引来自和 CLI 同一个 `--store`，所以指向 PostgreSQL 就自动是团队共享的历史，不需要另起一份数据。

页面只有几个，都是读：

| 路径 | 内容 |
| --- | --- |
| `/` | 最近的演练，状态、RTO、通过步数 |
| `/runs/<run-id>` | 单次演练：指标、每一步的耗时与证据链接 |
| `/runs/<run-id>/report` | 单文件 HTML 报告，和 `report --html` 同源 |
| `/runs/<run-id>/verify` | 现场重算哈希链，有签名就一并显示 |
| `/runs/<run-id>/evidence/<file>` | 原样返回证据记录（`*.json` / 签名文件） |
| `/compare?a=<run>&b=<run>` | 两次演练的逐个步骤对比 |
| `/healthz` | 探活 |

![控制台里的单次演练](/screenshots/console.png)

只读是设计约束，不是还没做完：能改状态的东西必须留在终端，因为那里才会写证据。控制台里没有按钮能启动、审批或回滚一次演练，POST 一律 405。

对比页把 `drrehearsal diff` 的原样输出嵌在页面里，谁都可以贴一条链接给同事：

![对比两次演练](/screenshots/console-compare.png)

::: warning 没有登录，就别暴露到公网
控制台没有认证，它假设你在本机或内网里看。要跨机器访问，绑 Tailscale/WireGuard 地址，或者在前面放一层带认证的反向代理。把 `--addr 0.0.0.0:8088` 直接挂到公网，等于把证据目录公开。
:::

## 合规导出包

一次演练的证据是一个目录，目录不好交付：拷贝时漏一个文件、压缩时多一层、邮件附件里被改名。`export` 把它打成一个 zip：

```bash
drrehearsal export 20261214-153535-567d
# bundle   20261214-153535-567d-bundle.zip
#          3 records, head 6031b4e71d74…
#          signed by 文总
```

包里的东西：

| 文件 | 内容 |
| --- | --- |
| `README.txt` | 这次演练的身份、结论、怎么验 |
| `report.txt` / `report.html` | 和人看的报告完全一致 |
| `evidence/*.json` | 每一步的原始记录，哈希链完整 |
| `evidence/signature.sig*` | 签名、被签字节、原始签名、公钥（有签名时） |
| `SHA256SUMS` | 包内每个文件的摘要 |
| `manifest.json` | 机器可读的清单：run 元数据、记录数、链头、文件摘要、签名人 |
| `verify.sh` | 一条命令做完摘要校验和签名校验 |

收到包的人不需要 `drrehearsal`：

```bash
unzip 20261214-153535-567d-bundle.zip -d drill && cd drill
sh verify.sh
# digests ok
# Signature Verified Successfully
# bundle verified
```

`verify.sh` 只用到 `sh`、`sha256sum`（macOS 上回落到 `shasum`）和 `openssl`。三个都是操作系统自带的东西。

::: tip 包会拒绝带着坏签名出门
如果签名覆盖的链和目录里的记录对不上，`export` 直接报错，不会导出。一个"带着无法验证的签名"的包，比一个明确标注未签名的包更危险。
:::

导出包证明的是：**这些记录自签署以来一个字节都没变，而且这份链就是签名覆盖的那一份**。它不证明演练做得对——那是剧本和断言的事，报告里有。

## 建议的用法

- 变更单：附 `*-bundle.zip`，评审的人解压后跑一次 `verify.sh`，比看截图可靠。
- 事故复盘：把两次演练的 id 贴进 `/compare`，用链接说话。
- 等保/内审：`manifest.json` 里的记录数、链头、签名人、时间戳，是可以直接抄进证据清单的字段。
