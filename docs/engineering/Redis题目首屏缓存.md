# Redis 题目首屏缓存

匿名用户反复打开题目社区时会读取相同的首屏。PostgreSQL 原查询需要取最近 20 道题，并分别统计点赞、收藏、评论数。Redis 保存这份公共响应，PostgreSQL 保存最新的列表版本。登录态、筛选、翻页、题目详情、汤底和判定依据继续走原来的数据库查询。

## 读取和失效

- 主站先从 PostgreSQL 读取一个版本行，再用该版本读取 Redis。未命中、超时或缓存内容无效时回源。成功回源后可以写入缓存，键的保留时间为 30 秒。Redis 读写阶段各有 25 ms 预算，超时后不在同一次请求内重试。
- 发布、编辑、删除、后台隐藏和恢复，以及点赞、收藏、评论的变动，都与新列表版本在同一个数据库事务提交。即使旧请求跨过提交时刻才回填，它也只能写到旧版本键。新请求读取新版本后不会使用旧键。Redis 掉线时，后台下架也可以正常生效。
- 初始库关闭版本更新。首次开启 Redis 配置时，PostgreSQL 等待进行中的列表写入完成，然后同时开启版本追踪和分配新版本。已经开启的库会继续跟踪版本，避免关闭其中一个主站的缓存时影响另一个实例。每次相关写入会增加一次短的版本行更新。
- 后台运行日志记录 Redis GET/SET 时间及命中、未命中、回源标记。Prometheus 可以按阶段计数；需要看缓存返回体验时以客户端耗时为准。

## 对照测试

Windows 主机，18 个逻辑 CPU，Go 1.26.5、PostgreSQL 16.15 和 Redis 7.4.11。两组使用同一个隔离数据库、相同 HTTP 响应和 Gin 请求链路，PostgreSQL 连接池上限 16。数据库中有 500 道题，首屏 20 道题各有 128 次点赞、128 次收藏和 128 条评论。按档位对每组先预热再正式发出 300 次请求，每档 3 轮。两种模式交替顺序，报告的是三轮中位数。两组共 5,400 次正式请求，无 HTTP 错误。

| 并发 | PostgreSQL RPS | Redis RPS | PostgreSQL P95 | Redis P95 |
| ---: | ---: | ---: | ---: | ---: |
| 1 | 179.90 | 240.48 | 9.54 ms | 8.29 ms |
| 4 | 815.56 | 1,196.90 | 7.58 ms | 4.88 ms |
| 16 | 1,610.57 | 2,545.36 | 14.16 ms | 10.54 ms |

在 4 并发这一档，RPS 增长约 46.8%，P95 下降约 35.6%。完整列表 SQL 从 2,700 次降至 19 次，Redis 组另执行了 2,700 次轻量版本查询。19 次完整查询集中在 Redis 组第一轮串行测试，该轮 P95 为 57.63 ms，已有结果无法区分超时、未命中或其他原因。数据覆盖固定的公开首屏热读场景。持续写入、缓存冷启动、数据库版本行锁争用及不同机器的效果需要单独测量。

## 复跑

本地启动缓存后，将 `REDIS_URL` 设置为 `redis://127.0.0.1:6381/0` 并启动 Go 主站。

```powershell
docker compose -f compose.yaml -f compose.middleware.yaml up -d db redis
$env:TEST_DATABASE_URL = 'postgres://<测试用户>:<测试密码>@127.0.0.1:<端口>/<测试数据库>?sslmode=disable'
$env:TEST_REDIS_ADDR = '127.0.0.1:6381'
go test ./internal/forum -run '^(TestPublicFeedRedisCoherence|TestEnablePublicFeedWaitsForExistingWrite)$' -count=1 -v

$env:PUBLIC_FEED_HTTP_LOAD = '1'
go test ./internal/forum -run '^TestPublicFeedRedisLoad$' -count=1 -v
```

一致性测试覆盖匿名冷热命中、登录态与筛选绕过、所有列表写路径、Redis 故障回源、下架后的旧键回填和损坏缓存内容。压测打印 `FEED_LOAD_RESULT` JSON，包含每轮 RPS、P50/P95/P99、完整首屏查询次数和版本查询次数。
