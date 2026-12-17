# 接入矩阵

容灾演练最容易被"支持多少种系统"绑架。drrehearsal 的答案是：**不支持系统，支持六种把命令送出去的方式**。

| 原语 | 触达的东西 |
|---|---|
| `ssh` | Linux / Unix 主机，以及主机上的一切：数据库 CLI、中间件脚本、存储厂商 CLI、自研工具 |
| `winrm` | Windows 主机：域控、SQL Server、IIS、Exchange、文件服务，openSSH 默认不开的那半边 |
| `http` | 云 API、GSLB / DNS、Kubernetes Ingress、服务网格、业务健康检查、Webhook |
| `sql` | 数据层证明：新主可写吗、复制追平了吗、行数对得上吗 |
| `local` | 逃生舱：`kubectl`、`aws`、`govc`、任何二进制、任何脚本 |
| `manual` | 只有人能确认的事：机房控制台、NOC 电话、业务签字 |

一个断言可以检查结果，但**接入方式只有这六种**。这不是能力缺失，是维护成本的边界。

## ssh：最通用的那一个

几乎所有数据中心里的系统，最终都暴露一个 shell。Oracle 的 `sqlplus`、Ceph 的 `ceph`、Keepalived 的 `systemctl`、厂商存储的私有 CLI，都是"一条命令"。

```yaml
targets:
  db-host:
    executor: ssh
    host: ${DB_HOST}
    user: ops
    port: 22
    privateKeyFile: ~/.ssh/id_ed25519

steps:
  - id: demote-ceph-mon
    phase: switch
    target: db-host
    run: ceph osd set noout && systemctl stop ceph-mon@$(hostname -s)
    rollback: systemctl start ceph-mon@$(hostname -s) && ceph osd unset noout
    expect:
      contains: "marked"
```

边界与坑：

- **每次执行是一条独立会话**，不保留 `cd`、`export`。需要在同一环境里跑多步，就写成一条命令或用 `bash -lc '...'`。
- **默认校验主机密钥**。未知主机会被拒绝，不会"首次连接先信一下"。实验机可以用 `insecureSkipHostKey: true` 放行，但这条会写进证据。想钉死一台机器就用 `hostKeyFingerprint: SHA256:…`，它优先于 known_hosts。
- 命令里的 `$` 会被远端 shell 解释，需要本机展开时用 `$$` 或写进环境变量。

## winrm：Windows 的那半边

企业容灾里最难的不是 Linux——那边你有 SSH、有 Ansible、有一堆脚本。难的是 Windows：域控、SQL Server 见证盘、IIS 前端、业务真正在用的文件共享。这些机器默认不给你 shell。

```yaml
targets:
  dc02:
    executor: winrm
    host: 10.20.0.12
    user: DOMAIN\drill
    password: ${WINRM_PASSWORD}
    https: true
    insecureSkipTLSVerify: true

steps:
  - id: promote-witness
    phase: switch
    target: dc02
    run: |
      $w = Get-SqlWitnessInfo -ClusterName "BOS-CLUSTER"
      if ($w.State -ne 'Up') { throw "witness not up: $($w.State)" }
```

边界与坑：

- **`run` 里是 PowerShell，不是 cmd。** 多行脚本、`throw`、对象管道都按 PowerShell 语义走。
- **脚本用 `-EncodedCommand` 传递。** 引号套引号、换行、中文都不会在半路被打散——这条路绕开的是 cmd.exe、WinRM 和 PowerShell 三层解析。
- **端口默认 5985（HTTP）/ 5986（HTTPS）。** 猜错端口产生的超时，看起来和防火墙问题一模一样。
- **证书校验是要管的。** 自签证书的机房很常见，`insecureSkipTLSVerify` 能过，但 `plan --format json` 会把 `tls-insecure` 标出来，方便在变更单里被看见。

## http：控制面的事实标准

GSLB 切流量、云厂商切可用区、服务网格摘节点、特性开关降级——这些动作的官方入口都是 HTTP。

```yaml
targets:
  gslb:
    executor: http
    baseURL: https://gslb.internal/api/v1
    headers:
      Authorization: Bearer ${GSLB_TOKEN}

steps:
  - id: shift-traffic
    phase: switch
    target: gslb
    method: POST
    path: /pools/primary/members
    body: '{"site":"shanghai-b","weight":100}'
    rollback: |
      curl -fsS -X POST -H "Authorization: Bearer ${GSLB_TOKEN}" \
        -d '{"site":"shanghai-b","weight":0}' ${GSLB_BASE_URL}/pools/primary/members
    expect:
      status: 200
      jsonPath:
        "$.status": "ok"
```

