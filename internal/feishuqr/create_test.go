package feishuqr

import (
	"strings"
	"testing"
)

func TestNewAppURLRejectsUpdateAndMalformedLinks(t *testing.T) {
	for _, raw := range []string{
		"https://open.feishu.cn/scan?clientID=existing&user_code=sample",
		"https://open.feishu.cn/scan?user_code=sample%zz",
		"javascript:sample",
	} {
		if link, err := NewAppURL(raw); err == nil || link != "" || strings.Contains(err.Error(), "sample") {
			t.Fatal("expected rejection without exposing the verification URL")
		}
	}
}
