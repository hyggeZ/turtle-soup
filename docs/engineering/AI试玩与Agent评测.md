# AI 试玩、任务恢复与公开题库检索

创作工作台新增 **AI 试玩**。作者提交当前草稿快照后，模拟玩家只看汤面和标题，生成三个问题和一个初始猜测。主持分别作答并校验猜测，最后附上独立草稿质检。作者可以离开页面、回来查看报告，并确认已读。试玩用于发现有待人工核对的问题，报告中的模型判词和审题意见不会自动修改草稿。

```mermaid
flowchart LR
    A[作者提交草稿] --> B[盲测计划]
    B --> C[主持逐问判定]
    C --> D[还原校验]
    D --> E[草稿质检]
    E --> F[作者查看报告]
    B & C & D & E --> P[(PostgreSQL 检查点)]
    P --> G[租约到期后接手未提交步骤]
```

创作 Harness 的短工具任务和试玩共享模型适配、身份和业务工具。试玩的工作线程独立于 HTTP 连接；在完成一个步骤后用租约代次提交检查点。重启后，工作线程重新认领过期租约，从最后一次已提交的步骤继续。发生在模型答复和检查点提交之间的中断可能让该步骤再次调用模型。旧工作线程、取消或重试前的代次无法覆盖新状态。同一账号和幂等键只能指向同一份草稿。浏览器按任务读取进度，后台只展示脱敏状态。

任务快照及报告为作者私有。游客和其他账号无法通过任务编号读取内容。工作线程提交最终报告时清空草稿快照，取消时移除草稿及报告内容，任务保留窗口为七天。模拟玩家的模型请求不传汤底、事实表或分级提示。主持复用已有判词校验及通关复核。各阶段的 Token 字段只统计返回用量的调用，独立质检调用的用量不在现有报告内。

判词的输出被截断或未通过校验时，该问答或还原标为「未判定」，接着处理后续步骤。未判定的问答不进入主持历史。草稿质检输出无效时，报告保留已确认的证据并注明缺失项。临时网络错误走有上限的重试，盲测计划无法生成时可从任务页继续未完成步骤。

试玩质检只报告最需要优先检查的一项，复用已有的审题接口格式和报告校验。发布前审题继续使用原有的完整检查提示词。

