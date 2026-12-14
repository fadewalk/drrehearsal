# 控制台与导出包

命令行是给执行演练的人用的。控制台和导出包是给**不执行演练的人**用的：主管、审计、事故复盘会上那个问"上次切换到底多久"的人。

## 只读控制台

```bash
# 本机看：默认不开认证，只监听回环
drrehearsal serve
# console  http://127.0.0.1:8088  (sqlite index, /Users/me/.drrehearsal/evidence)
# auth     open, loopback only

# 给团队看：两个角色，各一个令牌。写进 0600 的文件，别放进命令行参数——
# 参数在 ps 里对同机所有用户可见。
printf 'viewer %s\nauditor %s\n' "$(openssl rand -hex 16)" "$(openssl rand -hex 16)" \
  > ~/.drrehearsal/console-tokens && chmod 600 ~/.drrehearsal/console-tokens
drrehearsal serve --tokens-file ~/.drrehearsal/console-tokens
# auth     1 viewer, 1 auditor token(s)
# audit    ~/.drrehearsal/console-audit.jsonl
```

默认只监听本机。索引来自和 CLI 同一个 `--store`，所以指向 PostgreSQL 就自动是团队共享的历史，不需要另起一份数据。

页面都是读的，但**能看什么分角色**：

| 路径 | 内容 | viewer | auditor |
| --- | --- | --- | --- |
| `/` | 最近的演练，状态、RTO、通过步数 | ✓ | ✓ |
| `/runs/<run-id>` | 单次演练：指标、每步耗时、审批人、证据链接 | ✓ | ✓ |
| `/runs/<run-id>/report` | 单文件 HTML 报告，和 `report --html` 同源 | ✓ | ✓ |
| `/runs/<run-id>/verify` | 现场重算哈希链，有签名就一并显示 | — | ✓ |
| `/runs/<run-id>/evidence/<file>` | 原样返回证据记录（`*.json` / 签名文件） | — | ✓ |
| `/compare?a=<run>&b=<run>` | 两次演练的逐个步骤对比 | ✓ | ✓ |
| `/logout` | 清掉会话 cookie | ✓ | ✓ |
| `/healthz` | 探活，不需要令牌 | ✓ | ✓ |

![控制台里的单次演练：审批人来自证据记录](/screenshots/console.png)

只读是设计约束，不是还没做完：能改状态的东西必须留在终端，因为那里才会写证据。控制台里没有按钮能启动、审批或回滚一次演练，POST 一律 405。带外审批的签字人、公钥指纹和 `via` 字段直接从证据的 `meta` 读出来，显示在步骤表里——索引丢了也影响不到它。

签名页把链校验和签名放在一起，只对 auditor 开放：

![链与签名校验](/screenshots/console-verify.png)

对比页把 `drrehearsal diff` 的原样输出嵌在页面里，谁都可以贴一条链接给同事：

![对比两次演练](/screenshots/console-compare.png)

## 认证、角色与访问日志

- **不开令牌时只允许回环地址。** `--addr 0.0.0.0:8088` 会直接报错退出，不会默默把证据目录挂到局域网。
- **令牌按角色发。** `viewer` 能看运行、报告、对比；`auditor` 额外能看链校验和原始记录。令牌至少 16 字符，同一个令牌不能挂两个角色。用 `--tokens-file`（每行 `角色 令牌`，文件 0600）而不是 `--token`，避免令牌出现在 `ps` 的输出里；`--token` 留给临时调试。
- **只交换一次。** 浏览器打开 `/?token=…`，服务端种一个 `HttpOnly`、`SameSite=Strict` 的会话 cookie，然后把 `token` 从 URL 里去掉并 302。之后地址栏、截图、`Referer` 里都不会再出现令牌。
- **每个请求进审计。** 指定 `--audit` 或使用默认的 `~/.drrehearsal/console-audit.jsonl`，一行一个 JSON，含时间、角色、方法、路径、来源地址、状态码；401 和 403 也记：

```json
{"time":"2026-12-14T08:32:39Z","role":"viewer","method":"GET","path":"/runs/20261214-162120-c961/verify","remote":"127.0.0.1:58383","status":403}
```

::: warning 令牌是 bearer secret，控制台本身不提供 TLS
令牌等价于密码：谁能读到它，谁就能用那个角色看。跨机器访问请在前面放 TLS 反向代理，或者绑 Tailscale/WireGuard；不要把带令牌的链接贴进公开工单，也不要把它放进截图。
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