HTTP 步骤的回滚写成 shell 命令（通常是 `curl`），因为在引擎里用 `local` 执行。这不是偷懒：恢复动作往往不是"同一个接口反向 payload"，可能是另一个接口、另一个站点、甚至要先查一次再决定。

这里有一个刻意的安全设计：**HTTP 步骤回滚时，引擎会清空原请求的 Method / Path / Body**，绝不会把切换请求再发一次。

边界与坑：

- 只支持同步请求，不支持长轮询和 WebSocket。
- 默认不重试。切换类操作重试可能造成二次切换，宁可失败让人看。
- `jsonPath` 用点号路径，数组用 `$.items.0.status`。

## sql：证明数据层真的好了

"服务起来了"和"数据能写"是两件事。SQL 原语用来做后者：查 `read_only`、查复制位点、查行数。

```yaml
targets:
  new-primary-sql:
    executor: sql
    driver: mysql          # 或 postgres
    dsn: ops:${MYSQL_PASSWORD}@tcp(${NEW_PRIMARY_HOST}:3306)/mysql

steps:
  - id: verify-writable
    phase: verify
    target: new-primary-sql
    run: SELECT @@read_only
    expect:
      equals: "0"
```

查询结果会被渲染成 TSV 再交给断言，所以 `equals` / `contains` / `regex` 都能用。多行结果保留换行。

边界与坑：

- 只支持 `mysql` 和 `postgres` 两个驱动。Oracle 走 `ssh` + `sqlplus`，不是 SQL 原语。
- 一条 step 一条语句，不支持多语句事务。
- DSN 里的密码请用 `${VAR}`，不要写进 Git。

## local：逃生舱

有些事只能在引擎所在的机器上做：`kubectl`、`aws`、`govc`、自研发布工具。

```yaml
targets:
  kubectl:
    executor: local
    workDir: /opt/drills
    env:
      KUBECONFIG: /etc/kubernetes/admin.conf
```

Kubernetes 排水就是一个完整的 `local` 演练：`kubectl drain` 是 switch，`kubectl get pods -o wide` 是 verify，`kubectl uncordon` 是 rollback。

边界与坑：

- `local` 的权限就是引擎进程的权限。不要用 root 跑演练，给专用账号和 sudoers 白名单。
- 跨平台：Linux / macOS 用 `sh -c`，Windows 用 `cmd /C`。
- 这是最容易被滥用成"什么都往里塞"的原语。能用 `ssh` 就别用 `local`——至少在审计时，"在哪台机器上执行的"是明确的。

## manual：承认有些事只能人做

机房拔线、NOC 打电话、业务方确认订单恢复——这些不是技术动作，但它们是演练的一部分，而且经常是 RTO 的大头。

```yaml
steps:
  - id: confirm-business
    phase: verify
    target: noc
    approval: true
    run: "确认订单成功率恢复到基线，NOC 签字"
```

执行到这里会暂停并打印步骤名，等人回车。`--yes` 会自动通过（CI 用），报告里会记录这一步的耗时——它会计入 RTO。

## 云原生与传统的同一套模型

编排引擎不区分环境：同一份 `Drill`，同一套 `preflight → switch → verify → rollback` 阶段语义，同一条证据链。差别只在 target 背后选哪种原语。

| 环境 | 计算 / 控制面 | 流量 | 数据与证明 |
|---|---|---|---|
| 传统机房 | `ssh` 进虚拟机 / 物理机；`winrm` 进 Windows；`local` 调 `govc` 等 CLI | `http` 调 F5 / GSLB；用 `dig`（`local`）验证解析 | `ssh` 调 `sqlplus` / 数据库 CLI；`sql` 原语读 MySQL / PostgreSQL 证明读写与复制位点 |
| 云原生 | `local` + `kubectl`（每个 target 一份 `KUBECONFIG`）做节点排水、扩容、滚动发布 | `http` 调云 GSLB / DNS / Ingress；`kubectl patch` 切 Service 后端 | 托管库同样用 `sql` 做读侧证明；`expect.prometheus`、Pod 就绪数、PDB 都是断言 |