界面结构参考 Codex app-server 的会话、运行和条目，以及 DeepSeek Harness 的可恢复会话、持久事件和工具边界。作者侧采用任务列表与步骤视图，管理员看到运行摘要。界面复用本项目现有 Vue 组件和视觉样式。 [Codex app-server](https://github.com/openai/codex/blob/main/codex-rs/app-server/README.md) · [DeepSeek Harness 架构](https://github.com/deepseek-ai/deepseek-harness/blob/master/docs/architecture.md)

| 模块 | 职责 |
| --- | --- |
| `internal/playtest` | 盲试玩流程、私有任务、认领租约、检查点和 HTTP 接口 |
| `internal/creator/reference_index.go` | 基于 PostgreSQL 的公开题面向量索引，按版本和模型空间隔离 |
| `cmd/index-public-references` | 批量、增量构建公开题面向量 |
| `cmd/ai-eval` | 主持、多法官、Token 预算、试玩和检索的可重复评测 |
| `experiments/eino`、`experiments/langgraph` | 框架候选的独立测试 |

## 框架取舍

| 候选 | 适合的问题 | 本项目验证与决定 |
| --- | --- | --- |
| Go + PostgreSQL | 固定步骤、业务鉴权、代次隔离、短流程恢复 | 主线实现。真实 PostgreSQL 仓库测试覆盖断点、旧 worker 回写、取消和幂等；业务数据和任务状态由同一 Go 服务管理。 |
| Eino | Go 内编排，支持分支、检查点和人工中断 | 固定 v0.9.23 做了原型。重新构建图后，使用同一检查点接着跑，已完成节点调用数仍为 1。原型的检查点是内存替身；生产部署仍需实现持久存储与权限。若将来出现较多动态分支，优先复评这个 Go 方案。 |
| LangGraph / LangChain | 带持久状态的图编排，或快速组装模型与工具 | 已有 Python 离线原型验证结果回传、拒绝未知工具和预算退出。本轮未把 Python 服务加入主站。 |
| Google ADK | 需要较通用的 Agent 生命周期、会话和受控委派 | 官方能力和接入成本评审。当前只有一条明确的试玩流程，暂未做生产接入。 |
| CrewAI Flows | Python 的状态流程、流程持久化和人工反馈 | 官方能力和接入成本评审。适合编排原型，现阶段 Go 主站跨进程接入的收益有限。 |

资料：[Eino 检查点手册](https://www.cloudwego.io/docs/eino/core_modules/chain_and_graph_orchestration/checkpoint_interrupt/) · [LangGraph 图编排](https://docs.langchain.com/oss/python/langgraph/graph-api) · [Google ADK 会话](https://google.github.io/adk-docs/sessions/session/) · [CrewAI Flows](https://docs.crewai.com/en/concepts/flows)

## RAG 与 Embedding 配置

公开题库建立独立的向量召回。查询先分别得到关键词和语义排名，再用 RRF 合并前五条。语义搜索独立于最近 200 题的关键词窗口，能够从已建索引的较早公开题中取回没有关键词命中的题。初期 PostgreSQL 用归一化向量内积精确扫描，后续是否采用 pgvector 或近似索引由题量和延迟数据决定。题被隐藏、删除或编辑后，查询时会按最新可见性和版本过滤。向量服务或索引不可用时回退关键词。

Embedding 只收录公开标题和截断的汤面。语义查询只使用作者明确填写的公开检索词。适配器支持兼容 `/embeddings` 的服务。可先选百炼 `text-embedding-v4`，按量跑小批量对照，再决定使用额度。项目现有数据库即可保存向量。 [百炼 Embedding 兼容接口](https://www.alibabacloud.com/help/en/model-studio/embedding-interfaces-compatible-with-openai)

```powershell
# 主站与索引命令使用同一组 EMBEDDING_BASE_URL、EMBEDDING_MODEL、EMBEDDING_API_KEY。
# DATABASE_URL 指向需要建索引的数据库。先应用迁移。
go run ./cmd/index-public-references -limit 75
go run ./cmd/index-public-references -limit 75 -apply
go run ./cmd/ai-eval retrieval
go run ./cmd/ai-eval retrieval -embedding
```

第一条只预览候选数量，`-apply` 才调用供应商并写入向量。重新运行只处理缺失或版本变化的公开题。检索评测 v2 有 18 段原创题面及 22 条查询，其中 21 条有相关性标注，1 条为无相关项。记录 Recall@5、MRR@5、无关查询返回、回退次数和 P95。一条无相关查询仅供冒烟。

2026-12-07 用百炼华北2的 `text-embedding-v4` 完成真实向量对照。连通测试返回 HTTP 200 和 1,024 维向量。沿用同一指纹的 18 段原创题面、22 条查询，当轮在本地使用内存索引进行精确相似度检索和融合，向量请求包含百炼网络耗时。 [关键词原始报告](evidence/2026-12-07-retrieval-keyword.json) · [百炼检索原始报告](evidence/2026-12-07-retrieval-embedding-v4.json)

| 路径 | Recall@5 | MRR@5 | 无关查询有结果 | 向量回退 | 查询 P95 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 关键词 | 62.7% | 0.631 | 0/1 | — | 低于本轮计时分辨率 |
| 关键词与向量融合 | 100.0% | 0.873 | 1/1 | 0/22 | 306 ms |

21 条有标注查询中，9 条 Recall@5 上升，12 条持平。唯一的无关查询在融合后返回了 5 道题；要评估拒答能力，需要扩大无关查询集。这个小样本测的是检索指标，线上数据库开销和真实题库效果仍待验证。

## 真实主持评测记录（2026-12-07）

[原始预算对照](evidence/2026-12-07-host-budget.json)包含同两道原创故事，固定人工历史，每轮 19 个判定步骤。两档在同一 `Qwen3.8-Flash-Next` 学校网关、同一提示词 v8、同一题集指纹上各运行两次。每档共 38 个判定操作，实际是同 19 步重复两次。

| 条件 | 与标注一致 | 输出截断 | 正确还原通过 | 两轮总 Token | 两轮各自 P95 |
| --- | ---: | ---: | ---: | ---: | --- |
| 原输出预算 | 26/38 | 12/38 | 2/4 | 35,432 | 1.060 s、0.956 s |
| 最少 900 输出 Token | 36/38 | 2/38 | 4/4 | 39,011 | 2.705 s、2.674 s |

准确判定比例从 68.4% 到 94.7%，截断次数少 10 次，记录的 Token 用量增加 10.1%。两次 900 档均在同一歧义题超出上限。高档通过的非正确还原共评估 8 次，未出现误通关。题集很小、包含重复，结果用来归因和决定灰度验证，并不估计线上全体题目准确率。

[首轮双法官对照](evidence/2026-12-07-host-judge.json)在旧预算下为单法官 13/19、加入盲审 12/19，P95 由 1.095 s 到 1.447 s。[逐例预算探针](evidence/2026-12-07-host-truncation-probe.json)确认了部分问题在低上限产生 `finish_reason=length`。新适配器拒绝截断输出，保留此次 Token 用量，评测报告区分截断和业务校验失败。RPC 边界仍以原有无效输出错误兼容旧客户端。

```powershell
go run ./cmd/ai-eval host -mode fixed -judges baseline -output-floors 0,900 -trials 2
go run ./cmd/ai-eval host -mode fixed -judges both -trials 1
go run ./cmd/ai-eval playtest
go run ./cmd/ai-eval playtest -synthetic
```

服务器发布新版后，可在模型执行进程的环境按供应商配置 `QWEN_MIN_OUTPUT_TOKENS=900`。先按本记录的成本和延迟对照确认预期。命令使用原创夹具，调用真实模型会计费。

学校网关的试玩兼容探针中，原请求返回 `finish_reason=length`，用完 1,800 个输出 Token 且正文为空。同一个汤面只增加 `reasoning_effort=none` 后返回了可校验的计划，使用 92 个输出 Token。两次是单样本的故障定位。兼容该参数的模型可设置 `CREATOR_REASONING_EFFORT=none` 控制创作编排与盲测计划。也可在相应模型执行进程设置 `QWEN_REASONING_EFFORT=none` 用于主持和审题。双进程模式下两项分别配置。参数未设时请求保持原行为。

试玩的两道原创题联调中，旧流程在首次无效后中止。接通推理参数并允许部分结果后，两道题的三个判词与猜测校验都完成，完整版审题提示词的输出都未通过校验，报告如实注明缺失。学校网关的请求名是 `Qwen3.8-Flash-Next`，部分主持响应的 `model` 字段为 `Qwen4-35B-A3B`。原始报告保留了配置名及有回传的模型名。 [初次严格流程](evidence/2026-12-07-playtest-strict.json) · [部分结果复测](evidence/2026-12-07-playtest-full-review-prompt.json)

改用试玩专用质检提示后，以两条新编的演示样例冒烟。两条都生成判词与还原，并返回作者可看的报告。展签样例的六步全部有效，用时 1.39 s。打印机样例用时 1.18 s，质检未通过格式校验，其余五步有效，页面会提示人工检查。不同题集和提示词的耗时仅供联调参考。 [演示样例报告](evidence/2026-12-07-playtest-synthetic.json)

可用于简历的写法：**对接真实模型并建立可复现的主持评测，在 2 道原创题、19 步各重复两轮的固定回放中，将预算截断从 12/38 降至 2/38，判词匹配从 26/38 提升至 36/38，同时记录延迟与 Token 开销。**
