# Ubuntu 原生中间件

`deploy/middleware-native.sh` 用于首次在 Ubuntu x86_64 主机安装本站专用的 Redis、RabbitMQ、Jaeger 与 Prometheus。脚本检查同名服务、配置、软件包和端口是否已存在，并在安装软件包前屏蔽发行版默认服务。Jaeger 从官方发布下载，先验 SHA-256 与配置。脚本只启动本站的中间件单元，并生成待启用的应用覆盖配置。

```sh
sudo bash deploy/middleware-native.sh
```

采样率默认是 `0.1`。临时验收需要全量采样时，可以用 `sudo env TURTLE_OTEL_SAMPLE_RATIO=1 bash deploy/middleware-native.sh` 首次安装；验收后恢复正常采样。也可以把已下载的官方归档作为脚本的唯一参数。复制脚本时同时保留同目录的 `observability/jaeger-native.yml` 和 `observability/prometheus.yml`。

在应用产物已经支持这些配置后，分别将 `/etc/turtle-soup/native/main.conf` 与 `runtime.conf` 安装为主站及 AI 执行器各自 systemd 覆盖目录下的 `z-observability.conf`。如使用单进程模式，只安装主站的覆盖。需要按发布流程重启并验收后才完成激活。撤下此次覆盖并重载、重启对应服务即可回到应用原配置。

GitHub 发布归档下载受阻时，也能传入 Jaeger 官方 Quay 2.23.0 Linux amd64 镜像中的二进制层。脚本校验固定的 OCI SHA-256 后才解包。用法为 `sudo bash deploy/middleware-native.sh --quay-layer jaeger-quay-layer.tar.gz`。

| 私有入口 | 端口 |
| --- | --- |
| Redis、RabbitMQ | 6381、5674 |
| Jaeger 查询、OTLP HTTP | 16686、4318 |
| Prometheus | 19090 |

所有入口限定在本机环回。Redis 与 RabbitMQ 凭据由服务器现场生成，应用的环境文件权限为 `0600`。RabbitMQ 使用本站独立虚拟主机，Erlang 控制端口 4369 和 25672 同样限定在环回。Jaeger 使用有上限的内存存储，重启后历史链路会清空。Prometheus 本地保留最多 2 天并设置 TSDB 大小阈值。

应用环境文件留在 `/etc/turtle-soup/native`。中间件配置放在 `/etc/turtle-soup-middleware`，让各专用进程仅按文件权限读取自己的配置。

安装失败后本次独立服务会停用，应用服务继续使用原配置。若软件包已完整安装、默认服务保持屏蔽、独立服务与配置已撤销，可在确认本次未完成的 RabbitMQ 状态后，以 `TURTLE_NATIVE_RESUME=1` 重跑专用服务初始化。
