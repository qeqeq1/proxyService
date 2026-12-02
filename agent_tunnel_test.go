package main

import (
	"net/url"
	"testing"
)

// controller 地址不带端口时也必须能拨号。
// 之前直接拿 url.Parse 的 Host 去 net.Dial，https://sh2.njust.store 会报
// "missing port in address"，隧道永远建不起来，所有请求退回直连。
func TestTunnelAddress(t *testing.T) {
	cases := map[string]string{
		"https://sh2.njust.store":      "sh2.njust.store:443",
		"https://sh2.njust.store:8443": "sh2.njust.store:8443",
		"http://127.0.0.1":             "127.0.0.1:80",
		"http://127.0.0.1:8081":        "127.0.0.1:8081",
		"https://[2408:8000::1]":       "[2408:8000::1]:443",
	}
	for raw, want := range cases {
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("%s 解析失败: %v", raw, err)
		}
		got, err := tunnelAddress(parsed)
		if err != nil {
			t.Fatalf("%s 计算失败: %v", raw, err)
		}
		if got != want {
			t.Fatalf("%s -> %s，期望 %s", raw, got, want)
		}
	}
}

func TestTunnelAddressRejectsEmptyHost(t *testing.T) {
	parsed, _ := url.Parse("https:///path")
	if _, err := tunnelAddress(parsed); err == nil {
		t.Fatal("缺少 host 时应报错")
	}
}
