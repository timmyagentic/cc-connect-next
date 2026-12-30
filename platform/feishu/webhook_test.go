package feishu

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/timmyagentic/codex-on-lark/core"
)

// Exercise the SDK's normal signature and decryption path, not just onMessage.
func signedWebhookRequest(t *testing.T, p *Platform, event any) *http.Request {
	t.Helper()
	plain, err := json.Marshal(map[string]any{
		"schema": "2.0", "header": map[string]string{"event_type": "im.message.receive_v1"}, "event": event,
	})
	if err != nil {
		t.Fatal(err)
	}
	key := sha256.Sum256([]byte(p.encryptKey))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	buf := make([]byte, aes.BlockSize+len(plain))
	iv := buf[:aes.BlockSize]
	rand.Read(iv)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(buf[aes.BlockSize:], plain)
	body := `{"encrypt":"` + base64.StdEncoding.EncodeToString(buf) + `"}`
	req := httptest.NewRequest(http.MethodPost, p.callbackPath, bytes.NewBufferString(body))
	stamp := strconv.FormatInt(time.Now().Unix(), 10)
	req.Header.Set(larkevent.EventRequestTimestamp, stamp)
	req.Header.Set(larkevent.EventRequestNonce, "nonce")
	req.Header.Set(larkevent.EventSignature, larkevent.Signature(stamp, "nonce", p.encryptKey, body))
	return req
}

func TestWebhook_QueuedMessageLifetime(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop bool
	}{
		{"after HTTP response", false},
		{"after platform stop", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := observationPlatform()
			p.appID, p.port, p.callbackPath, p.encryptKey = t.Name(), "0", "/events", "test-key"
			p.userNameCache.Store("ou_sender", "Sender")
			p.chatNameCache.Store("oc_group", "Group")
			var received []string
			if err := p.Start(func(_ core.Platform, m *core.Message) { received = append(received, m.MessageID) }); err != nil {
				t.Fatal(err)
			}
			stop := func() {
				if err := p.Stop(); err != nil {
					t.Errorf("stop webhook platform: %v", err)
				}
			}
			if !tc.stop {
				t.Cleanup(stop)
			}
			event := makeSharedTestEvent("om_queued", "oc_group", "group", "ou_sender", true)
			key := p.makeSessionKey(event.Event.Message, "oc_group", "ou_sender")
			req := signedWebhookRequest(t, p, event.Event)
			// Hold this session's FIFO until net/http has canceled the request.
			unblock := make(chan struct{})
			p.enqueueInboundDispatch(key, func() { <-unblock })
			ctx, cancel := context.WithCancel(req.Context())
			w := httptest.NewRecorder()
			p.getServer().Handler.ServeHTTP(w, req.WithContext(ctx))
			cancel()
			if tc.stop {
				stop()
			}
			done := make(chan struct{})
			p.enqueueInboundDispatch(key, func() { close(done) })
			close(unblock)
			if w.Code != http.StatusOK {
				t.Fatalf("webhook returned %d: %s", w.Code, w.Body.String())
			}
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("inbound queue did not drain")
			}
			if tc.stop && len(received) != 0 {
				t.Fatalf("dispatched after shutdown: %v", received)
			}
			if !tc.stop && (len(received) != 1 || received[0] != "om_queued") {
				t.Fatalf("webhook acknowledged, received = %v, want [om_queued]", received)
			}
		})
	}
}
