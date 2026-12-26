package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

var feishuOwnerID = regexp.MustCompile(`^ou_[A-Za-z0-9_-]+$`)

func IsFeishuOwner(id string) bool { return feishuOwnerID.MatchString(id) }

func PendingFeishuOwner(value string) bool {
	return value == "pair" || strings.HasPrefix(value, "pair:")
}

// The credential itself is returned only to the local installer. Persist a
// verifier in the existing allow_from field, so even older versions fail closed.
func newFeishuPairing() (string, string) {
	code := "CCN-" + rand.Text()[:16]
	return fmt.Sprintf("pair:%d:%x", time.Now().Add(15*time.Minute).Unix(), sha256.Sum256([]byte(code))), code
}

func matchesFeishuPairing(pending, code string) bool {
	fields := strings.Split(pending, ":")
	if len(fields) != 3 || fields[0] != "pair" {
		return false
	}
	exp, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return false
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(code)))
	return subtle.ConstantTimeCompare([]byte(digest), []byte(fields[2])) == 1
}

// Issue a replacement only for a still-pending setup. A paired or explicitly
// configured identity must never be replaced by a setup retry.
func RenewFeishuPairing(project, appID string) (string, error) {
	return updateFeishuPairing(project, appID, "", "")
}

func ClaimFeishuPairing(project, appID, user, code string) error {
	if !IsFeishuOwner(user) || code == "" {
		return fmt.Errorf("invalid private pairing")
	}
	_, err := updateFeishuPairing(project, appID, user, code)
	return err
}

func updateFeishuPairing(project, appID, user, code string) (string, error) {
	configMu.Lock()
	defer configMu.Unlock()

	data, err := os.ReadFile(ConfigPath)
	if err != nil {
		return "", err
	}
	var cfg Config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return "", fmt.Errorf("parse pairing config: %w", err)
	}
	for i, pj := range cfg.Projects {
		if pj.Name != project {
			continue
		}
		for j, pc := range pj.Platforms {
			if (pc.Type != "feishu" && pc.Type != "lark") || pc.Options["app_id"] != appID {
				continue
			}
			pending := stringOption(pc.Options["allow_from"])
			if !PendingFeishuOwner(pending) {
				break
			}
			var nextCode string
			if user == "" {
				user, nextCode = newFeishuPairing()
			} else if !matchesFeishuPairing(pending, code) {
				return "", fmt.Errorf("invalid or expired private pairing")
			}
			lines, trailing := splitConfigLines(string(data))
			spans := buildRawProjectSpans(lines)
			if i >= len(spans) || j >= len(spans[i].platforms) || spans[i].platforms[j].optionsStart < 0 {
				return "", fmt.Errorf("cannot locate pairing target")
			}
			span := spans[i].platforms[j]
			lines = upsertTomlStringKey(lines, span.optionsStart+1, span.optionsEnd, "allow_from", user)
			if err := writeRawConfig(joinConfigLines(lines, trailing)); err != nil {
				return "", err
			}
			return nextCode, nil
		}
	}
	return "", fmt.Errorf("no private pairing pending for this bot")
}
