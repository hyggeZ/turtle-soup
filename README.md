# 多人海龟汤

用 Go、Vue 和 PostgreSQL 构建的海龟汤社区。支持题目发布与互动、真人主持的共探和竞答房间，以及 Qwen 主持的单人模式。玩家可提出是非问题并提交私有还原。作者可以补充私有判定依据，并在发布前让 AI 检查草稿。

## 文件树

```text
cmd/server/         Go 服务入口
cmd/admin/          本地管理员设置命令
cmd/ai-eval/        AI 判定评测命令
cmd/ai-runtime/     可选的独立模型执行进程
internal/account/   注册、登录与会话
internal/forum/     汤题、互动与用户资料
internal/room/      房间与对局规则
internal/agent/     AI 主持与单人对局
internal/harness/   创作模型工具调用与预算
internal/creator/   创作技能与公开题面检索
internal/playtest/  作者私有试玩与任务恢复
internal/aiexec/    百炼 HTTP 执行与内部 gRPC 通信
internal/puzzletruth/ 作者确认的题目事实与通关要点
internal/puzzleqa/   发布前草稿试玩质检
internal/qaqueue/    RabbitMQ 质检任务的投递与消费
internal/hosteval/   长局回放、评测判分和原创题集
internal/admin/     账号、内容和运行日志管理
internal/telemetry/ 请求日志、阶段统计与 Prometheus 指标
internal/observability/ OpenTelemetry 导出与链路传播
internal/profiling/ Go 进程性能剖析
migrations/         PostgreSQL 建表 SQL
web/src/components/ 按首页、社区、房间、单人、后台等模块分目录
web/src/styles/     当前页面样式与通用控件
docs/项目规划.md     功能与界面规划
docs/design/ui/    当前网页静态设计图
docs/engineering/  按 agent、room、community、platform 划分的工程记录
deploy/            服务器部署脚本与配置
e2e/               浏览器端到端回归
compose.yaml        本地数据库
compose.middleware.yaml  可选的 Redis 与 RabbitMQ
```

按功能查找[工程记录与测试方法](docs/engineering/README.md)。管理员在 `/admin/harness` 打开[性能分析](docs/engineering/agent/Harness性能诊断.md)，可按技能查看耗时和调用轨迹。

## 快速运行

需要 Go、Node.js 和 Docker Desktop。在项目根目录启动本地数据库：

```sh
docker compose up -d
```

启动后端（PowerShell）：

```powershell
$env:DATABASE_URL = "postgres://turtle:turtle_dev@127.0.0.1:5434/turtle?sslmode=disable"
go run ./cmd/server
```

另开终端启动网页：

```sh
cd web
npm install
npm run dev
```

游戏入口为 `http://127.0.0.1:5173/`，后台入口为 `http://127.0.0.1:5173/admin`。运行后端测试：`go test ./...`。

单人 AI 主持和草稿检查需要在启动后端前设置 `DASHSCOPE_API_KEY`。可用 `QWEN_MODEL` 选择模型，或用 `QWEN_BASE_URL` 指定百炼华北2工作空间的兼容接口地址。忘记配置密钥时，真人主持和题目社区仍可使用。

也可以[单独运行或部署 AI 执行进程](docs/engineering/agent/AI执行双进程试验.md)，由它持有百炼配置。

发布或编辑题目时可以打开创作工作台，后台的 `/admin/harness` 提供创作任务轨迹。设置 `CREATOR_ENABLED=true` 后，主站使用支持 Function Calling 的百炼模型执行创作任务。玩家可以在单人房查看推理笔记及作者已确认的分级提示。操作指引、资源配置和评测命令见[创作助手与 Agent Harness](docs/engineering/agent/创作助手与AgentHarness.md)。

创作工作台的 **AI 试玩** 支持后台续跑及恢复。[试玩验收、RAG 配置与评测数据](docs/engineering/agent/AI试玩与Agent评测.md)说明了操作路径、模型预算对照和向量索引构建方法。

启动后端时会按版本执行建表与升级脚本。用本地命令初始化或重设超级管理员 `king`：

```powershell
$env:SUPER_ADMIN_PASSWORD = "设置你的密码"
go run ./cmd/admin
Remove-Item Env:SUPER_ADMIN_PASSWORD
```

后台可创建普通账号；超级管理员还可创建管理员。管理员只能管理普通账号，超级管理员可以管理管理员和普通账号。

后台的“运行日志”展示最近请求、各阶段耗时和日志文件占用。日志默认写入 `.local/logs/`，可通过 `LOG_DIR` 修改目录；请求与数据库查询不会记录正文、Cookie 和 SQL 参数。

OpenTelemetry、Prometheus、Go pprof 和压测用法见[运行观测与性能诊断](docs/engineering/platform/运行观测与性能诊断.md)。

可选中间件的启动方法见 [Redis 题目首屏缓存](docs/engineering/community/Redis题目首屏缓存.md) 和 [RabbitMQ 草稿质检](docs/engineering/agent/RabbitMQ草稿质检.md)。
