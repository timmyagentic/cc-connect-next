package feishu

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/timmyagentic/codex-on-lark/core"
)

type managementBotDisplay struct{ openID, name, avatarURL string }

// A signed image URL is a credential. Only retain unsigned, simple HTTPS
// image paths on the platform's own hosts, never arbitrary config URLs.
var publicBotAvatar = regexp.MustCompile(`^https://(?:[a-z0-9-]+\.)*(?:feishucdn\.com|larksuitecdn\.com|feishu\.cn|larksuite\.com)/[A-Za-z0-9_./~-]+\.(?:png|jpg|jpeg|webp)$`)

func (p *Platform) rememberBotDisplay(openID string, appName, avatar any) {
	// These optional fields must not break identity resolution when a server
	// sends an unexpected type. Cache only the display values, not the body.
	name, _ := appName.(string)
	url, _ := avatar.(string)
	if len(url) > 1024 || strings.Contains(url, "..") || !publicBotAvatar.MatchString(url) || (p.appSecret != "" && strings.Contains(url, p.appSecret)) {
		url = ""
	}
	if len(name) > 256 || (p.appSecret != "" && strings.Contains(name, p.appSecret)) {
		name = ""
	}
	p.mu.Lock()
	p.botDisplay = managementBotDisplay{strings.TrimSpace(openID), name, url}
	p.mu.Unlock()
}

func (p *Platform) ManagementBotIdentity() (name, avatarURL string, unavailable bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.botIdentityErr != nil || p.botOpenID == "" || p.botDisplay.openID != p.botOpenID {
		return "", "", p.botIdentityErr != nil
	}
	return p.botDisplay.name, p.botDisplay.avatarURL, false
}

// ManagementBotPolicy reads the effective policy without creating a new SDK
// client or asking the server for any chat or user information.
func (p *Platform) ManagementBotPolicy() core.ManagementBotPolicy {
	return core.ManagementBotPolicy{
		AllowFrom: strings.TrimSpace(p.allowFrom), AllowChat: strings.TrimSpace(p.allowChat),
		GroupOnly: p.groupOnly, GroupContext: p.groupContext.enabled, ThreadIsolation: p.threadMode.String(),
		GroupReplyAll: p.groupReplyAll && len(p.groupReplyAllChats) == 0, GroupReplyAllChatCount: len(p.groupReplyAllChats),
		GroupReplyAllChatKey: core.BindingFingerprint(strings.Join(slices.Sorted(maps.Keys(p.groupReplyAllChats)), "\x00")),
		GroupSharedSession:   p.shareSessionInChannel || p.defaultGroupSharing,
	}
}

// ConfiguredBotPolicy projects the same defaults and compatibility aliases as
// newPlatform without constructing a platform for a not-yet-loaded binding.
func ConfiguredBotPolicy(opts map[string]any) *core.ManagementBotPolicy {
	p := &Platform{}
	var err error
	if p.threadMode, err = parseThreadIsolationMode(opts["thread_isolation"]); err != nil {
		return nil
	}
	if p.groupContext, err = parseGroupContextConfig(opts); err != nil {
		return nil
	}
	if p.groupReplyAllChats, err = parseGroupReplyAllChats(opts["group_reply_all_chats"]); err != nil {
		return nil
	}
	p.allowFrom, _ = opts["allow_from"].(string)
	p.allowChat, _ = opts["allow_chat"].(string)
	p.groupOnly, _ = opts["group_only"].(bool)
	p.groupReplyAll, _ = opts["group_reply_all"].(bool)
	if mention, ok := opts["require_mention"].(bool); ok && !mention {
		p.groupReplyAll = true
	}
	var configured bool
	p.shareSessionInChannel, configured = opts["share_session_in_channel"].(bool)
	p.defaultGroupSharing = !configured && defaultShareSessionInChannel
	policy := p.ManagementBotPolicy()
	return &policy
}
