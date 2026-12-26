package config

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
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

// The installer can recover the same challenge until expiry without storing
// its plaintext. Scope it to the project and bot and never extend its life
// on read. Successful pairing replaces the marker with the user's open_id.
func newFeishuPairing(project, appID, secret string) (string, string) {
	pending := fmt.Sprintf("pair:v2:%d:%s", time.Now().Add(15*time.Minute).Unix(), rand.Text())
	return pending, activeFeishuCode(pending, project, appID, secret)
}

func activeFeishuCode(pending, project, appID, secret string) string {
	fields := strings.Split(pending, ":")
	if len(fields) != 4 || fields[0] != "pair" || fields[1] != "v2" || fields[3] == "" || secret == "" {
		return ""
	}
	exp, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || time.Now().Unix() >= exp {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "cc-connect-next/feishu-pairing\x00%s\x00%s\x00%s", project, appID, pending)
	return "CCN-" + base32.StdEncoding.EncodeToString(mac.Sum(nil)[:10])
}

// Return a live code or issue one for an expired pending setup. A paired or explicitly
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
				continue
			}
			if groupOnly, _ := pc.Options["group_only"].(bool); groupOnly {
				return "", fmt.Errorf("private pairing is unavailable when group_only = true; set an explicit allow_from or disable group_only")
			}
			secret := stringOption(pc.Options["app_secret"])
			if secret == "" {
				return "", fmt.Errorf("missing bot credential")
			}
			active := activeFeishuCode(pending, project, appID, secret)
			var nextCode string
			if user == "" {
				if active != "" {
					return active, nil
				}
				user, nextCode = newFeishuPairing(project, appID, secret)
			} else if active == "" || !hmac.Equal([]byte(active), []byte(code)) {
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
