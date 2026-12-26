package config

import (
	"strings"
	"testing"
)

func TestPairingExpiryAndScope(t *testing.T) {
	pending, code := newFeishuPairing()
	parts := strings.Split(pending, ":")
	if !matchesFeishuPairing(pending, code) || strings.Contains(pending, code) || matchesFeishuPairing("pair:1:"+parts[2], code) || matchesFeishuPairing(pending, "bad") {
		t.Fatal("pairing must require a valid unexpired challenge")
	}
}
