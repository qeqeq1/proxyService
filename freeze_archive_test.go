package main

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFreezeArchiveSaveListAndBody(t *testing.T) {
	archive := newFreezeArchive(filepath.Join(t.TempDir(), "freezes"))
	archive.Save(freezeCase{
		Account: "923116850201",
		Host:    "ids.njust.edu.cn",
		Path:    "/authserver/login",
		NodeID:  "bj-1",
		Status:  200,
	}, []byte("<html>冻结 10.0.0.8</html>"))

	items := archive.List()
	if len(items) != 1 {
		t.Fatalf("items = %d, want 1", len(items))
	}
	if items[0].Account != "923116850201" || items[0].Size == 0 {
		t.Fatalf("item = %+v", items[0])
	}

	body, ok := archive.Body(items[0].ID)
	if !ok || !strings.Contains(string(body), "冻结") {
		t.Fatal("body should be readable by id")
	}

	if _, ok := archive.Body("../etc/passwd"); ok {
		t.Fatal("path traversal must be rejected")
	}
	if _, ok := archive.Body("missing"); ok {
		t.Fatal("unknown id must return false")
	}

	// 重新加载应能读到同一条记录。
	reloaded := newFreezeArchive(archive.dir)
	if err := reloaded.load(); err != nil {
		t.Fatal(err)
	}
	if len(reloaded.List()) != 1 {
		t.Fatal("reload should find the persisted case")
	}
}

func TestFreezeHelperParsing(t *testing.T) {
	if got := hostOf("https://bkjw.njust.edu.cn/njlgdx/xskb.do?x=1"); got != "bkjw.njust.edu.cn" {
		t.Fatalf("host = %q", got)
	}
	if got := pathOf("https://bkjw.njust.edu.cn/njlgdx/xskb.do?x=1"); got != "/njlgdx/xskb.do" {
		t.Fatalf("path = %q", got)
	}
	if got := shortSessionID("abcdefghijklmnop"); len(got) != 12 {
		t.Fatalf("short id = %q", got)
	}
}
