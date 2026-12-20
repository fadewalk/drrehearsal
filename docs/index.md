---
layout: home

hero:
  name: drrehearsal
  text: 容灾演练即代码
  tagline: 一次容灾切换写成版本化的 YAML，跑出实测的 RTO / RPO，留下逐条哈希链接的证据链。单个 Go 二进制，不装 Agent，不用先建数据库。
  image:
    src: /screenshots/report.png
    alt: drrehearsal 生成的单文件 HTML 演练报告
  actions:
    - theme: brand
      text: 5 分钟跑通
      link: /getting-started
    - theme: alt
      text: 看架构
      link: /architecture

features:
  - icon: 🔁
    title: 演练是真实变更
    details: 不是注故障看反应，而是真的 fence 旧主、提升备库、切流量、再验证业务。每一步都是生产动作，只是被写进了可评审的文件。
  - icon: ⏱️
    title: RTO / RPO 是量出来的
    details: RTO 取第一个 switch 开始到第一个 verify 通过的墙钟时间，包含中间那通电话。RPO 从复制系统读数，测不到就写 not measured，不猜。
  - icon: 🔐
    title: 证据链可自证
    details: 每步一条 JSON，记录原样命令、stdout、stderr、退出码与耗时，并用 SHA-256 逐条链接。drrehearsal verify 能指出第一条被改过的记录。
  - icon: 🔌
    title: 六个原语接所有系统
    details: ssh、http、sql、local、manual、winrm。Oracle Data Guard 是 ssh + sql，F5 切换是 http，Ceph 降级是 ssh，K8s 排水是 local + kubectl。
  - icon: 🧯
    title: 失败会自己往回走
    details: 任一步失败或 Ctrl-C，引擎按逆序撤销"实际尝试过"的步骤。回滚不问审批、用独立 context，保证取消中的演练也能恢复现场。
  - icon: 📦
    title: 一个文件，零依赖
    details: 交叉编译到 Linux / macOS / Windows，纯 Go SQLite 不需要 cgo。报告是单文件 HTML，内嵌样式、零 JS，可以直接附进变更单归档。
  - icon: 🖊️
    title: 签字可以带外
    details: 票据绑死剧本的 SHA-256，审批人在自己的机器上签名；运行机只认变更委员会登记的「姓名 + 指纹」，气隙环境也能做实职责分离。
  - icon: 🖥️
    title: 控制台只读，角色分明
    details: viewer 看运行与报告，auditor 才能看链校验和原始证据；不开令牌只许回环访问，每个请求都写审计日志。
  - icon: 🚦
    title: 上线门禁与可观测性护栏
    details: drrehearsal policy 按窗口、最近一次结果、RTO 目标、verify 步骤、签名与 guard 判定最近的演练历史，不满足就卡住流水线；guard 可以只写一条 Prometheus 断言，错误率超标就拒绝切流。
---

<div class="dr-strip">
  <a href="./getting-started"><strong>5 分钟跑通</strong><span>下载二进制、跑第一个 hello 演练</span></a>
  <a href="./transports"><strong>接入你的系统</strong><span>MySQL、Oracle、F5、Ceph、K8s、AD 怎么落到六个原语</span></a>
  <a href="./evidence"><strong>看懂证据链</strong><span>审计要的不是日志，是可复核的记录</span></a>
</div>

## 它回答的问题

混沌工程问的是：**这个组件坏掉时，系统会怎样？** 输出是一次发现。

容灾演练问的是另一件事：**我们能不能在承诺的时间内把生产切到另一端，不丢数据，并且向审计证明做过？** 输出是一份完成的变更记录。

这两个问题共享词汇，但工具链几乎不重叠。Chaos Mesh、ChaosBlade、LitmusChaos 把第一个问题做得很好，对第二个问题没有概念；能回答第二个问题的是商业灾备产品，六位数起，且默认你买了它的复制栈。

中间那层——从"Word 里的切换手册 v3 最终版"到"凌晨两点有人照着敲命令"之间的东西——长期是空的。drrehearsal 就是补这一层。

<div class="dr-term">
<div class="dr-term-bar"><i></i><i></i><i></i><span>~/drills</span></div>
<pre><span class="dim">$</span> <span class="cmd">drrehearsal run drills/mysql-failover.yaml</span>
run       20261213-214012-9f3c
drill     mysql-primary-failover (MySQL 主库故障切换)
  <span class="key">[preflight]</span> 备库复制延迟在阈值内        <span class="ok">✓</span>  1.2s
  <span class="key">[switch]</span>    隔离旧主库，杜绝脑裂        <span class="ok">✓</span>  12.4s
  <span class="key">[switch]</span>    提升备库为可写主库          <span class="ok">✓</span>  8.1s
  <span class="key">[verify]</span>    新主库可写                  <span class="ok">✓</span>  310ms
  <span class="key">[verify]</span>    复制位点已追平              <span class="ok">✓</span>  420ms
  <span class="key">[verify]</span>    从复制状态读取 RPO          <span class="ok">✓</span>  210ms
<span class="rule">────────────────────────────────────────────────────────────</span>
status    <span class="ok">PASSED</span>
RTO       42.7s  (target 5m0s)  <span class="ok">[met]</span>
RPO       0s     (target 30s)   <span class="ok">[met]</span>
steps     6/6 passed
evidence  ~/.drrehearsal/evidence/20261213-214012-9f3c
</pre>
</div>

## 和相邻工具的分工

| | drrehearsal | Chaos Mesh / ChaosBlade / Litmus | 商业灾备（DRCC、IStorM DR、Dell DRA） |
|---|---|---|---|
| 回答的问题 | 能不能切、切完怎么证明 | 某个组件坏了会怎样 | 能不能切，带厂商支持 |
| 核心动作 | 真实的切换变更 | 故障注入 | 复制 + 切换，绑定自家复制栈 |
| 覆盖环境 | VM、数据库、存储、网络、K8s、人工 | 以 Kubernetes 为主 | 厂商的复制链路 |
| 输出 | 哈希链证据，自包含 | 实验结论 | 审计报告，厂商锁定 |
| 成本 | 免费 | 免费 | 六位数起 |

它们不冲突：用混沌工具找薄弱点，用 drrehearsal 练恢复并把证据归档。

## 从哪里开始

1. [快速开始](/getting-started)：跑通 hello 演练，再看一个 Kubernetes 排水。
2. [架构](/architecture)：剧本、引擎、传输层怎么分层，为什么这样分。
3. [接入矩阵](/transports)：你手上的 Oracle、F5、Ceph、K8s 分别落在哪个原语。
4. [剧本规范](/drill-spec)：字段、阶段语义、断言、变量展开。
5. [证据链](/evidence)：审计到底看什么，哈希链怎么校验。

> 当前版本 v0.7，文档格式 `drrehearsal.dev/v1alpha1`，在 alpha 线内保持向后兼容。版本以 GitHub Releases 为准。
