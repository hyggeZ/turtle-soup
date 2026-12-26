# 创作助手与 Agent Harness

发布与编辑题目使用同一个创作工作台。作者可以从空白草稿构思新题、检查现有草稿、查找公开参考或拟定三档提示。助手返回建议、可审阅的建议稿及实际检索到的引用。作者确认后，建议才填入编辑器，发布走现有校验和版本控制。

管理后台提供独立入口 `/admin/harness`。管理员可以筛选最近的运行，查看每个模型与工具步骤的状态和耗时。Token 用量来自创作编排模型的响应，单独的质检模型和向量服务用量需要查看各自的账单或遥测。后台任务轨迹存储模型名、工具名、状态、运行时间和请求 ID，草稿正文、参数、模型内容和检索结果只在当前任务上下文中使用。

控制台的[性能分析](Harness性能诊断.md)按技能展示成功任务的 P50、P95 和最慢五条记录。进入详情可查看工具与模型的实测起点。旧记录保留累计估算标识。

创作工作台另有 **AI 试玩**，为可离开页面并在后台续跑的私有任务。后台同时提供试玩运行摘要。任务检查点与原始评测记录见 [AI 试玩、任务恢复与公开题库检索](AI试玩与Agent评测.md)。

## 界面与验收

登录后从“发布题目”或自己作品上的“编辑题目”进入[创作工作台](../../design/ui/agent/README.md)。工作台首次加载只查询助手能力。构思、审查、参考检索、提示和试玩均由作者主动发起。切换技能时会保留当前页面内的输入和结果，离开编辑器前请注意尚未发布的内容不会持久化。检查点保存的是试玩任务，查看以往报告不会覆盖当前编辑器。

运行 `npm --prefix web test` 验证草稿差异、提示删除、调用耗时和 Token 统计。浏览器测试见 `e2e/creator.spec.js`、`e2e/playtest.spec.js`、`e2e/forum-retry.spec.js` 与 `e2e/journey.spec.js`。使用本地隔离数据库及项目的模型夹具验证请求和界面，不能据此推断线上模型质量。

## 调用关系

```mermaid
flowchart LR
    W[创作工作台] --> C[creator 技能与工具]
    C --> H[Go Harness]
    H --> M[工具调用模型]
    M --> H
    H --> T[工具注册、校验与执行]
    T --> H
    T --> D[当前提交的草稿]
    T --> Q[草稿质检]
    T --> S[公开题面检索]
    H --> P[(运行元数据)]
    P --> A[后台 Harness 控制台]
```

| 目录 | 职责 |
| --- | --- |
| `internal/harness` | 工具调用协议、循环、终止和模型适配 |
| `internal/creator` | 技能、草稿工具、引用校验、公开检索、HTTP 入口和运行记录 |
| `internal/agent` | 单人判定、独立通关复核、分级提示及离线判官候选 |
| `cmd/ai-eval` | 主持策略对照、创作任务冒烟和检索评测 |
| `cmd/catalog-mcp` | 通过 stdio 暴露公开题面工具 |
| `web/src/components/creator`、`admin/HarnessConsole.vue`、`solo/SoloGuide.vue` | 创作、管理和玩家界面 |

## 运行边界

- 技能声明任务步骤和可调用工具。工具名单由服务端生成，每次调用检查 JSON 参数。读取草稿绑定本次提交的快照，工具不接受其他作者的草稿 ID。公开参考只读取仍可见的题目 ID、标题和汤面片段。模型提交的引用 ID 必须来自同一次工具调用的结果。
- PostgreSQL 在短事务中受理任务，每账号同时 1 个，全站同时 6 个，每账号每天 8 个，全站每天 100 个。单个任务最多执行 5 次编排模型调用和 5 次工具，运行期限 45 秒。模型用普通文本结束时，剩余预算允许执行一次无工具的 JSON 整理，最终仍校验字段和引用。累计用量超过 32,000 Token 后停止继续调用。取消请求会传递给工具和模型，运行状态与步骤单独短时写入数据库。
- 短创作助手的草稿正文只在当前请求内保留。刷新会结束当前浏览器请求，应用通过后台轨迹标记取消或中断。30 天以前的运行不显示，有新任务受理时清理。
- 玩家推理笔记按主持原始答复归类，保留问答事件 ID。提示来自作者确认后随题目一同保存的三档文本，开局时冻结在快照。玩家每次请求一个档位，梳理接口只返回自己的对局问答及选中的档位。
- 关键词基线在最近 200 道公开题目的标题和前 600 字汤面上运行。配置并构建公开题面向量索引后，作者明确填写的公开检索词同时走向量召回，结果按 RRF 融合。模型生成的其他查询仍走本地关键词搜索。题目编辑、删除或下架后，检索会过滤旧向量。向量服务故障时回退到关键词。
- 多法官是离线候选。普通提问的第二法官盲审是否有反证、指代不清或“题目没交代”的情况。不一致时评测记为分歧。通关仍按当前证据复核，比较报告同时保留判定质量、错误、Token 和延迟。

