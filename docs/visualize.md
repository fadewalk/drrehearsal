# 把 YAML 画出来

剧本首先是给引擎读的，其次是给 review 的人读的。但审批会上没人愿意逐行看 YAML，他们只想知道三件事：会碰哪些系统、按什么顺序、失败会怎样。

这三个问题都能从同一份 AST 直接生成，不需要人来画，也就不会画错。

## 两条命令

```bash
drrehearsal plan drills/mysql-failover.yaml                     # 文本计划
drrehearsal plan drills/mysql-failover.yaml --format mermaid     # 流程图
drrehearsal plan drills/mysql-failover.yaml --format mermaid-seq # 顺序图
```

输出是纯文本 Mermaid。GitHub、GitLab、飞书文档、Obsidian 都原生渲染，不需要装任何插件，也不需要图床。贴进 PR 描述或变更单，评审的人直接看。

## 流程图：这次演练会发生什么

<img src="/screenshots/plan-flow.png" alt="MySQL 主库切换的流程图" width="560">

一张图里有四层信息：

- **phase 分块**：preflight（灰）、switch（橙）、verify（蓝），颜色区分"检查"和"真变更"
- **每个节点自带元数据**：目标系统与传输方式（`old-primary (ssh)`）、风险等级、是否需要审批、断言是什么、是否测 RPO
- **两条终态**：绿的是 PASSED，红的是 ROLLED BACK
- **失败路径是实线之外的虚线**：preflight 任一步失败直接 ABORTED，生产一次都没碰；switch 或 verify 失败才走逆序回滚

最后一条是整个产品最核心的语义，也是评审时最该被看见的东西——**闸门失败和变更失败是两种完全不同的后果**。YAML 里它们只差一个 `preflight:` 缩进，图上必须一眼能分开。

## 顺序图：谁被碰了几次

<img src="/screenshots/plan-sequence.png" alt="MySQL 主库切换的顺序图">

顺序图回答的是另一个问题：**哪些系统会被动、一个系统在一个 phase 里被调用几次**。

变更评审最常问的就是这个。图上 `old-primary` 只出现两次（检查一次、fence 一次），`new-primary-sql` 出现三次（三个断言），一看就知道爆炸半径。断言作为返回箭头标在每条调用后面，不用翻文档去对。

## 图不会比执行更乐观

两个渲染器和引擎吃的是同一个 `spec.Drill`。文档里没有的步骤，图上不会出现；文档里写了 `rollback` 为空，回滚节点上就会标"无 rollback 的步骤会被跳过"。

这条约束是刻意的：如果图画得比实际执行漂亮，它就会变成一种欺骗。所以渲染器不做任何推断、不补全步骤、不美化失败路径。

## 它不替代什么

- 不替代 `validate`：图能画出来不代表文档合法，语法和引用校验仍然只有 `validate` 做
- 不替代 `plan` 文本：文本里有每步的完整命令和超时，图只放摘要
- 不替代真实演练：图证明"打算怎么做"，证据链才证明"确实这么做了"

## 关于让 AI 写剧本

图是给人和 AI 共用的中间语言。让模型直接产出 YAML 风险很高——一条命令写错就是生产事故。可行的闭环是：

1. 模型读系统清单，产出 `plan --format mermaid` 能渲染的草案
2. 人看图，确认爆炸半径和顺序对不对
3. `validate` 卡住结构错误，`plan` 卡住环境变量缺失
4. 真正的闸门是 preflight 和审批，不是模型的自信

图的第一个读者是人，第二个读者才是模型。
