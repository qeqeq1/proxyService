#!/usr/bin/env bash
# 在不停旧服务的前提下，部署一份新的 go proxy 实例，供 nginx 切换后端。
#
# 做的事：
#   1. 新建独立目录（配置、数据、日志、二进制），不碰旧实例的任何文件
#   2. 复制旧实例的 store key 与凭据库快照，切换后用户不需要重新登录
#   3. 下载指定版本的二进制，写独立 systemd unit，监听新端口
#   4. 启动并做健康检查
#
# 旧实例继续在原端口运行。确认新实例正常后，把 nginx 的反代目标改成新端口；
# 出问题时改回原端口即可，旧实例一直在。
#
# 用法：
#   sudo ./deploy/bluegreen.sh                  # 新实例监听 8082，版本取 latest
#   sudo ./deploy/bluegreen.sh --port 8083
#   sudo ./deploy/bluegreen.sh --version v0.1.8

set -euo pipefail

NEW_PORT="8082"
NEW_VERSION="latest"
OLD_CONF="/etc/njust-proxy"
OLD_STATE="/var/lib/njust-proxy"
NEW_NAME="njust-proxy-green"
NEW_CONF="/etc/${NEW_NAME}"
NEW_STATE="/var/lib/${NEW_NAME}"
NEW_LOG="/var/log/${NEW_NAME}"
NEW_BIN_DIR="/opt/${NEW_NAME}"
RUN_USER="njust-proxy"
REPO="qeqeq1/proxyService"

while [ $# -gt 0 ]; do
	case "$1" in
	--port) NEW_PORT="$2"; shift 2 ;;
	--version) NEW_VERSION="$2"; shift 2 ;;
	-h|--help)
		sed -n '2,18p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "未知参数：$1" >&2
		exit 2
		;;
	esac
done

log() { echo "==> $*"; }
fail() { echo "错误：$*" >&2; exit 1; }

# copy_sqlite 复制一个正在被写入的 SQLite 库。
#
# 两个库都是 WAL 模式，只复制主文件会丢掉还没 checkpoint 的事务。
# 优先用 sqlite3 的在线备份（一致性快照），没有 sqlite3 时连 -wal 一起复制，
# 新实例打开时会重放日志。
# fix_db_owner 把主库与 WAL/SHM 的属主都改成服务用户。
#
# cp 出来的 -wal 属主是 root，进程写不进去，SQLite 报 unable to open database file；
# 这一步漏了就是这个现象。
fix_db_owner() {
	local base="$1"
	for suffix in "" "-wal" "-shm"; do
		if [ -e "${base}${suffix}" ]; then
			chown "${RUN_USER}:${RUN_USER}" "${base}${suffix}"
			chmod 0600 "${base}${suffix}"
		fi
	done
}

copy_sqlite() {
	local src="$1" dst="$2"
	if command -v sqlite3 >/dev/null 2>&1; then
		sqlite3 "$src" ".backup '${dst}'"
		return
	fi
	cp -f "$src" "$dst"
	if [ -f "${src}-wal" ]; then
		cp -f "${src}-wal" "${dst}-wal"
	fi
	log "    未安装 sqlite3，已连同 WAL 一起复制（建议 apt install sqlite3）"
}

[ "$(id -u)" -eq 0 ] || fail "需要 root 运行"

# ---- 前置检查 ----------------------------------------------------------

[ -f "${OLD_CONF}/proxy.env" ] || fail "找不到 ${OLD_CONF}/proxy.env，旧实例是否用 install.sh 部署？"
[ -f "${OLD_CONF}/secrets.env" ] || fail "找不到 ${OLD_CONF}/secrets.env"
[ -f "${OLD_STATE}/proxy-sessions.db" ] || fail "找不到 ${OLD_STATE}/proxy-sessions.db"

if ss -ltn 2>/dev/null | grep -q ":${NEW_PORT} "; then
	fail "端口 ${NEW_PORT} 已被占用，换一个：--port 8083"
fi

if systemctl is-active --quiet "${NEW_NAME}" 2>/dev/null; then
	fail "${NEW_NAME} 已在运行。要重新部署先执行：systemctl stop ${NEW_NAME}"
fi

log "旧实例状态"
systemctl is-active njust-proxy 2>/dev/null || echo "    njust-proxy 当前未运行（继续，切换前请确认原因）"

# ---- 目录与配置 --------------------------------------------------------

log "创建目录"
install -d -m 0750 -o "${RUN_USER}" -g "${RUN_USER}" "${NEW_STATE}"
install -d -m 0750 -o "${RUN_USER}" -g "${RUN_USER}" "${NEW_LOG}"
install -d -m 0755 "${NEW_CONF}"
install -d -m 0755 "${NEW_BIN_DIR}"

log "复制密钥（store key 必须与旧实例一致，否则凭据库解不开）"
install -m 0600 -o root -g root "${OLD_CONF}/secrets.env" "${NEW_CONF}/secrets.env"

log "复制白名单与限流配置"
install -m 0644 "${OLD_CONF}/proxy.env" "${NEW_CONF}/proxy.env"
# 旧配置里的路径指向旧目录，这里只补新实例自己的路径，其余值原样保留。
{
	echo ""
	echo "# 绿色实例专用：数据、日志与后台地址。"
	echo "PROXY_LOG_FILE=${NEW_LOG}/proxy.log"
} >>"${NEW_CONF}/proxy.env"

