#!/usr/bin/env bash
# 直接从 GitHub Release 安装指定版本的 controller。
#
# 与 update-instance.sh 的区别：本脚本不依赖正在运行的旧版本，自己下载、
# 自己校验签名、自己替换二进制，因此旧进程的更新模块坏了也能用。
#
# 做的事：确定版本 -> 下载清单与二进制 -> 校验 sha256 与 Ed25519 签名 ->
#         备份旧二进制 -> 原地替换 -> 重启 -> 等待健康检查 -> 登录后台核对版本。
# 校验失败不动线上文件；重启后不健康会换回 .old 并再次重启。
#
# 用法：
#   sudo bash update-release.sh
#   sudo bash update-release.sh --version v0.1.15
#   sudo bash update-release.sh --version v0.1.15 --mirror https://gh-proxy.com
#   sudo bash update-release.sh --apply-limits
#
# 需要：root、curl、sha256sum、openssl、python3。

set -euo pipefail

REPO="qeqeq1/proxyService"
VERSION=""
UNIT="njust-proxy-green"
CONF="/etc/njust-proxy-green"
BIN="/opt/njust-proxy-green/njust-proxy"
PORT="8082"
MIRROR="${PROXY_MIRROR:-}"
ASSUME_YES=0
APPLY_LIMITS=0

# 编译进二进制的 Ed25519 公钥（SubjectPublicKeyInfo 的 base64）。
PUBKEY_SPKI="MCowBQYDK2VwAyEAEnf4HMmO6oFTGevJKGtksYWyvKuihOUL2kBXFpKwjyQ="

while [ $# -gt 0 ]; do
	case "$1" in
	--version) VERSION="$2"; shift 2 ;;
	--unit) UNIT="$2"; shift 2 ;;
	--conf) CONF="$2"; shift 2 ;;
	--bin) BIN="$2"; shift 2 ;;
	--port) PORT="$2"; shift 2 ;;
	--mirror) MIRROR="$2"; shift 2 ;;
	--apply-limits) APPLY_LIMITS=1; shift ;;
	--yes|-y) ASSUME_YES=1; shift ;;
	-h|--help)
		sed -n '2,/^$/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'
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

[ "$(id -u)" -eq 0 ] || fail "需要 root 运行"
for tool in curl sha256sum openssl python3; do
	command -v "$tool" >/dev/null 2>&1 || fail "缺少命令 $tool"
done
[ -x "$BIN" ] || fail "找不到可执行文件 $BIN"
systemctl cat "$UNIT" >/dev/null 2>&1 || fail "没有 systemd unit $UNIT"

case "$(uname -m)" in
x86_64 | amd64) ARCH="amd64" ;;
aarch64 | arm64) ARCH="arm64" ;;
*) fail "不支持的架构 $(uname -m)" ;;
esac
ASSET="njust-proxy-linux-${ARCH}"

BASE="http://127.0.0.1:${PORT}"
TMP="$(mktemp -d)"
JAR="$(mktemp)"
trap 'rm -rf "$TMP" "$JAR"' EXIT

# ---- 确定版本 ----------------------------------------------------------

if [ -z "$VERSION" ]; then
	log "查询最新版本"
	VERSION=$(curl -fsSL -m 20 "https://api.github.com/repos/${REPO}/releases/latest" |
		python3 -c 'import json,sys;print(json.load(sys.stdin)["tag_name"])') ||
		fail "查询最新版本失败，可用 --version v0.1.15 指定"
fi
case "$VERSION" in
v*) ;;
*) VERSION="v${VERSION}" ;;
esac
info "目标版本 $VERSION，平台 linux/${ARCH}"

# ---- 下载 --------------------------------------------------------------

DOWNLOAD_BASE="https://github.com/${REPO}/releases/download/${VERSION}"