云原生没有另一套 DSL，也不需要在二进制里塞 client-go 或各家云 SDK：`kubectl`、`aws`、`curl` 都是命令，`local` 和 `http` 已经能触达。真遇到只有 SDK 才能表达的操作，再考虑加原语；在那之前它只是新命令。

收敛也走同一套：`waitFor` 让 preflight / verify 步骤在时间窗内反复检查，滚动更新、GSLB 生效、复制追平都不用写 `sleep` 猜时间。示例 08 的探针与 Pod 数、示例 09 的 OPEN 状态和 MRP 进程都用了它。

两份对照示例：[Kubernetes 双集群跨区切换](https://github.com/fadewalk/drrehearsal/blob/main/examples/08-k8s-multi-cluster-failover.yaml) 与 [Oracle Data Guard 主备切换](https://github.com/fadewalk/drrehearsal/blob/main/examples/09-oracle-dataguard-switchover.yaml)。

## 真实系统怎么映射

| 系统 | 原语组合 | 关键动作 |
|---|---|---|
| MySQL 主从 | `ssh` + `sql` | `systemctl stop mysqld` → `STOP REPLICA; RESET REPLICA ALL; read_only=OFF` → `SELECT @@read_only` |
| Oracle Data Guard | `ssh` + `sql` | `ALTER DATABASE COMMIT TO SWITCHOVER TO STANDBY`（sqlplus）→ 查 `V$DATABASE.OPEN_MODE` |
| PostgreSQL 流复制 | `ssh` + `sql` | `pg_ctl promote` → `SELECT pg_is_in_recovery()` |
| Redis 主从 / Sentinel | `ssh` + `http` | `redis-cli -p 26379 SENTINEL failover mymaster` → 查 `SENTINEL get-master-addr-by-name` |
| Kafka | `ssh` | `kafka-topics --describe` 查 ISR，`kafka-leader-election` 切 leader |
| RabbitMQ | `http` | management API `/api/queues` 查队列，`/api/nodes` 查节点 |
| F5 GTM / LTM | `http` | iControl REST `POST /mgmt/tm/sys/failover`，或改 pool member 权重 |
| LVS / Keepalived | `ssh` | `systemctl stop keepalived`，用 `ipvsadm -Ln` 验证 |
| DNS / GSLB | `http` | 改解析记录或权重，用 `dig` 做 verify（`local`） |
| VMware vSphere | `http` + `local` | vCenter REST 或 `govc vm.migrate`，查 HA 准入控制 |
| Ceph | `ssh` | `ceph osd set noout` → 停 mon/osd → `ceph -s` 验证 |
| Kubernetes | `local` + `kubectl` | `kubectl drain` → `kubectl get pods -o wide` → `kubectl uncordon` |
| 对象存储 / 云 | `http` | 切桶策略、改路由、查健康端点 |
| 存储阵列 | `ssh` | 厂商 CLI（如 `symcli`、`ontap`），切完后查阵列状态 |
| Windows 主机 | `winrm` | `Enable-PSRemoting` 后直接跑 PowerShell：重启服务、切见证、查复制 |
| 机房 / 人工操作 | `manual` | 现场确认、签字、电话 |

这张表里没有一个需要"写一个 connector"。它们的差异在命令里，不在传输方式里。

## 为什么不做连接器生态

每加一个连接器，就要维护：认证方式、API 版本、错误码、分页、限流、超时、字段变更、厂商弃用。这条路的终点是"支持 200 个系统，每个都只有作者用过"。

Ansible 用模块解决了这个问题，代价是 3000 个模块；Terraform 用 provider 解决了，代价是每个 provider 一个仓库。drrehearsal 的选择是：**核心小到能读完，逃生舱宽到能装下一切**。

代价是用户要自己写命令。这是有意的取舍——写命令的人知道自己在切什么，点按钮的人不一定。

## 凭据与权限

- 所有凭据走环境变量展开，不写进剧本。
- 建议为演练建专用账号：能停服务、能改权重、不能删库。
- SSH 优先密钥，私钥路径支持 `~`。
- HTTP token 放在 `headers` 里，通过 `${VAR}` 注入。
- SQL 的 DSN 同样走环境变量。

演练账号的权限边界，本身就是容灾方案的一部分：如果演练账号能删库，那它也能在演练里删库。
