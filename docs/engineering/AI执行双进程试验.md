# AI 执行双进程试验

主站保留登录与权限、对局快照、历史选取、判词复核和结案事务。新增的 `cmd/ai-runtime` 负责执行百炼请求，返回模型输出、模型名、Token 和供应商耗时。草稿质检也使用这条执行路径。两个运行模式共用同一个百炼 HTTP 实现和原有的判词校验。

```mermaid
flowchart LR
    Web["网页"] --> Main["主站<br/>权限、配额、提示词、通关"]
    Main -->|gRPC / Protobuf| Runtime["AI 执行进程<br/>百炼密钥、HTTP 请求"]
    Runtime -->|HTTPS| Qwen["百炼"]
    Main --> DB[("PostgreSQL")]
```

- 主站继续持有游戏状态。执行进程无需连接 PostgreSQL，只在服务端构造供应商地址和鉴权头。
- 本次 gRPC 以本机环回地址监听。调用模型需要两个进程共同持有的 `AI_RUNTIME_TOKEN`。令牌不转发给百炼。
- 单人判定和草稿质检继续沿用原有请求截止时间。客户端取消可传到模型调用。执行服务不可用时由主站返回现有的 AI 错误，其他 API 继续使用原来的业务路径。

## 本地运行

先准备 PostgreSQL，按 README 中的方式给主站设置 `DATABASE_URL`。新开两个终端，每个终端设置相同的 `AI_RUNTIME_ADDR` 和 `AI_RUNTIME_TOKEN`。地址示例为 `127.0.0.1:18086`。令牌建议用 32 字节随机值的十六进制编码，两个进程的值必须一致。

```powershell
$env:AI_RUNTIME_ADDR = '127.0.0.1:18086'
$env:AI_RUNTIME_TOKEN = '<同一个随机令牌>'
```

只在运行执行器的终端里配置 `DASHSCOPE_API_KEY`，可选 `QWEN_MODEL`、`QWEN_BASE_URL`。

```powershell
go run ./cmd/ai-runtime
```

另一个终端运行主站。

```powershell
go run ./cmd/server
```

主站未配置 `AI_RUNTIME_ADDR` 时，仍可直接调用百炼。

## 单机部署与回滚

已有 `deploy/release.sh` 接受 `turtle-ai-runtime` 作为同版本的可选产物。首次切换前，先按常规单进程发布流程把它和 `turtle-server`、`turtle-admin`、`turtle-ai-eval`、`web.tar.gz` 一起发布。双进程后续发版会检查新旧版本都带有可执行的执行器。这样失败时可以用同一个 `current` 链接恢复两个进程。

执行器的 Linux 构建示例适用于 amd64 主机。将生成的二进制随该版本的其他产物上传。

```sh
mkdir -p .local
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -mod=readonly -o .local/turtle-ai-runtime ./cmd/ai-runtime
```

在服务器上保留已有的 `/etc/turtle-soup/ai.env`，其中设置 `DASHSCOPE_API_KEY`、可选的 `QWEN_BASE_URL` 和 `QWEN_MODEL`。新文件 `/etc/turtle-soup/ai-runtime-client.env` 的属主为 root，权限为 `0600`，保存环回地址和两个进程共用的随机令牌。首次创建可以在服务器本机运行下面的命令，已有文件时命令会退出。

```sh
sudo install -d -m 0700 /etc/turtle-soup
sudo sh -c '
  umask 077
  set -C
  token=$(openssl rand -hex 32) || exit 1
  printf "AI_RUNTIME_ADDR=127.0.0.1:18086\nAI_RUNTIME_TOKEN=%s\n" "$token" > /etc/turtle-soup/ai-runtime-client.env
'
```

从项目根目录安装执行器。先启动并检查它的就绪状态，再启用主站的覆盖配置。

```sh
sudo install -m 0644 deploy/turtle-soup-ai-runtime.service /etc/systemd/system/turtle-soup-ai-runtime.service
sudo systemctl daemon-reload
sudo systemctl start turtle-soup-ai-runtime.service
sudo systemctl is-active turtle-soup-ai-runtime.service

sudo install -d -m 0755 /etc/systemd/system/turtle-soup.service.d
sudo install -m 0644 deploy/ai-runtime.conf /etc/systemd/system/turtle-soup.service.d/ai-runtime.conf
sudo systemctl daemon-reload
sudo systemctl restart turtle-soup.service
```

