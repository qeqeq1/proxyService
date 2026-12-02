#!/usr/bin/env bash
# 通过后台接口把一个运行中的实例升级到最新签名版本。
#
# 做的事：登录后台 -> 检查更新 -> 打印新旧版本 -> 人工确认 -> 应用 -> 等重启 -> 验证。
# 更新失败时不会自动回滚，脚本会打印 .old 的位置，回滚是手工三步。
#
# 用法：
#   sudo bash update-instance.sh
#   sudo bash update-instance.sh --port 8082 --unit njust-proxy-green \
#        --conf /etc/njust-proxy-green --bin /opt/njust-proxy-green/njust-proxy
#   sudo bash update-instance.sh --yes        # 跳过确认（无人值守）

set -euo pipefail

PORT="8082"
UNIT="njust-proxy-green"
CONF="/etc/njust-proxy-green"
BIN="/opt/njust-proxy-green/njust-proxy"
ASSUME_YES=0

while [ $# -gt 0 ]; do
	case "$1" in
	--port) PORT="$2"; shift 2 ;;
	--unit) UNIT="$2"; shift 2 ;;
	--conf) CONF="$2"; shift 2 ;;
	--bin) BIN="$2"; shift 2 ;;
	--yes|-y) ASSUME_YES=1; shift ;;
	-h|--help)
		sed -n '2,15p' "$0" | sed 's/^# \{0,1\}//'
		exit 0
		;;
	*)
		echo "未知参数：$1" >&2
		exit 2
		;;
	esac
done

log() { echo "==> $*"; }
info() { echo "    $*"; }
fail() { echo "错误：$*" >&2; exit 1; }

BASE="http://127.0.0.1:${PORT}"
JAR="$(mktemp)"
trap 'rm -f "$JAR" "$JAR.old"' EXIT

[ "$(id -u)" -eq 0 ] || fail "需要 root 运行"
[ -f "${CONF}/secrets.env" ] || fail "找不到 ${CONF}/secrets.env"
[ -f "${CONF}/proxy.env" ] || fail "找不到 ${CONF}/proxy.env"
[ -x "$BIN" ] || fail "找不到可执行文件 $BIN"
systemctl cat "$UNIT" >/dev/null 2>&1 || fail "没有 unit $UNIT"
command -v python3 >/dev/null 2>&1 || fail "需要 python3 解析接口返回"

# ---- 前置检查：更新后能不能自动拉起 ------------------------------------

log "检查 systemd 配置"
RESTART=$(systemctl show -p Restart --value "$UNIT")
if [ "$RESTART" != "always" ]; then
	fail "unit 的 Restart=${RESTART}，必须是 always。否则替换二进制后进程退出不会拉起，服务会停在停止状态。
修法：编辑 /etc/systemd/system/${UNIT}.service，把 Restart=on-failure 改成 Restart=always，
然后 systemctl daemon-reload。"
fi
info "Restart=always"

BIN_DIR=$(dirname "$BIN")
WRITABLE=$(systemctl show -p ReadWritePaths --value "$UNIT")
case " $WRITABLE " in
*" $BIN_DIR "*|*" $BIN_DIR/"*) info "ReadWritePaths 包含 $BIN_DIR" ;;
*) fail "ReadWritePaths 不含 $BIN_DIR，进程没有权限替换自己的二进制。
当前值：$WRITABLE
修法：在同一 unit 的 ReadWritePaths 里追加 $BIN_DIR，然后 systemctl daemon-reload。" ;;
esac

# ---- 登录 --------------------------------------------------------------

ADMIN_USER=$(grep '^PROXY_ADMIN_USER=' "${CONF}/proxy.env" | cut -d= -f2- || true)
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=$(grep '^PROXY_ADMIN_PASSWORD=' "${CONF}/secrets.env" | cut -d= -f2- || true)
[ -n "$ADMIN_PASS" ] || fail "secrets.env 里没有 PROXY_ADMIN_PASSWORD"

log "登录后台"
CODE=$(curl -s -c "$JAR" -o /dev/null -w "%{http_code}" \
	-X POST "${BASE}/__admin__/login" \
	-d "username=${ADMIN_USER}&password=${ADMIN_PASS}")
if [ "$CODE" != "303" ] && [ "$CODE" != "200" ]; then
	fail "登录失败（HTTP ${CODE}）。可能是后台改过密码，改用你在用的那个：
  curl -s -c /tmp/a.txt -o /dev/null -X POST ${BASE}/__admin__/login -d 'username=admin&password=你的密码'
然后在后台网页上点更新，或把密码临时写进 ${CONF}/secrets.env 再跑本脚本。"
fi
info "已登录"

# ---- 检查更新 ----------------------------------------------------------

log "检查更新"
CHECK=$(curl -s -b "$JAR" -X POST "${BASE}/__admin__/api/update/check")
echo "$CHECK" | python3 -c '
import json,sys
data=json.load(sys.stdin)
current=data.get("current","?")
latest=data.get("latest","?")
print(f"    当前 {current}   最新 {latest}")
if data.get("error"):
    print("    接口提示："+data["error"])