DeepSeek Harness 提供的模块式扩展和 Web 入口是设计参考。本项目通过 Go 接口连接模型、工具和运行记录，业务页面使用现有 Vue 组件和权限体系。 [DeepSeek Harness 源码](https://github.com/deepseek-ai/deepseek-harness)

## 运行和评测

本地先启动项目的 PostgreSQL。创作任务默认关闭。启用前在主站环境设置下表配置，重启服务使迁移和新配置生效。

| 资源 | 配置 | 用途 |
| --- | --- | --- |
| 百炼模型 | `CREATOR_ENABLED=true`。双进程用 `CREATOR_API_KEY`，可选 `CREATOR_BASE_URL` 和 `CREATOR_MODEL` | 创作任务需要支持非流式 Function Calling 的模型。单进程可以沿用 `DASHSCOPE_API_KEY`、`QWEN_BASE_URL` 和 `QWEN_MODEL`；未指定模型时默认为 `qwen-plus`。若兼容端点支持 `reasoning_effort`，可通过 `CREATOR_REASONING_EFFORT` 单独配置创作调用的推理强度。双进程主站通过权限受限的配置加载创作专用变量，主持与质检继续走独立执行器。 |
| 中文 Embedding | `EMBEDDING_BASE_URL`、`EMBEDDING_MODEL`、`EMBEDDING_API_KEY` | 可选。使用兼容 `/embeddings` 的供应商，百炼同工作区若有权限可复用 Key。首轮可选 `text-embedding-v4`，单次最多发送 9 个输入。 |
| 公共题库 MCP | `CATALOG_DATABASE_URL` | 可选。给本机 stdio 客户端配置 PostgreSQL 只读账号。工具只需要公开题查询所用列。无模型 API 调用。 |

供应商资料：[百炼 Function Calling](https://www.alibabacloud.com/help/en/model-studio/qwen-function-calling) · [百炼 Embedding 兼容接口](https://www.alibabacloud.com/help/en/model-studio/embedding-interfaces-compatible-with-openai)

```powershell
go run ./cmd/ai-eval retrieval
go run ./cmd/ai-eval retrieval -embedding
go run ./cmd/ai-eval creator -out .local/creator-report.json
go run ./cmd/ai-eval host -judges both -mode both -out .local/host-judges.json
go build -o .local/catalog-mcp.exe ./cmd/catalog-mcp
```

带 `-embedding` 的检索对照、创作评测和主持对照会执行真实模型请求。创作和检索命令使用小型原创夹具，适合冒烟。要做上线结论，应冻结更多独立标注的题，核对引用相关性、误通关、分歧、拒答、成本和延迟。

离线替身的验收包括工具越权、伪造引用、用量与循环上限、向量回退、MCP 发现与调用、作者采纳、管理员权限、玩家主动取提示和汤底隔离。

```powershell
go test ./internal/harness ./internal/creator
npm --prefix web test
npm --prefix web run build
npm --prefix docs/api test
# 运行集成测试前，让 TEST_DATABASE_URL 和 E2E_DATABASE_URL 指向独立测试库。
go test ./...
npm --prefix e2e test -- creator.spec.js
# 已装 Chrome 的机器可以设置 E2E_BROWSER_CHANNEL=chrome。
```

试玩的检查点、租约和恢复验证见 [AI 试玩与 Agent 评测](AI试玩与Agent评测.md)。工具协议见 [MCP stdio 规范](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports)。