执行器使用独立的动态系统账号。主站覆盖配置只注入地址和调用令牌，并清除百炼配置。`ExecStartPost` 运行带鉴权的 gRPC 就绪检查，核对端口、令牌和模型配置。它不发起计费请求。主站对执行器使用弱依赖，执行器停止时真人房间和社区仍可继续服务。发布中执行器或主站探活失败时，两个进程会尝试随 `current` 链接回退。[systemd 启动后检查](https://freedesktop.org/software/systemd/man/latest/systemd.service.html#ExecStartPost=) · [systemd 依赖关系](https://www.freedesktop.org/software/systemd/man/256/systemd.unit.html#Wants=)

需要回到单进程时，先撤下覆盖配置，重载并重启主站，再停止执行器。主站会从原来的 `ai.env` 读取百炼配置。

```sh
sudo mv /etc/systemd/system/turtle-soup.service.d/ai-runtime.conf /etc/systemd/system/turtle-soup.service.d/ai-runtime.conf.disabled
sudo systemctl daemon-reload
sudo systemctl restart turtle-soup.service
sudo systemctl stop turtle-soup-ai-runtime.service
```

## 验证方法

- `go test ./internal/aiexec ./internal/agent ./internal/puzzleqa ./cmd/server` 覆盖执行请求、令牌、取消和兼容行为。
- 浏览器回归按单进程和双进程分别执行。`E2E_AI_RUNTIME=1` 启动两个进程，并调用和 systemd 一致的 `-check`。执行器使用模拟 Qwen，主站只收到 gRPC 地址和服务间令牌。先验证执行器停机期间的社区、房间和 AI 接口，再重启执行器，检查原主站能否恢复 AI 质检。
- `go test ./internal/aiexec -run '^$' -bench '^BenchmarkModelRuntimeTransport$' -benchmem -cpu=1 -benchtime=350ms -count=5` 对照直接执行和本机 gRPC 的增量开销。

## 测试记录

在 Windows 本机，使用同一个内存模型替身。环回 gRPC 已预热，计入认证元数据、Protobuf 编解码和 TCP 往返。测试只计执行接口耗时。

| 路径 | 耗时中位数 | 分配量中位数 |
| --- | ---: | ---: |
| 进程内直接执行 | 19.61 ns/op | 0 B/op |
| 环回 gRPC | 105.27 µs/op | 12,770 B/op |

同一分支的 Go 全量测试与 `go vet` 通过。单进程和双进程各跑过 25 项浏览器测试。双进程测试通过本地模型替身验收主持、通关复核和质检。停止 AI 执行器后，主站和社区返回 200，草稿质检返回 503。真人房间可以创建、加入和开局，主持人能从后端快照读到玩家提交的问题。

## 2026-12-03 部署接入验收

| 验收 | 结果 |
| --- | --- |
| 单进程、双进程全量浏览器回归 | 各 25 项通过，用时分别为 37.1 s 和 43.1 s。用时包含整套浏览器操作和测试环境波动。 |
| AI 进程停机与恢复 | 停机时社区和大厅返回 200，草稿质检返回 503，真人房间能完成创建、加入、开局和提问。重启 AI 后，原主站约 1.02 s 恢复草稿质检 200。这是模拟模型的一次本机观测。 |
| 带鉴权的执行器探活 | Windows 实际二进制验收通过。正确令牌通过，错误令牌被拒绝，停机后约 5.12 s 退出。期间模型替身收到 0 次请求。Linux amd64 产物也通过探活和错令牌拒绝检查。 |
| 发版与自动回滚 | WSL 发布夹具 11 项全部通过，覆盖旧包兼容、产物缺失、启动顺序、执行器故障、主站探活失败和恢复上一版本。夹具使用真实文件操作与发布锁，systemd、HTTP 和数据库由替身模拟。已有单进程发版夹具也通过。 |
| 配置与代码检查 | WSL 的 `systemd-analyze verify` 解析服务配置通过。Go 全量测试与 `go vet` 通过。CI 已配置单、双进程两个浏览器任务。 |

沿用同一内存模型替身和五轮本机微基准，进程内执行中位数为 18.26 ns/op，gRPC 环回中位数为 120.95 µs/op，五轮范围为 69.64–151.75 µs/op，分配量中位数为 12,832 B/op。初次试验的环回中位数为 105.27 µs/op，两次范围有重叠。这里测量的是本机传输开销。要判断接入改动是否影响延迟，还需要在同一轮交替测量两个版本。

本轮用模拟模型验收功能和故障恢复，实际服务状态仍以对应部署环境的验收为准。两份发版夹具的本地路径为 `.local/release-ai-runtime-fixture.sh` 和 `.local/release-ai-compat-fixture.sh`。