log "复制凭据库快照"
copy_sqlite "${OLD_STATE}/proxy-sessions.db" "${NEW_STATE}/proxy-sessions.db"
chown "${RUN_USER}:${RUN_USER}" "${NEW_STATE}/proxy-sessions.db"
chmod 0600 "${NEW_STATE}/proxy-sessions.db"

# 后台白名单条目、节点目录都在 config.db 里，旧实例是 JSON 时代的产物时可能不存在。
if [ -f "${OLD_STATE}/config.db" ]; then
	copy_sqlite "${OLD_STATE}/config.db" "${NEW_STATE}/config.db"
	fix_db_owner "${NEW_STATE}/config.db"
	log "    已带过后台配置（白名单条目、节点目录）"
else
	log "    旧实例没有 config.db，新实例从命令行白名单开始"
fi

# ---- 二进制 ------------------------------------------------------------

if [ "${NEW_VERSION}" = "latest" ]; then
	RELEASE_URL="https://github.com/${REPO}/releases/latest/download/njust-proxy-linux-amd64"
else
	RELEASE_URL="https://github.com/${REPO}/releases/download/${NEW_VERSION}/njust-proxy-linux-amd64"
fi

log "下载二进制 ${NEW_VERSION}"
downloaded=0
for prefix in "https://gh-proxy.com/" "https://gh.llkk.cc/" ""; do
	url="${prefix}${RELEASE_URL}"
	echo "    尝试 ${prefix:-直连}"
	if curl -fsSL --max-time 120 "${url}" -o "${NEW_BIN_DIR}/njust-proxy.new"; then
		downloaded=1
		break
	fi
done
[ "${downloaded}" = "1" ] || fail "下载失败，可用 --version 指定版本，或在本地下载后 scp 到 ${NEW_BIN_DIR}/njust-proxy"
chmod 0755 "${NEW_BIN_DIR}/njust-proxy.new"
mv -f "${NEW_BIN_DIR}/njust-proxy.new" "${NEW_BIN_DIR}/njust-proxy"

# ---- systemd -----------------------------------------------------------

log "写 systemd unit"
cat >"/etc/systemd/system/${NEW_NAME}.service" <<EOF
[Unit]
Description=NJUST go proxy green instance (port ${NEW_PORT})
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=${RUN_USER}
Group=${RUN_USER}
EnvironmentFile=${NEW_CONF}/proxy.env
EnvironmentFile=${NEW_CONF}/secrets.env
ExecStart=${NEW_BIN_DIR}/njust-proxy --host 127.0.0.1 --port ${NEW_PORT} --store-file ${NEW_STATE}/proxy-sessions.db --config-file ${NEW_STATE}/config.db
Restart=always
RestartSec=3
LimitNOFILE=65535

NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=${NEW_STATE} ${NEW_BIN_DIR} ${NEW_LOG}
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
CapabilityBoundingSet=
LockPersonality=true
RestrictNamespaces=true

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now "${NEW_NAME}"

# ---- 健康检查 ----------------------------------------------------------

log "等待启动"
ready=0
for _ in $(seq 1 20); do
	sleep 1
	if curl -fsS --max-time 3 "http://127.0.0.1:${NEW_PORT}/__proxy__/health" >/dev/null 2>&1; then
		ready=1
		break
	fi
done

if [ "${ready}" != "1" ]; then
	echo "新实例没有通过健康检查，查看日志：" >&2
	journalctl -u "${NEW_NAME}" -n 40 --no-pager >&2 || true
	fail "启动失败，旧实例未受影响"
fi

log "新实例健康"
curl -fsS "http://127.0.0.1:${NEW_PORT}/__proxy__/health" && echo

ENTRIES=$(curl -fsS -u "$(grep '^PROXY_ADMIN_USER=' "${NEW_CONF}/proxy.env" | cut -d= -f2 || echo admin):$(grep '^PROXY_ADMIN_PASSWORD=' "${NEW_CONF}/secrets.env" | cut -d= -f2)" \
	"http://127.0.0.1:${NEW_PORT}/__admin__/api/status" 2>/dev/null | sed -n 's/.*"entries":\([0-9]*\).*/\1/p' || echo "")

cat <<EOF

绿色实例已启动。

    地址     http://127.0.0.1:${NEW_PORT}
    配置     ${NEW_CONF}/proxy.env
    数据     ${NEW_STATE}/
    日志     ${NEW_LOG}/proxy.log
    凭据库   ${ENTRIES:-未知} 条（旧实例的副本）

下一步：在 nginx 里把后台与代理的反代目标从 8081 改成 ${NEW_PORT}，重载后观察。
旧实例仍在 8081 运行，回滚就是把目标改回 8081。

确认稳定后清理旧实例：

    sudo systemctl disable --now njust-proxy
    sudo mv /etc/njust-proxy /etc/njust-proxy.retired
    sudo mv /var/lib/njust-proxy /var/lib/njust-proxy.retired

注意：清理后旧端口不再提供服务，nginx 必须已经指向 ${NEW_PORT}。
EOF
