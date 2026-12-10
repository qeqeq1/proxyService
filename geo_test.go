package main

import (
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestGeoLabelKeepsDomesticLevelsWithoutRepeats(t *testing.T) {
	cases := []struct {
		name    string
		payload pconlineGeo
		want    string
	}{
		{
			name:    "省市同名只留一次",
			payload: pconlineGeo{Pro: "北京市", City: "北京市", Addr: "北京市 腾讯"},
			want:    "北京市",
		},
		{
			name:    "省市区三级拼接",
			payload: pconlineGeo{Pro: "河北省", City: "沧州市", Region: "任丘市"},
			want:    "河北省沧州市任丘市",
		},
		{
			// 境外地址 pro/city 为空，完整描述只在 addr 里，且前面带空格。
			name:    "境外退回 addr",
			payload: pconlineGeo{Addr: " 日本", Err: "noprovince"},
			want:    "日本",
		},
		{
			name:    "境外没有省份也不留空白",
			payload: pconlineGeo{Addr: " 美国加利福尼亚州洛杉矶", Err: "noprovince"},
			want:    "美国加利福尼亚州洛杉矶",
		},
	}
	for _, item := range cases {
		if got := geoLabel(item.payload); got != item.want {
			t.Errorf("%s: geoLabel = %q，期望 %q", item.name, got, item.want)
		}
	}
}

func TestGeoLabelTrimsOverlongAddress(t *testing.T) {
	long := "美国加利福尼亚州洛杉矶TotalServerSolutions数据中心某某某某某某某某某某"
	got := geoLabel(pconlineGeo{Addr: long, Err: "noprovince"})
	if len([]rune(got)) != geoMaxRunes+1 {
		t.Fatalf("截断后长度 = %d，期望 %d（含省略号）", len([]rune(got)), geoMaxRunes+1)
	}
}

func TestPublicIPv4RejectsPrivateAndLoopback(t *testing.T) {
	cases := map[string]bool{
		"82.157.163.150": true,
		"107.150.20.147": true,
		"127.0.0.1":      false,
		"10.0.0.5":       false,
		"192.168.1.1":    false,
		"":               false,
		"not-an-ip":      false,
		"::1":            false,
	}
	for ip, want := range cases {
		if got := publicIPv4(ip); got != want {
			t.Errorf("publicIPv4(%q) = %v，期望 %v", ip, got, want)
		}
	}
}

// lookup 对本地地址不发请求，直接返回空串。
func TestGeoLookupSkipsPrivateAddress(t *testing.T) {
	resolver := newGeoResolver()
	if got := resolver.lookup("127.0.0.1"); got != "" {
		t.Fatalf("回环地址属地 = %q，期望空", got)
	}
	if len(resolver.pending) != 0 {
		t.Fatalf("回环地址不该触发查询，pending = %v", resolver.pending)
	}
}

// 接口返回 GBK，直接当 UTF-8 解析会得到乱码；这里用真实编码的报文验证整条解码链。
func TestParseGeoBodyDecodesGBK(t *testing.T) {
	utf8Body := `{"pro":"河北省","city":"沧州市","region":"任丘市","addr":"河北省沧州市任丘市 联通","err":""}`
	gbkBody, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(utf8Body))
	if err != nil {
		t.Fatal(err)
	}
	if utf8.Valid(gbkBody) {
		t.Fatal("测试报文应当是非法 UTF-8，否则测不到转码")
	}

	label, ok := parseGeoBody(gbkBody)
	if !ok || label != "河北省沧州市任丘市" {
		t.Fatalf("parseGeoBody = %q / %v，期望 河北省沧州市任丘市", label, ok)
	}
}

func TestParseGeoBodyRejectsGarbage(t *testing.T) {
	if _, ok := parseGeoBody([]byte("<html>blocked</html>")); ok {
		t.Fatal("非 JSON 响应不该被当成有效结果")
	}
}
