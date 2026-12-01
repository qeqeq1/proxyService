package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestValidateAllowlistValue(t *testing.T) {
	if err := validateAllowlistValue("*.njust.edu.cn"); err != nil {
		t.Fatalf("valid suffix rejected: %v", err)
	}
	if err := validateAllowlistValue("202.119.0.0/16"); err != nil {
		t.Fatalf("valid CIDR rejected: %v", err)
	}
	bad := []string{"", "*", "0.0.0.0/0", "::/0", "a b", "  "}
	for _, value := range bad {
		if err := validateAllowlistValue(value); err == nil {
			t.Errorf("%q should be rejected", value)
		}
	}
}

func TestAdminSessionStore(t *testing.T) {
	store := newAdminSessionStore()
	token := store.create()
	if !store.valid(token) {
		t.Fatal("fresh token must be valid")
	}
	store.drop(token)
	if store.valid(token) {
		t.Fatal("dropped token must be invalid")
	}
	if store.valid("") {
		t.Fatal("empty token must be invalid")
	}
}

func TestLoginGuardBlocksAfterFailures(t *testing.T) {
	guard := newLoginGuard()
	now := time.Now()
	for i := 0; i < adminLoginMaxFail; i++ {
		if !guard.allow("1.2.3.4", now) {
			t.Fatalf("attempt %d should be allowed", i)
		}
		guard.fail("1.2.3.4", now)
	}
	if guard.allow("1.2.3.4", now) {
		t.Fatal("should be blocked after max failures")
	}
	if !guard.allow("5.6.7.8", now) {
		t.Fatal("other IP must not be affected")
	}
}

func TestAllowlistStoreAddRemoveAndBuild(t *testing.T) {
	config, err := openConfigStore(filepath.Join(t.TempDir(), "config.db"))
	if err != nil {
		t.Fatalf("open config: %v", err)
	}
	defer config.close()
	store := newAllowlistStore(config, []string{"*.njust.edu.cn"}, "", "")

	if err := store.add("*.example.org", "admin"); err != nil {
		t.Fatalf("add: %v", err)
	}
	if err := store.add("*.example.org", "admin"); err == nil {
		t.Fatal("duplicate must be rejected")
	}

	policy, err := store.build()
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if len(policy.allowedSuffixes) != 2 {
		t.Fatalf("suffixes = %v, want 2", policy.allowedSuffixes)
	}

	if err := store.remove("*.example.org"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := store.remove("*.example.org"); err == nil {
		t.Fatal("removing a missing entry must fail")
	}

	reloaded := newAllowlistStore(config, []string{"*.njust.edu.cn"}, "", "")
	if len(reloaded.extra) != 0 {
		t.Fatalf("persisted entries = %v, want empty", reloaded.extra)
	}
}
