package config

import (
	"strings"
	"testing"
)

func TestPairingExpiryAndScope(t *testing.T) {
	pending, code := newFeishuPairing("one", "app", "test")
	if code == "" || activeFeishuCode(pending, "one", "app", "test") != code || strings.Contains(pending, code) {
		t.Fatal("challenge was not recoverable or stored in plaintext")
	}
	if activeFeishuCode(pending, "two", "app", "test") == code || activeFeishuCode(pending, "one", "other", "test") == code || activeFeishuCode(pending, "one", "app", "changed") == code {
		t.Fatal("challenge crossed a bot or project boundary")
	}
	for _, v := range []string{"pair", "pair:v2:1:expired", "pair:v2:bad:broken", "ou_bound"} {
		if activeFeishuCode(v, "one", "app", "test") != "" {
			t.Fatal("inactive pairing accepted")
		}
	}
}
