package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		left, right string
		want        int
	}{
		{"v1.2.3", "v1.2.3", 0},
		{"1.2.3", "v1.2.3", 0},
		{"v1.2.4", "v1.2.3", 1},
		{"v1.3.0", "v1.2.9", 1},
		{"v0.2.0", "v0.10.0", -1},
		{"dev", "v0.0.1", -1},
		{"v1.0.0-rc1", "v1.0.0", 0},
	}
	for _, item := range cases {
		if got := compareVersions(item.left, item.right); got != item.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", item.left, item.right, got, item.want)
		}
	}
}

func TestHostAllowed(t *testing.T) {
	allowed := []string{"github.com", "objects.githubusercontent.com"}
	if !hostAllowed("github.com", allowed) {
		t.Fatal("exact host should pass")
	}
	if !hostAllowed("api.github.com", allowed) {
		t.Fatal("subdomain of an allowed host should pass")
	}
	if hostAllowed("evil.com", allowed) {
		t.Fatal("unknown host must be rejected")
	}
	// 后缀匹配不能放过 github.com.evil.com。
	if hostAllowed("github.com.evil.com", allowed) {
		t.Fatal("lookalike host must be rejected")
	}
}

func TestVerifyUpdateContent(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	body := []byte("agent binary content")
	sum := sha256.Sum256(body)
	signature := ed25519.Sign(privateKey, body)

	policy := updatePolicy{PublicKey: publicKey}
	update := agentUpdate{
		SHA256:    hex.EncodeToString(sum[:]),
		Signature: base64.StdEncoding.EncodeToString(signature),
	}

	if err := verifyUpdateContent(body, update, policy); err != nil {
		t.Fatalf("valid package rejected: %v", err)
	}

	tampered := append([]byte(nil), body...)
	tampered[0] ^= 0xff
	if err := verifyUpdateContent(tampered, update, policy); err == nil {
		t.Fatal("tampered content must be rejected")
	}

	wrongSignature := update
	wrongSignature.Signature = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	if err := verifyUpdateContent(body, wrongSignature, policy); err == nil {
		t.Fatal("invalid signature must be rejected")
	}

	if err := verifyUpdateContent(body, update, updatePolicy{}); err == nil {
		t.Fatal("missing public key must reject everything")
	}
	if err := verifyUpdateContent(body, agentUpdate{SHA256: update.SHA256}, policy); err == nil {
		t.Fatal("missing signature must be rejected")
	}
}

func TestAgentUpdateForDefaultsToControllerArtifact(t *testing.T) {
	server := &proxyServer{
		agentTargetVersion: "v0.4.0",
		artifactPath:       "/tmp/agent",
		artifactHash:       "abc123",
		agentUpdateSig:     "sig",
	}

	update := server.agentUpdateFor("v0.3.0", "amd64")
	if update == nil {
		t.Fatal("expected an update command")
	}
	if update.URL != "/__agent__/artifact" {
		t.Fatalf("url = %q, want the controller artifact path", update.URL)
	}
	if update.SHA256 != "abc123" {
		t.Fatalf("sha = %q, want the computed artifact hash", update.SHA256)
	}

	server.agentUpdateSig = ""
	if server.agentUpdateFor("v0.3.0", "amd64") != nil {
		t.Fatal("an unsigned package must never be pushed")
	}

	server.agentUpdateSig = "sig"
	server.agentTargetVersion = "v0.3.0"
	if server.agentUpdateFor("v0.3.0", "amd64") != nil {
		t.Fatal("same version must not trigger an update")
	}
}