fetch() { # fetch <文件名> <输出路径>
	local name="$1" out="$2"
	if [ -n "$MIRROR" ]; then
		info "下载 ${name}（镜像 ${MIRROR}）"
		if curl -fsSL --connect-timeout 10 -m 300 -o "$out" \
			"${MIRROR%/}/${DOWNLOAD_BASE}/${name}"; then
			return 0
		fi
		info "镜像失败，改直连"
	fi
	info "下载 ${name}（直连 github.com）"
	curl -fsSL --connect-timeout 10 -m 300 -o "$out" "${DOWNLOAD_BASE}/${name}" ||
		fail "下载 ${name} 失败。服务器可能连不上 GitHub，加 --mirror https://gh-proxy.com 重试"
}

log "下载产物"
fetch "update-manifest.json" "${TMP}/update-manifest.json"
fetch "${ASSET}" "${TMP}/${ASSET}"

# ---- 校验 --------------------------------------------------------------

log "校验清单"
MANIFEST_VERSION=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get("version",""))' \
	"${TMP}/update-manifest.json")
[ "$MANIFEST_VERSION" = "$VERSION" ] ||
	fail "清单版本 ${MANIFEST_VERSION} 与目标 ${VERSION} 不一致，停止"

META=$(python3 -c '
import json,sys
m=json.load(open(sys.argv[1]))
for item in m.get("assets", []):
    if item.get("name") == sys.argv[2]:
        print(item["sha256"], item["signature"])
        break
else:
    sys.exit(1)
' "${TMP}/update-manifest.json" "$ASSET") || fail "清单里没有 ${ASSET}"
SHA="${META%% *}"
SIG="${META#* }"

log "校验 sha256"
echo "${SHA}  ${TMP}/${ASSET}" | sha256sum -c - >/dev/null || fail "sha256 不一致，文件可能不完整"
info "sha256 一致"

# verify_signature 先试 openssl，失败再用内置的纯 Python 实现。
# openssl 1.1.1 没有 -rawin，对 Ed25519 做不了一次性验签，会误报成签名无效。
# 内置实现与 tools/ed25519_verify.py 保持一致。
verify_signature() {
	local target="$1" sig="$2" pub_hex
	if openssl pkeyutl -verify -pubin -inkey "${TMP}/pub.pem" -rawin \
		-in "$target" -sigfile "$sig" >/dev/null 2>&1; then
		return 0
	fi
	if openssl pkeyutl -verify -pubin -inkey "${TMP}/pub.pem" \
		-in "$target" -sigfile "$sig" >/dev/null 2>&1; then
		return 0
	fi
	info "openssl 不支持 Ed25519 一次性验签，改用内置实现"
	pub_hex=$(echo "$PUBKEY_SPKI" | base64 -d | tail -c 32 | od -An -v -tx1 | tr -d ' \n')
	cat >"${TMP}/ed25519_verify.py" <<'PY'
import sys, hashlib

p = 2**255 - 19
q = 2**252 + 27742317777372353535851937790883648493
d = -121665 * pow(121666, p - 2, p) % p
I = pow(2, (p - 1) // 4, p)


def xrecover(y):
    xx = (y * y - 1) * pow(d * y * y + 1, p - 2, p)
    x = pow(xx, (p + 3) // 8, p)
    if (x * x - xx) % p != 0:
        x = (x * I) % p
    if x % 2 != 0:
        x = p - x
    return x


By = 4 * pow(5, p - 2, p) % p
B = (xrecover(By), By, 1, xrecover(By) * By % p)


def edwards(P, Q):
    x1, y1, z1, t1 = P
    x2, y2, z2, t2 = Q
    a = (y1 - x1) * (y2 - x2) % p
    b = (y1 + x1) * (y2 + x2) % p
    c = t1 * 2 * d * t2 % p
    dd = z1 * 2 * z2 % p
    e = b - a
    f = dd - c
    g = dd + c
    h = b + a
    return (e * f % p, g * h % p, f * g % p, e * h % p)


def scalarmult(P, e):
    result = (0, 1, 1, 0)
    base = P
    while e > 0:
        if e & 1:
            result = edwards(result, base)
        base = edwards(base, base)
        e >>= 1
    return result


def encodepoint(P):
    x, y, z, _ = P
    zi = pow(z, p - 2, p)
    x = x * zi % p
    y = y * zi % p
    bits = [(y >> i) & 1 for i in range(255)] + [x & 1]
    out = bytearray(32)
    for i, bit in enumerate(bits):
        out[i // 8] |= bit << (i % 8)
    return bytes(out)


def oncurve(P):
    x, y, z, _ = P
    zi = pow(z, p - 2, p)
    x = x * zi % p
    y = y * zi % p
    return (-x * x + y * y - 1 - d * x * x * y * y) % p == 0


def decodepoint(data):
    y = int.from_bytes(data, "little") & ((1 << 255) - 1)
    x = xrecover(y)
    if (x & 1) != (data[31] >> 7):
        x = p - x
    point = (x, y, 1, x * y % p)
    if not oncurve(point):
        raise ValueError("点不在曲线上")
    return point


def verify(pub, msg, sig):
    if len(pub) != 32 or len(sig) != 64:
        return False
    try:
        R = decodepoint(sig[:32])
        A = decodepoint(pub)
    except ValueError:
        return False
    S = int.from_bytes(sig[32:], "little")
    if S >= q:
        return False
    h = int.from_bytes(hashlib.sha512(sig[:32] + pub + msg).digest(), "little") % q
    return encodepoint(scalarmult(B, S)) == encodepoint(edwards(R, scalarmult(A, h)))


pub = bytes.fromhex(sys.argv[1])
msg = open(sys.argv[2], "rb").read()
sig = open(sys.argv[3], "rb").read()
sys.exit(0 if verify(pub, msg, sig) else 1)
PY
	python3 "${TMP}/ed25519_verify.py" "$pub_hex" "$target" "$sig"
}

log "校验 Ed25519 签名"
echo "$PUBKEY_SPKI" | base64 -d >"${TMP}/pub.der"
openssl pkey -pubin -inform DER -in "${TMP}/pub.der" -out "${TMP}/pub.pem" 2>/dev/null ||
	fail "公钥无法解析"
echo "$SIG" | base64 -d >"${TMP}/sig.bin"
verify_signature "${TMP}/${ASSET}" "${TMP}/sig.bin" || fail "签名校验失败，拒绝安装"
info "签名有效"

# ---- 确认 --------------------------------------------------------------

if [ "$ASSUME_YES" != "1" ]; then
	echo
	echo "即将把 ${UNIT} 替换为 ${VERSION}，替换后重启一次，页面会短暂断开。"
	printf "继续？[y/N] "
	read -r answer || answer=""
	case "$answer" in
	[Yy]*) ;;
	*)
		echo "已取消。"
		exit 0
		;;
	esac
fi

# ---- 替换 --------------------------------------------------------------

NEW="${BIN}.new"
install -m 0755 "${TMP}/${ASSET}" "$NEW"
chown "$(stat -c '%u:%g' "$BIN")" "$NEW"

log "备份当前二进制"
cp -p "$BIN" "${BIN}.old"
info "旧版本留在 ${BIN}.old"

log "替换并重启"
mv -f "$NEW" "$BIN"
systemctl restart "$UNIT"

rollback() {
	echo "回滚：恢复 ${BIN}.old 并重启 ${UNIT}" >&2
	cp -p "${BIN}.old" "$BIN"
	systemctl restart "$UNIT"
	sleep 3
	if curl -fsS -m 3 "${BASE}/__proxy__/health" >/dev/null 2>&1; then
		echo "已恢复到旧版本，服务正常。失败原因见：journalctl -u ${UNIT} -n 50" >&2
	else
		echo "回滚后仍不健康，需要人工处理：journalctl -u ${UNIT} -n 80" >&2
	fi
	exit 1
}

log "等待服务启动"
READY=0
for _ in $(seq 1 30); do
	sleep 2
	if curl -fsS -m 3 "${BASE}/__proxy__/health" >/dev/null 2>&1; then
		READY=1
		break
	fi
done
[ "$READY" = "1" ] || rollback
info "健康检查通过"

# ---- 核对版本 ----------------------------------------------------------

ADMIN_USER=$(grep '^PROXY_ADMIN_USER=' "${CONF}/proxy.env" 2>/dev/null | cut -d= -f2- || true)
ADMIN_USER=${ADMIN_USER:-admin}
ADMIN_PASS=$(grep '^PROXY_ADMIN_PASSWORD=' "${CONF}/secrets.env" 2>/dev/null | cut -d= -f2- || true)

login() {
	curl -s -c "$JAR" -o /dev/null -w "%{http_code}" -X POST "${BASE}/__admin__/login" \
		--data-urlencode "username=${ADMIN_USER}" --data-urlencode "password=${ADMIN_PASS}"
}

if [ -n "$ADMIN_PASS" ]; then
	log "核对运行版本"
	CODE=$(login)
	if [ "$CODE" = "303" ] || [ "$CODE" = "200" ]; then
		STATUS=$(curl -s -b "$JAR" "${BASE}/__admin__/api/status")
		RUNNING=$(echo "$STATUS" | python3 -c 'import json,sys;print(json.load(sys.stdin).get("version","?"))' 2>/dev/null || echo "?")
		info "运行版本 ${RUNNING}"
		[ "$RUNNING" = "$VERSION" ] || fail "运行版本与目标不一致，检查 journalctl -u ${UNIT}"
		echo "$STATUS" | python3 -c '
import json,sys
d=json.load(sys.stdin)
store=d.get("store",{})
lim=d.get("limiter",{})
print("    凭据 %s 条，加密 %s" % (store.get("entries","?"), store.get("encrypted")))
print("    会话 %s，限流 %s 次/分，并发 %s" % (d.get("sessions","?"), lim.get("limit","?"), lim.get("maxInFlight","?")))
' 2>/dev/null || true
	else
		info "登录失败（HTTP ${CODE}），跳过版本核对。页面上的版本徽标可人工确认。"
	fi
else
	info "secrets.env 里没有 PROXY_ADMIN_PASSWORD，跳过版本核对"
fi

# ---- 可选：写入限流参数 ------------------------------------------------

if [ "$APPLY_LIMITS" = "1" ]; then
	[ -n "$ADMIN_PASS" ] || fail "缺少后台密码，无法写入限流参数"
	log "写入限流参数"
	CODE=$(login)
	[ "$CODE" = "303" ] || [ "$CODE" = "200" ] || fail "登录失败（HTTP ${CODE}），限流参数未写入"
	curl -s -b "$JAR" -X POST "${BASE}/__admin__/api/settings" \
		-H "Content-Type: application/json" \
		-d '{"rateLimit":2400,"maxInFlight":512,"accountRate":20,"accountBurst":50,"nodeRate":100,"nodeBurst":200,"queueMaxWaitMs":20000}' |
		python3 -c '
import json,sys
d=json.load(sys.stdin)
if d.get("error"):
    print("    失败："+d["error"], file=sys.stderr)
    sys.exit(1)
print("    已写入：会话 %s 次/分，并发 %s，学号 %s/%s，节点 %s/%s" % (
    d.get("rateLimit"), d.get("maxInFlight"), d.get("accountRate"), d.get("accountBurst"),
    d.get("nodeRate"), d.get("nodeBurst")))
' || fail "限流参数写入失败"
fi

echo
echo "完成：${UNIT} 已运行 ${VERSION}"
echo "回滚：cp -p ${BIN}.old ${BIN} && systemctl restart ${UNIT}"
