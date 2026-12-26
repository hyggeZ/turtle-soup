# RabbitMQ 草稿质检

作者提交草稿后，主站先确认身份、参数和额度，再把任务持久化到 PostgreSQL。异步请求收到 HTTP 202 后即可查询自己的任务。模型响应、报告解析和结果保存由后台执行。现有同步接口仍可供直接调用。

```mermaid
sequenceDiagram
    participant W as 网页编辑器
    participant A as Gin 主站
    participant P as PostgreSQL
    participant Q as RabbitMQ
    participant C as 质检 Worker
    W->>A: 提交草稿和幂等键
    A->>P: 同事务登记任务并扣额度
    A-->>W: 202 和任务 ID
    C->>P: 查询待投递任务
    C->>Q: 持久消息，只带任务 ID
    Q-->>C: Publisher Confirm
    Q->>C: 消费任务
    C->>P: 领取租约，模型完成后写入报告
    C-->>Q: 手动 ACK
    W->>A: 查询自己的任务状态
    A-->>W: 排队中、检查中、报告或简要错误
```

## 投递与恢复

- 一个 PostgreSQL 任务行同时保存任务状态和待投递信息。提交后唤醒本机投递器，定时扫描负责补投。RabbitMQ 不可用期间 PostgreSQL 仍保留已受理任务，服务重连后扫描未过期任务。
- `Idempotency-Key` 按作者隔离。相同键和相同草稿返回已有任务，变化后的草稿复用同一键会返回冲突。同步与异步共用数据库日额度。真正再次调用模型的重试也占用额度。
- 数据库租约与尝试编号对消费去重并限制旧执行结果写回。任务处于完成态时，后续重复消息可以直接确认。模型请求与数据库提交无法处在同一事务，若进程在二者之间中断，模型调用可能发生重试。
- 主站最多受理 24 个有效的在途任务。每个主站启动 3 个消费协程，同步和异步请求共用 3 个模型名额。租约 25 秒，任务等待名额和单次模型调用共用 12 秒预算，最多 3 次执行。3 分钟后不再开始执行过期任务。报告保留 30 分钟，终态清除草稿。清理任务不依赖 RabbitMQ 连接。
- 单人主持、真人房间和题目社区的请求仍走各自原有入口。环境变量未配置时，草稿检查继续使用同步路径。

## 本地运行

```powershell
docker compose -f compose.yaml -f compose.middleware.yaml up -d db rabbitmq
$env:RABBITMQ_URL = 'amqp://turtle:turtle_mq_dev@127.0.0.1:5674/'
go run ./cmd/server
```

先按 README 设置 PostgreSQL 和模型配置。本地 Compose 的 RabbitMQ 端口只映射到环回地址。不同数据库使用各自的 RabbitMQ 虚拟主机。运行中的阶段可通过 Prometheus 的 `turtle_stage_duration_seconds` 查看 `ai.qa.publish`、`ai.qa.wait`、`ai.qa.claim`、`ai.qa.slot`、`ai.qa` 和 `ai.qa.settle`。OpenTelemetry 会记录后台任务的消费链路，HTTP 请求链路单独记录提交和状态查询。

浏览器提交 `POST /api/soups/qa` 时携带 `Prefer: respond-async` 和 `Idempotency-Key`。启用队列后回 HTTP 202，轮询 `GET /api/soups/qa/jobs/:id`。只允许提交作者查询。任务 ID、报告和状态接口都不会将草稿公开。

## 复跑对照

创建新的 `turtle_perf_qa_queue` 测试数据库和专用 `turtle_e2e` RabbitMQ 虚拟主机。压测只接受环回地址。模型固定等待 200 ms，不发生真实模型调用。

```powershell
$env:E2E_DATABASE_URL = 'postgres://<测试账号>:<测试密码>@127.0.0.1:<端口>/turtle_perf_qa_queue?sslmode=disable'
$env:E2E_RABBITMQ_URL = 'amqp://<测试账号>:<测试密码>@127.0.0.1:<端口>/turtle_e2e'
node e2e/run.js --queue-performance
```

各测 12 次正式请求和 2 次预热。HTTP 返回耗时包括完整读取响应。异步完成耗时包含 25 ms 间隔的查询。脚本核对实际报告和 Prometheus 的排队记录。这个对照用于衡量交互的受理与完成时间，不用于估算生产吞吐。

| 测量阶段 | 同步 P50/P95（ms） | 异步 P50/P95（ms） |
| --- | ---: | ---: |
| HTTP 返回 | 233.73 / 313.22 | 22.65 / 144.36 |
| 拿到完整报告 | 233.73 / 313.22 | 303.50 / 478.85 |

本机 PostgreSQL、RabbitMQ 和固定等待 200 ms 的模型下，两组正式请求与预热都成功。异步组的消息投递、等待、领取、落库各记录 14 次，包含预热。另一轮测得同步和异步的 HTTP 返回 P50 分别为 225.12 ms 和 35.79 ms。异步受理较早返回，完整报告仍经过投递、消费和轮询。这些数字只反映固定的本地模拟负载。
