// Package feishuqr builds the app creation link shared by CLI and Web setup.
package feishuqr

import (
	"errors"
	"net/url"
)

const defaultAvatar = "https://codex-on-lark.timmyagentic.si/icons/a7.png"

// NewAppURL applies the registration SDK's AppPreset and CreateOnly
// options to the returned verification URL. The scanning user can edit the
// preset before submitting. Never use an existing app's update link.
func NewAppURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return "", errors.New("invalid registration URL")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || q.Has("clientID") {
		return "", errors.New("invalid new app registration parameters")
	}
	q.Set("avatar", defaultAvatar)
	// Feishu resolves {user} for the person scanning the code.
	q.Set("name", "{user}的 Codex on Lark")
	q.Set("createOnly", "true")
	u.RawQuery = q.Encode()
	return u.String(), nil
}
