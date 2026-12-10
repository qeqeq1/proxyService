#!/bin/sh
# Alpine / OpenRC 上安装 njust-proxy agent。
#
# 与根目录 install.sh 的区别：那里写 systemd unit 并用 useradd，
# Alpine 的 init 是 OpenRC、加用户是 busybox adduser，两者都不通用。
# 自更新依赖「进程退出后被重新拉起」，这里用 supervise-daemon 承担，
# 对应 systemd 的 Restart=always + RestartSec=3。
#
# 用法：
#   NODE_ID=test1-node NODE_TOKEN=xxxx sh alpine-agent-install.sh
#   curl -o /tmp/np https://.../njust-proxy-linux-amd64   # 放到 SRC 指定的位置
#
# 环境变量：
#   NODE_ID        必填，后台登记的节点 ID
#   NODE_TOKEN     必填，创建节点时返回的一次性令牌
#   CONTROLLER_URL 默认 https://proxy-service.njust.store
#   SRC            默认 /root/njust-proxy，二进制位置
set -e

: "${NODE_ID:?需要 NODE_ID（后台登记的节点 ID）}"
: "${NODE_TOKEN:?需要 NODE_TOKEN（创建节点时返回的令牌）}"
CONTROLLER_URL="${CONTROLLER_URL:-https://proxy-service.njust.store}"
SRC="${SRC:-/root/njust-proxy}"

RUN_USER=njust-proxy
INSTALL_DIR=/opt/njust-proxy
CONF_DIR=/etc/njust-proxy
STATE_DIR=/var/lib/njust-proxy
LOG_DIR=/var/log/njust-proxy

[ -f "$SRC" ] || {
	echo "找不到二进制 $SRC" >&2
	exit 1
}

echo "==> 用户"
addgroup -S "$RUN_USER" 2>/dev/null || true
id -u "$RUN_USER" >/dev/null 2>&1 || \
	adduser -S -D -H -h "$STATE_DIR" -s /sbin/nologin -G "$RUN_USER" "$RUN_USER"

echo "==> 目录"
install -d -m 0755 "$INSTALL_DIR"
install -d -m 0775 -o root -g "$RUN_USER" "$INSTALL_DIR"
install -d -m 0755 "$CONF_DIR"
install -d -m 0750 -o "$RUN_USER" -g "$RUN_USER" "$STATE_DIR"
install -d -m 0750 -o "$RUN_USER" -g "$RUN_USER" "$LOG_DIR"

echo "==> 二进制"
install -m 0755 "$SRC" "$INSTALL_DIR/njust-proxy"

echo "==> 环境文件"
cat >"$CONF_DIR/agent.env" <<ENV
# agent 只做出网，不保存任何账号或票据。
PROXY_AGENT_MODE=agent
PROXY_CONTROLLER_URL=${CONTROLLER_URL}
PROXY_NODE_ID=${NODE_ID}
PROXY_NODE_TOKEN=${NODE_TOKEN}
PROXY_AGENT_STATUS_ADDR=127.0.0.1:8098
PROXY_AGENT_UPDATE_HOSTS=github.com,objects.githubusercontent.com,release-assets.githubusercontent.com
# 小内存容器里给 Go 堆一个软上限，超了只是 GC 变勤，不会被 OOM 杀掉。
GOMEMLIMIT=48MiB
ENV
chmod 600 "$CONF_DIR/agent.env"

echo "==> OpenRC 服务"
cat >/etc/init.d/njust-proxy <<'RC'
#!/sbin/openrc-run

description="NJUST go proxy agent"
name="njust-proxy"
command="/opt/njust-proxy/njust-proxy"
command_user="njust-proxy:njust-proxy"
pidfile="/run/${RC_SVCNAME}.pid"

# 自更新靠正常退出（退出码 3）后由监督进程重新拉起，
# 对应 systemd 的 Restart=always + RestartSec=3。
supervisor="supervise-daemon"
respawn_delay_seconds=3
respawn_max=0
respawn_period=60

output_log="/var/log/njust-proxy/stdout.log"
error_log="/var/log/njust-proxy/stderr.log"

depend() {
	need net
	after firewall
}

start_pre() {
	set -a
	# shellcheck disable=SC1091
	. /etc/njust-proxy/agent.env
	set +a
}
RC
chmod 0755 /etc/init.d/njust-proxy

echo "==> 启用"
rc-update add njust-proxy default 2>/dev/null || true

echo "==> 检查"
id "$RUN_USER"
ls -l "$INSTALL_DIR/njust-proxy"
