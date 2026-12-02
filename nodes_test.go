package main

import (
	"testing"
	"time"
)

func TestNodeRegistryTokenAndSticky(t *testing.T) {
	registry := newNodeRegistry()
	_, err := registry.Register("a", "shared-token", "v0.2.0", "1.1.1.1")
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, err := registry.Register("b", "shared-token", "v0.2.0", "2.2.2.2"); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if _, err := registry.Register("a", "wrong-token", "", ""); err == nil {
		t.Fatal("mismatched token must be rejected")
	}

	picked := registry.Pick("session-1")
	if picked == nil {
		t.Fatal("expected a node")
	}
	registry.Bind("session-1", picked.ID)
	for i := 0; i < 5; i++ {
		if again := registry.Pick("session-1"); again == nil || again.ID != picked.ID {
			t.Fatalf("sticky pick changed node on attempt %d", i)
		}
	}

	picked.freeze(time.Now(), "")
	if next := registry.Pick("session-1"); next == nil || next.ID == picked.ID {
		t.Fatal("a draining node must not be picked")
	}
}

func TestNodeFreezeRecoversAfterCooldown(t *testing.T) {
	node := newNode("a", "token")
	node.freeze(time.Now(), "10.0.0.1")
	if node.pickable(time.Now()) {
		t.Fatal("frozen node must be unavailable during cooldown")
	}
	if !node.pickable(time.Now().Add(nodeFreezeCooldown + time.Second)) {
		t.Fatal("node must become pickable again after cooldown")
	}
}

func TestNodeCleanupRemovesStale(t *testing.T) {
	registry := newNodeRegistry()
	node, _ := registry.Register("a", "token", "", "")
	node.mu.Lock()
	node.LastSeen = time.Now().Add(-3 * time.Minute)
	node.mu.Unlock()

	removed := registry.Cleanup(time.Now())
	if len(removed) != 1 || removed[0] != "a" {
		t.Fatalf("removed = %v, want [a]", removed)
	}
	if registry.get("a") != nil {
		t.Fatal("stale node should be gone")
	}
}

func TestParseNodeTokens(t *testing.T) {
	tokens := parseNodeTokens("bj-1:tok-a, sh-1:tok-b , broken, :empty")
	if tokens["bj-1"] != "tok-a" || tokens["sh-1"] != "tok-b" {
		t.Fatalf("tokens = %v", tokens)
	}
	if len(tokens) != 2 {
		t.Fatalf("malformed entries must be skipped, got %v", tokens)
	}
}

func TestExpectedNodeTokenPrefersPerNode(t *testing.T) {
	server := &proxyServer{
		agentToken: "shared",
		nodeTokens: map[string]string{"bj-1": "tok-a"},
	}
	if got := server.expectedNodeToken("bj-1"); got != "tok-a" {
		t.Fatalf("per-node token = %q, want tok-a", got)
	}
	if got := server.expectedNodeToken("sh-1"); got != "shared" {
		t.Fatalf("fallback token = %q, want shared", got)
	}
}

func TestAgentUpdateFor(t *testing.T) {
	server := &proxyServer{
		agentTargetVersion: "v0.3.0",
		agentUpdateURL:     "https://example.com/agent",
		agentUpdateSHA:     "abc123",
		agentUpdateSig:     "sig",
	}
	if update := server.agentUpdateFor("v0.3.0", "amd64"); update != nil {
		t.Fatal("matching version must not trigger an update")
	}
	update := server.agentUpdateFor("v0.2.0", "amd64")
	if update == nil || update.Version != "v0.3.0" || update.SHA256 != "abc123" {
		t.Fatalf("update = %+v", update)
	}

	partial := &proxyServer{agentTargetVersion: "v0.3.0"}
	if partial.agentUpdateFor("v0.2.0", "amd64") != nil {
		t.Fatal("target version without a download url must not produce a command")
	}
}

