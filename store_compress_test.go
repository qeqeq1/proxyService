package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

// 压缩写入后必须能完整读回，且落库前缀应当是 NJP2。
func TestStoreCompressionRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	key := bytes.Repeat([]byte{0x42}, 32)
	store, err := newSessionStore(path, key, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()

	expiry := time.Now().Add(720 * time.Hour)
	cookies := []storedCookie{
		{Name: "CASTGC", Value: "TGT-1234567890-abcdef", Domain: "ids.njust.edu.cn", Path: "/", Expires: expiry},
		{Name: "JSESSIONID", Value: "ABC123DEF456", Domain: "ids.njust.edu.cn", Path: "/authserver", Expires: expiry},
		{Name: "MOD_AUTH_CAS", Value: "MOD_AUTH_ST-abcdef", Domain: "bkjw.njust.edu.cn", Path: "/", Expires: expiry},
	}
	store.put(storeEntry{
		SessionID: "session-1",
		CreatedAt: time.Now(),
		LastSeen:  time.Now(),
		Cookies:   cookies,
		RemoteIP:  "1.2.3.4",
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/146.0.0.0 Safari/537.36 LiKeCheng/1.2.1.10122",
		Account:   "922110800724",
	})

	got, ok := store.get("session-1")
	if !ok {
		t.Fatal("读不回刚写入的会话")
	}
	if len(got.Cookies) != 3 || got.Account != "922110800724" || got.RemoteIP != "1.2.3.4" {
		t.Fatalf("解出的内容不对: %+v", got)
	}

	var payload []byte
	if err := store.db.QueryRow(`SELECT payload FROM sessions WHERE id = ?`, "session-1").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(payload, []byte(storeMagicSealedGzip)) {
		t.Fatalf("落库前缀 = %q, 期望 %q", payload[:4], storeMagicSealedGzip)
	}
}

// 旧格式（未压缩加密）仍要能读，不能强制迁移。
func TestStoreReadsLegacySealedPayload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	key := bytes.Repeat([]byte{0x11}, 32)
	store, err := newSessionStore(path, key, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()

	// 手工构造一条 NJP1 记录：加密但不压缩。
	entry := storeEntry{
		SessionID: "legacy-1",
		CreatedAt: time.Now(),
		LastSeen:  time.Now(),
		Cookies: []storedCookie{
			{Name: "CASTGC", Value: "old", Domain: "ids.njust.edu.cn", Path: "/", Expires: time.Now().Add(time.Hour)},
		},
	}
	plain := mustJSON(t, entry)
	sealed := mustSealWithoutGzip(t, key, plain)
	if _, err := store.db.Exec(
		`INSERT INTO sessions (id, created_at, last_seen, expires_at, payload) VALUES (?, ?, ?, ?, ?)`,
		"legacy-1", time.Now().Unix(), time.Now().Unix(), time.Now().Add(time.Hour).Unix(), sealed,
	); err != nil {
		t.Fatal(err)
	}

	got, ok := store.get("legacy-1")
	if !ok || len(got.Cookies) != 1 || got.Cookies[0].Name != "CASTGC" {
		t.Fatalf("旧格式读取失败: %+v", got)
	}
}

// 明文模式（没有 key）保持不压缩，行为与之前一致。
func TestStorePlainModeUnchanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := newSessionStore(path, nil, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()

	store.put(storeEntry{
		SessionID: "plain-1",
		CreatedAt: time.Now(),
		LastSeen:  time.Now(),
		Cookies: []storedCookie{
			{Name: "CASTGC", Value: "x", Domain: "ids.njust.edu.cn", Path: "/", Expires: time.Now().Add(time.Hour)},
		},
	})

	var payload []byte
	if err := store.db.QueryRow(`SELECT payload FROM sessions WHERE id = ?`, "plain-1").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(payload, []byte(storeMagicPlain)) {
		t.Fatalf("明文模式前缀 = %q", payload[:4])
	}
	if got, ok := store.get("plain-1"); !ok || len(got.Cookies) != 1 {
		t.Fatal("明文模式读取失败")
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// mustSealWithoutGzip 手工构造旧格式：NJP1 + nonce + 密文，不带压缩。
func mustSealWithoutGzip(t *testing.T, key, plain []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	header := append([]byte(storeMagicSealed), nonce...)
	return gcm.Seal(header, nonce, plain, nil)
}