sys.exit(0 if data.get("hasUpdate") else 3)
' || {
	echo "    没有可安装的新版本，结束。"
	exit 0
}

LATEST=$(echo "$CHECK" | python3 -c 'import json,sys;print(json.load(sys.stdin).get("latest",""))')
[ -n "$LATEST" ] || fail "没解析到目标版本号"

# ---- 记录更新前的库状态 ------------------------------------------------

BEFORE=$(curl -s -b "$JAR" "${BASE}/__admin__/api/status" | python3 -c '
import json,sys
d=json.load(sys.stdin)
print(d["store"]["entries"], d["sessions"], d.get("version","?"))
' 2>/dev/null || echo "? ? ?")
info "更新前：凭据 ${BEFORE}"

# ---- 确认 --------------------------------------------------------------

if [ "$ASSUME_YES" != "1" ]; then
	echo
	echo "即将把 ${UNIT} 从当前版本更新到 ${LATEST}。"
	echo "过程中服务会重启一次，页面短暂断开。继续？[y/N] "
	read -r answer || answer=""
	case "$answer" in
	[Yy]*) ;;
	*) echo "已取消。"; exit 0 ;;
	esac
fi

# ---- 应用 --------------------------------------------------------------

log "开始更新（下载 + 验签 + 替换）"
# 进程会在这条请求返回后退出，curl 可能报连接被重置，属于预期。
APPLY=$(curl -s -m 300 -b "$JAR" -X POST "${BASE}/__admin__/api/update/apply" \
	-H "Content-Type: application/json" \
	-d "{\"target\":\"controller\",\"expected\":\"${LATEST}\"}" || true)
if [ -n "$APPLY" ]; then
	echo "$APPLY" | python3 -c '
import json,sys
try:
    d=json.load(sys.stdin)
except Exception:
    sys.exit(0)
if d.get("error"):
    print("    失败："+d["error"])
    sys.exit(1)
print("    "+d.get("message","已提交"))
' || fail "更新被拒绝，服务未改动"
fi

# ---- 等待重启 ----------------------------------------------------------

log "等待服务重启"
READY=0
for _ in $(seq 1 30); do
	sleep 2
	if curl -fsS -m 3 "${BASE}/__proxy__/health" >/dev/null 2>&1; then
		READY=1
		break
	fi
done
if [ "$READY" != "1" ]; then
	echo "服务在 60 秒内没有恢复，查看日志：" >&2
	journalctl -u "$UNIT" -n 40 --no-pager >&2 || true
	fail "更新失败。回滚：
  systemctl stop ${UNIT}
  mv ${BIN}.old ${BIN}
  systemctl start ${UNIT}"
fi
info "服务已恢复"

# ---- 验证 --------------------------------------------------------------

log "验证版本"
CODE=$(curl -s -c "$JAR" -o /dev/null -w "%{http_code}" \
	-X POST "${BASE}/__admin__/login" \
	-d "username=${ADMIN_USER}&password=${ADMIN_PASS}")
[ "$CODE" = "303" ] || [ "$CODE" = "200" ] || fail "重启后无法登录，检查账号密码是否在后台被改过"

AFTER_JSON=$(curl -s -b "$JAR" "${BASE}/__admin__/api/status")
echo "$AFTER_JSON" | python3 -c '
import json,sys
d=json.load(sys.stdin)
store=d["store"]
limiter=d["limiter"]
print("    版本     %s" % d.get("version"))
print("    凭据     %s 条，加密 %s" % (store["entries"], store["encrypted"]))
print("    会话     %s" % d["sessions"])
print("    限流     %s/分，并发 %s" % (limiter["limit"], limiter["maxInFlight"]))
'

NEW_VERSION=$(echo "$AFTER_JSON" | python3 -c 'import json,sys;print(json.load(sys.stdin).get("version",""))')
if [ "$NEW_VERSION" = "$LATEST" ]; then
	echo
	echo "更新成功：$NEW_VERSION"
else
	echo
	echo "版本仍是 $NEW_VERSION，期望 $LATEST。检查二进制："
	ls -l "$BIN" "$BIN.old" 2>/dev/null || true
	fail "版本未生效，可能需要 daemon-reload 或二进制被其他进程占用"
fi

# ---- 收尾提示 ----------------------------------------------------------

echo
echo "后续检查："
echo "  公钥内置  grep -a -o \"Enf4HMmO6oFTGevJKGtksYWyvKuihOUL2kBXFpKwjyQ=\" $BIN | head -1"
echo "  数据格式  sqlite3 ${CONF%/}/*.db \"SELECT substr(hex(payload),1,8) FROM sessions ORDER BY last_seen DESC LIMIT 3;\" 2>/dev/null || true"
echo "  回滚      systemctl stop ${UNIT}; mv ${BIN}.old ${BIN}; systemctl start ${UNIT}"