func TestDeliverStartedMarksPending(t *testing.T) {
	node := newNode("a", "token")
	pending := &pendingTask{result: make(chan *agentResult, 1)}
	node.waiting["t1"] = pending

	if !node.deliverStarted("t1") {
		t.Fatal("known task should accept started")
	}
	if !pending.isStarted() {
		t.Fatal("pending task must be marked started")
	}
	if node.deliverStarted("unknown") {
		t.Fatal("unknown task id must not be accepted")
	}
}

func TestPickExcludingSkipsTriedNode(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("a", "token", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Register("b", "token", "", ""); err != nil {
		t.Fatal(err)
	}

	picked := registry.PickExcluding("s1", map[string]bool{"a": true})
	if picked == nil || picked.ID != "b" {
		t.Fatalf("picked = %v, want b", picked)
	}

	if picked := registry.PickExcluding("s1", map[string]bool{"a": true, "b": true}); picked != nil {
		t.Fatal("all nodes excluded should return nil")
	}
}

func TestQuarantineSkippedForSingleNode(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("solo", "token", "", ""); err != nil {
		t.Fatal(err)
	}
	registry.Quarantine("solo", 30*time.Second)

	// 只有一个节点时必须继续用它，否则等于停服。
	if picked := registry.Pick("s1"); picked == nil || picked.ID != "solo" {
		t.Fatalf("single node must stay selectable, got %v", picked)
	}
}

func TestQuarantineWorksWithBackup(t *testing.T) {
	registry := newNodeRegistry()
	if _, err := registry.Register("a", "token", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.Register("b", "token", "", ""); err != nil {
		t.Fatal(err)
	}
	registry.Quarantine("a", 30*time.Second)

	if picked := registry.Pick("s1"); picked == nil || picked.ID != "b" {
		t.Fatalf("expected backup node b, got %v", picked)
	}
}

func TestPickFallsBackWhenAllDraining(t *testing.T) {
	registry := newNodeRegistry()
	first, _ := registry.Register("a", "token", "", "")
	second, _ := registry.Register("b", "token", "", "")
	now := time.Now()
	for _, node := range []*agentNode{first, second} {
		node.mu.Lock()
		node.State = "draining"
		node.DrainUntil = now.Add(30 * time.Second)
		node.mu.Unlock()
	}

	if picked := registry.Pick("s1"); picked == nil {
		t.Fatal("all-draining should still return a fallback node")
	}
}

// 权重高的节点在同样并发下应当优先被选中。
func TestPickPrefersHigherWeight(t *testing.T) {
	registry := newNodeRegistry()
	low, err := registry.Register("low", "token", "", "")
	if err != nil {
		t.Fatal(err)
	}
	high, err := registry.Register("high", "token", "", "")
	if err != nil {
		t.Fatal(err)
	}
	low.mu.Lock()
	low.Weight, low.Inflight = 10, 1
	low.mu.Unlock()
	high.mu.Lock()
	high.Weight, high.Inflight = 100, 0
	high.mu.Unlock()

	// 低权重节点 1 并发即得 0.1 分，高权重 0 并发得 0 分，应选后者。
	if picked := registry.Pick("s1"); picked == nil || picked.ID != "high" {
		t.Fatalf("picked = %v, want high", picked)
	}
}

// 达到并发上限的节点不能再接任务。
func TestPickSkipsNodeAtCapacity(t *testing.T) {
	registry := newNodeRegistry()
	busy, err := registry.Register("busy", "token", "", "")
	if err != nil {
		t.Fatal(err)
	}
	spare, err := registry.Register("spare", "token", "", "")
	if err != nil {
		t.Fatal(err)
	}
	busy.mu.Lock()
	busy.Weight, busy.MaxTasks, busy.Inflight = 1000, 1, 1
	busy.mu.Unlock()
	spare.mu.Lock()
	spare.Weight, spare.Inflight = 1, 0
	spare.mu.Unlock()

	if picked := registry.Pick("s2"); picked == nil || picked.ID != "spare" {
		t.Fatalf("picked = %v, want spare", picked)
	}
}
