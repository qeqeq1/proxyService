package main

import "testing"

// 后台禁用必须立刻从调度池里摘掉，不能等心跳或失联判定。
func TestDisabledNodeIsNotPicked(t *testing.T) {
	registry := newNodeRegistry()
	node, err := registry.Register("n1", "tok", "v1", "1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}

	if got := registry.Pick("s1"); got == nil || got.ID != "n1" {
		t.Fatalf("默认应选中 n1，得到 %+v", got)
	}

	node.setDisabled(true)
	if got := registry.Pick("s1"); got != nil {
		t.Fatalf("禁用后仍被选中: %s", got.ID)
	}

	node.setDisabled(false)
	if got := registry.Pick("s1"); got == nil || got.ID != "n1" {
		t.Fatalf("恢复后应重新可选，得到 %+v", got)
	}
}
