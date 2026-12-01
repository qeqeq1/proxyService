package main

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// 升级包的安全边界：
//
//  1. 只从 HTTPS 下载，且最终落地的 host 必须在白名单里；
//  2. 内容必须同时通过 sha256 与 Ed25519 验签；
//  3. 目标版本必须高于当前版本（除非显式允许降级）。
//
// 为什么不是只校验 sha256：sha256 由 controller 下发，controller 被入侵就能
// 同时改包和摘要。签名用离线私钥，controller 拿不到私钥，伪造不出能验签的包。

const maxUpdateBytes = 256 << 20

// updatePolicy 是一次升级的本地策略，来自 agent 配置。
type updatePolicy struct {
	PublicKey      ed25519.PublicKey
	AllowedHosts   []string
	AllowDowngrade bool
}

// parseUpdatePublicKey 解析 base64 的 Ed25519 公钥（32 字节）。
func parseUpdatePublicKey(raw string) (ed25519.PublicKey, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	// 64 位十六进制串同时满足 base64 的字符集，会先被 base64 解成 48 字节。
	// 按长度和字符集先判 hex，避免误判。
	var decoded []byte
	var err error
	if len(raw) == ed25519.PublicKeySize*2 && isHexString(raw) {
		decoded, err = hex.DecodeString(raw)
	} else {
		decoded, err = base64.StdEncoding.DecodeString(raw)
	}
	if err != nil {
		return nil, errors.New("公钥既不是 base64 也不是 hex")
	}
	if len(decoded) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("公钥长度应为 %d 字节，实际 %d", ed25519.PublicKeySize, len(decoded))
	}
	return ed25519.PublicKey(decoded), nil
}

// isHexString 判断是否只由十六进制字符组成。
func isHexString(raw string) bool {
	for _, char := range raw {
		switch {
		case char >= '0' && char <= '9':
		case char >= 'a' && char <= 'f':
		case char >= 'A' && char <= 'F':
		default:
			return false
		}
	}
	return raw != ""
}

// downloadVerified 下载升级包并完成全部校验，返回可以落盘的内容。
func downloadVerified(update agentUpdate, policy updatePolicy, controllerURL, nodeID, token string) ([]byte, error) {
	if policy.PublicKey == nil {
		return nil, errors.New("未配置升级公钥，拒绝安装任何升级包")
	}
	if update.Signature == "" {
		return nil, errors.New("升级指令没有签名")
	}

	// 相对路径表示「从 controller 下载」：同源、走已经建立的可信通道，
	// 不需要再按 host 白名单校验；绝对地址才要求 HTTPS + 白名单。
	target := update.URL
	relative := strings.HasPrefix(target, "/")
	if relative {
		if controllerURL == "" {
			return nil, errors.New("相对更新地址需要 controller 地址")
		}
		target = strings.TrimRight(controllerURL, "/") + target
	}

	parsed, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return nil, errors.New("升级包地址协议不支持")
	}
	if !relative {
		if parsed.Scheme != "https" {
			return nil, errors.New("升级包必须通过 HTTPS 下载")
		}
		if !hostAllowed(parsed.Hostname(), policy.AllowedHosts) {
			return nil, fmt.Errorf("升级包 host %q 不在白名单内", parsed.Hostname())
		}
	}

	client := &http.Client{
		Timeout: 5 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if relative {
				// 同源下载仍然禁止跳到别的 host。
				if req.URL.Host != parsed.Host {
					return fmt.Errorf("重定向到了意外的 host %q", req.URL.Hostname())
				}
				return nil
			}
			if req.URL.Scheme != "https" {
				return errors.New("重定向到了非 HTTPS 地址")
			}
			if !hostAllowed(req.URL.Hostname(), policy.AllowedHosts) {
				return fmt.Errorf("重定向到了白名单之外的 host %q", req.URL.Hostname())
			}
			return nil
		},
	}

	request, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	if relative {
		request.Header.Set("X-Node-ID", nodeID)
		request.Header.Set("X-Node-Token", token)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载返回 %d", response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxUpdateBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxUpdateBytes {
		return nil, errors.New("升级包超过 256MB 上限")
	}

	if err := verifyUpdateContent(body, update, policy); err != nil {
		return nil, err
	}
	return body, nil
}

// verifyUpdateContent 对已下载的内容做摘要与签名校验，与网络下载解耦，便于测试。
func verifyUpdateContent(body []byte, update agentUpdate, policy updatePolicy) error {
	if policy.PublicKey == nil {
		return errors.New("未配置升级公钥，拒绝安装任何升级包")
	}
	if update.Signature == "" {
		return errors.New("升级指令没有签名")
	}
	sum := sha256.Sum256(body)
	if actual := hex.EncodeToString(sum[:]); !strings.EqualFold(actual, update.SHA256) {
		return fmt.Errorf("sha256 不匹配：得到 %s", actual)
	}
	signature, err := base64.StdEncoding.DecodeString(update.Signature)
	if err != nil {
		return errors.New("签名不是合法的 base64")
	}
	if !ed25519.Verify(policy.PublicKey, body, signature) {
		return errors.New("升级包签名校验失败")
	}
	return nil
}

func hostAllowed(host string, allowed []string) bool {
	host = strings.ToLower(host)
	for _, item := range allowed {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if host == item || strings.HasSuffix(host, "."+item) {
			return true
		}
	}
	return false
}

// compareVersions 比较两个版本号，返回 -1 / 0 / 1。
//
// 只认 `v?x.y.z` 形式；无法解析的一律当 0.0.0，"dev" 也是这样，所以
// 开发版永远可以被正式版覆盖，而正式版不会被 dev 覆盖。
func compareVersions(left, right string) int {
	l1, l2, l3 := versionParts(left)
	r1, r2, r3 := versionParts(right)
	if l1 != r1 {
		return sign(l1 - r1)
	}
	if l2 != r2 {
		return sign(l2 - r2)
	}
	return sign(l3 - r3)
}

func versionParts(raw string) (int, int, int) {
	clean := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if index := strings.IndexAny(clean, "-+"); index >= 0 {
		clean = clean[:index]
	}
	segments := strings.Split(clean, ".")
	value := func(index int) int {
		if index >= len(segments) {
			return 0
		}
		number, err := strconv.Atoi(segments[index])
		if err != nil || number < 0 {
			return 0
		}
		return number
	}
	return value(0), value(1), value(2)
}

func sign(value int) int {
	switch {
	case value < 0:
		return -1
	case value > 0:
		return 1
	default:
		return 0
	}
}

// installUpdate 把校验过的内容写进临时文件并替换自身。
func installUpdate(content []byte, executable string) error {
	tempFile := executable + ".new"
	file, err := os.OpenFile(tempFile, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := file.Write(content); err != nil {
		file.Close()
		os.Remove(tempFile)
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		os.Remove(tempFile)
		return err
	}
	if err := file.Close(); err != nil {
		os.Remove(tempFile)
		return err
	}

	backup := executable + ".old"
	_ = os.Remove(backup)
	if err := os.Rename(executable, backup); err != nil {
		os.Remove(tempFile)
		return err
	}
	if err := os.Rename(tempFile, executable); err != nil {
		_ = os.Rename(backup, executable)
		return err
	}
	return nil
}
