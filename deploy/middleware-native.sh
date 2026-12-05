#!/usr/bin/env bash
# 在没有同名组件的 Ubuntu 主机上安装只监听环回地址的原生中间件。
set -euo pipefail
umask 077

fail() { printf '%s\n' "$*" >&2; exit 1; }
[[ $EUID -eq 0 ]] || fail '请通过 sudo 运行'
[[ $(uname -m) == x86_64 && -d /run/systemd/system ]] || fail '需要 x86_64 systemd 主机'
if [[ ${1:-} == --quay-layer ]]; then
  [[ $# -eq 2 ]] || fail '请指定 Jaeger 官方 Quay 二进制层路径'
else
  [[ $# -le 1 ]] || fail '可选参数为 Jaeger 官方发布归档路径'
fi
source /etc/os-release
[[ ${ID:-} == ubuntu ]] || fail '此脚本只支持 Ubuntu 的原生软件包'

base=/etc/turtle-soup/native
settings=/etc/turtle-soup-middleware
bin=/usr/local/lib/turtle-soup-native
units_dir=/etc/systemd/system
script_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
sample=${TURTLE_OTEL_SAMPLE_RATIO:-0.1}
resume=${TURTLE_NATIVE_RESUME:-0}
[[ $sample =~ ^(0(\.[0-9]+)?|1(\.0+)?)$ ]] || fail '采样比例需要在 0 到 1 之间'
[[ $resume == 0 || $resume == 1 ]] || fail 'TURTLE_NATIVE_RESUME 只能设为 0 或 1'
managed=(turtle-soup-redis.service turtle-soup-rabbitmq.service turtle-soup-jaeger.service turtle-soup-prometheus.service)
defaults=(redis-server.service redis.service rabbitmq-server.service prometheus.service epmd.service epmd.socket)
ports=(6381 5674 25672 4369 4318 16685 16686 19090)
default_ports=(6379 5672 15672 9090)
packages=(redis-server rabbitmq-server prometheus erlang-base)

exec 9>/run/lock/turtle-soup-native.lock
flock -n 9 || fail '已经有中间件安装任务在运行'
guard_paths=("$base" "$settings" "$bin")
if [[ $resume == 0 ]]; then
  guard_paths+=(/etc/redis /etc/rabbitmq /etc/prometheus)
fi
for path in "${guard_paths[@]}"; do
  [[ ! -e $path && ! -L $path ]] || fail "已有配置目录：$path"
done
for package in "${packages[@]}"; do
  if [[ $resume == 1 ]]; then
    [[ $(dpkg-query -W -f='${db:Status-Status}' "$package") == installed ]] || fail "软件包未完整安装：$package"
  elif dpkg-query -W "$package" >/dev/null 2>&1; then
    fail "检测到已有软件包或残留配置：$package"
  fi
done
for unit in "${managed[@]}"; do
  [[ $(systemctl show --property=LoadState --value "$unit") == not-found &&
      ! -e $units_dir/$unit.d && ! -L $units_dir/$unit.d ]] || fail "系统已配置：$unit"
done
for unit in "${defaults[@]}"; do
  state=$(systemctl show --property=LoadState --value "$unit")
  expected_state=not-found
  [[ $resume == 0 ]] || expected_state=masked
  [[ $state == "$expected_state" && ! -e $units_dir/$unit.d && ! -L $units_dir/$unit.d ]] || fail "默认服务状态不符：$unit"
done
for port in "${ports[@]}" "${default_ports[@]}"; do
  [[ -z $(ss -H -ltn "sport = :$port") ]] || fail "端口已被占用：$port"
done
available=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
[[ $available =~ ^[0-9]+$ ]] && (( available >= 1250000 )) || fail '当前可用内存不足 1.2 GiB'
test -r "$script_dir/observability/jaeger-native.yml"
test -r "$script_dir/observability/prometheus.yml"

work=$(mktemp -d)
started=false
created=false
install_attempted=false
commit=false
masks=()
installed_units=()
cleanup() {
  trap '' HUP INT TERM
  rm -rf -- "$work"
  [[ $commit == false ]] || return 0
  if [[ $started == true ]]; then
    systemctl disable --now "${managed[@]}" >/dev/null 2>&1 || true
  fi
  for unit in "${installed_units[@]}"; do
    rm -f -- "$units_dir/$unit"
  done
  if [[ $created == true ]]; then
    rm -rf -- "$base" "$settings" "$bin"
  fi
  # 软件包可能已解包，保留默认服务屏蔽，防止系统重启时启动其广域监听。
  if [[ $install_attempted == true ]]; then
    systemctl stop "${defaults[@]}" >/dev/null 2>&1 || true
    printf '%s\n' '已停用本次独立服务。原生软件包可能已经安装，其默认服务保持屏蔽。' >&2
  elif (( ${#masks[@]} )); then
    systemctl unmask "${masks[@]}" >/dev/null 2>&1 || true
  fi
  systemctl daemon-reload || true
}
trap cleanup EXIT
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM

if [[ ${1:-} == --quay-layer ]]; then
  jaeger_archive=$2
  # Jaeger 官方 Quay 2.23.0 linux/amd64 镜像中包含可执行文件的 OCI 层。
  expected=c70b461de3f95e54f8a4569fceab4cb58e0aa6c6530f2a13c54216d4b7d6ea47
  member_pattern='(^|/)cmd/jaeger/jaeger-linux$'
else
  jaeger_archive=${1:-"$work/jaeger.tar.gz"}
  if [[ $# -eq 0 ]]; then
    curl --fail --silent --show-error --location --proto '=https' --retry 2 --max-time 180 \
      --output "$jaeger_archive" \
      https://github.com/jaegertracing/jaeger/releases/download/v2.23.0/jaeger-2.23.0-linux-amd64.tar.gz
  fi
  expected=4b7bd152ed31d2205e4e73b873d289c61cd3fabaecc86443070143448d40b753
  member_pattern='(^|/)jaeger$'
fi
actual=$(sha256sum -- "$jaeger_archive")
[[ ${actual%% *} == "$expected" ]] || fail 'Jaeger 官方归档校验不符'
member=$(tar -tzf "$jaeger_archive" | awk -v pattern="$member_pattern" '$0 ~ pattern { print }')
[[ $member =~ ^[[:alnum:]./_-]+$ ]] || fail 'Jaeger 归档缺少唯一的 Linux 二进制'
tar -xOzf "$jaeger_archive" -- "$member" > "$work/jaeger"
chmod 0700 "$work/jaeger"
"$work/jaeger" validate --config "$script_dir/observability/jaeger-native.yml"

if [[ $resume == 0 ]]; then
  for unit in "${defaults[@]}"; do
    systemctl mask "$unit" >/dev/null
    masks+=("$unit")
  done
  install_attempted=true
  DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=60 install -y --no-install-recommends \
    redis-server rabbitmq-server prometheus
else
  install_attempted=true
fi
for unit in "${defaults[@]}"; do
  [[ $(systemctl show --property=LoadState --value "$unit") == masked ]] ||
    fail "软件包的默认服务未能屏蔽：$unit"
done
for port in "${default_ports[@]}" 4369 25672; do
  [[ -z $(ss -H -ltn "sport = :$port") ]] || fail "软件包意外打开默认端口：$port"
done

redis_pass=$(openssl rand -hex 32)
rabbit_pass=$(openssl rand -hex 32)
created=true
install -d -m 0700 "$base"
install -d -m 0755 "$settings" "$bin"
install -m 0755 "$work/jaeger" "$bin/jaeger"
install -m 0644 "$script_dir/observability/jaeger-native.yml" "$settings/jaeger.yml"
install -m 0644 "$script_dir/observability/prometheus.yml" "$settings/prometheus.yml"
cat > "$work/redis.conf" <<EOF
bind 127.0.0.1
port 6381
protected-mode yes
requirepass $redis_pass
daemonize no
save ""
appendonly no
maxmemory 64mb
maxmemory-policy allkeys-lru
dir /var/lib/turtle-soup-redis
EOF
install -o root -g redis -m 0640 "$work/redis.conf" "$settings/redis.conf"
cat > "$work/rabbitmq.conf" <<EOF
listeners.tcp.1 = 127.0.0.1:5674
distribution.listener.interface = 127.0.0.1
distribution.listener.port_range.min = 25672
distribution.listener.port_range.max = 25672
default_user = turtle_soup
default_pass = $rabbit_pass
default_vhost = turtle_soup
loopback_users.turtle_soup = true
default_user_tags.administrator = false
vm_memory_high_watermark.absolute = 320MB
EOF
install -o root -g rabbitmq -m 0640 "$work/rabbitmq.conf" "$settings/rabbitmq.conf"
printf '[].\n' > "$work/rabbitmq.plugins"
install -m 0644 "$work/rabbitmq.plugins" "$settings/rabbitmq.plugins"

write_unit() {
  local name=$1 description=$2 memory=$3
  cat > "$work/$name" <<EOF
[Unit]
Description=$description

[Service]
Type=exec
Restart=on-failure
RestartSec=3s
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
IPAddressDeny=any
IPAddressAllow=localhost
MemoryMax=$memory
EOF
  cat >> "$work/$name"
  printf '\n[Install]\nWantedBy=multi-user.target\n' >> "$work/$name"
  install -m 0644 "$work/$name" "$units_dir/$name"
  installed_units+=("$name")
}

write_unit turtle-soup-redis.service 'Turtle Soup Redis' 128M <<EOF
User=redis
Group=redis
StateDirectory=turtle-soup-redis
ExecStart=/usr/bin/redis-server $settings/redis.conf
EOF
write_unit turtle-soup-rabbitmq.service 'Turtle Soup RabbitMQ' 512M <<EOF
User=rabbitmq
Group=rabbitmq
StateDirectory=turtle-soup-rabbitmq
ReadWritePaths=/var/log/rabbitmq
Environment=HOME=/var/lib/turtle-soup-rabbitmq
Environment=ERL_EPMD_ADDRESS=127.0.0.1
Environment=RABBITMQ_NODENAME=rabbit@localhost
Environment=RABBITMQ_CONFIG_FILE=$settings/rabbitmq.conf
Environment=RABBITMQ_ENABLED_PLUGINS_FILE=$settings/rabbitmq.plugins
Environment=RABBITMQ_MNESIA_BASE=/var/lib/turtle-soup-rabbitmq/mnesia
Environment=RABBITMQ_LOGS=-
Environment="RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS=+S 2:2 +SDcpu 1 +SDio 1"
ExecStart=/usr/sbin/rabbitmq-server
EOF
write_unit turtle-soup-jaeger.service 'Turtle Soup Jaeger' 256M <<EOF
DynamicUser=true
Environment=JAEGER_LISTEN_HOST=127.0.0.1
ExecStart=$bin/jaeger --config=$settings/jaeger.yml
EOF
write_unit turtle-soup-prometheus.service 'Turtle Soup Prometheus' 320M <<EOF
User=prometheus
Group=prometheus
StateDirectory=turtle-soup-prometheus
ExecStart=/usr/bin/prometheus --config.file=$settings/prometheus.yml --web.listen-address=127.0.0.1:19090 --storage.tsdb.path=/var/lib/turtle-soup-prometheus --storage.tsdb.retention.time=2d --storage.tsdb.retention.size=256MB
EOF

cat > "$base/main.env" <<EOF
REDIS_URL=redis://:$redis_pass@127.0.0.1:6381/0
RABBITMQ_URL=amqp://turtle_soup:$rabbit_pass@127.0.0.1:5674/turtle_soup
OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://127.0.0.1:4318/v1/traces
OTEL_TRACES_SAMPLER_ARG=$sample
METRICS_ADDR=127.0.0.1:18085
PPROF_ADDR=127.0.0.1:6060
EOF
cat > "$base/runtime.env" <<EOF
OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://127.0.0.1:4318/v1/traces
OTEL_TRACES_SAMPLER_ARG=$sample
AI_RUNTIME_METRICS_ADDR=127.0.0.1:18087
AI_RUNTIME_PPROF_ADDR=127.0.0.1:6061
EOF
printf '[Service]\nEnvironmentFile=%s/main.env\n' "$base" > "$base/main.conf"
printf '[Service]\nEnvironmentFile=%s/runtime.env\n' "$base" > "$base/runtime.conf"
chmod 0644 "$base/main.conf" "$base/runtime.conf"

systemctl daemon-reload
started=true
systemctl start "${managed[@]}"
ready=false
for attempt in {1..60}; do
  if [[ -n $(ss -H -ltn 'sport = :5674') ]] &&
    REDISCLI_AUTH="$redis_pass" redis-cli -h 127.0.0.1 -p 6381 ping 2>/dev/null | grep -qx PONG &&
    curl --noproxy '*' -fsS --max-time 2 http://127.0.0.1:16686/ >/dev/null &&
    curl --noproxy '*' -fsS --max-time 2 http://127.0.0.1:19090/-/ready >/dev/null; then
    ready=true
    break
  fi
  sleep 1
done
[[ $ready == true ]] || fail '中间件未在预算内全部就绪，请检查各自 systemd 日志'
for port in "${ports[@]}"; do
  ss -H -ltn "sport = :$port" | awk -v port="$port" '
    $4 != "127.0.0.1:" port && $4 != "[::1]:" port { exit 1 }
    END { if (!NR) exit 1 }
  ' || fail "此端口没有安全的环回监听：$port"
done
systemctl enable "${managed[@]}"
commit=true
printf '中间件已就绪。应用覆盖配置待启用：%s/main.conf 和 %s/runtime.conf\n' "$base" "$base"
