package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	"github.com/timmyagentic/cc-connect-next/core"
)

const (
	defaultGroupContextMessages = 20
	defaultGroupContextMinutes  = 30
	defaultGroupContextChars    = 8000
	maxGroupContextMessages     = 100
	maxGroupContextMinutes      = 1440
	minGroupContextChars        = 512
	maxGroupContextChars        = 32000
	groupContextPageSize        = 50
	groupContextMaxPages        = 4
)

type groupContextConfig struct {
	enabled         bool
	includePeerBots bool
	maxMessages     int
	minutes         int
	maxChars        int
}

func parseGroupContextConfig(opts map[string]any) (groupContextConfig, error) {
	cfg := groupContextConfig{maxMessages: defaultGroupContextMessages, minutes: defaultGroupContextMinutes, maxChars: defaultGroupContextChars}
	if raw, exists := opts["group_context"]; exists {
		var ok bool
		cfg.enabled, ok = raw.(bool)
		if !ok {
			return cfg, fmt.Errorf("group_context must be a boolean")
		}
	}
	if raw, exists := opts["group_context_include_peer_bots"]; exists {
		var ok bool
		cfg.includePeerBots, ok = raw.(bool)
		if !ok {
			return cfg, fmt.Errorf("group_context_include_peer_bots must be a boolean")
		}
	}
	if cfg.includePeerBots {
		if !cfg.enabled {
			return cfg, fmt.Errorf("group_context_include_peer_bots requires group_context = true")
		}
		peers, ok := opts["peer_bots"].(map[string]any)
		if !ok || len(peers) == 0 {
			return cfg, fmt.Errorf("group_context_include_peer_bots requires a non-empty peer_bots table")
		}
		for id, value := range peers {
			alias, ok := value.(string)
			if !ok || strings.TrimSpace(alias) == "" || strings.TrimSpace(id) != id || id == "" || id == opts["app_id"] {
				return cfg, fmt.Errorf("group_context_include_peer_bots requires other bot app IDs with non-empty string aliases")
			}
		}
	}
	for _, setting := range []struct {
		key      string
		min, max int
		target   *int
	}{
		{"group_context_max_messages", 1, maxGroupContextMessages, &cfg.maxMessages},
		{"group_context_window_minutes", 1, maxGroupContextMinutes, &cfg.minutes},
		{"group_context_max_chars", minGroupContextChars, maxGroupContextChars, &cfg.maxChars},
	} {
		if raw, exists := opts[setting.key]; exists {
			var number float64
			switch value := raw.(type) {
			case int:
				number = float64(value)
			case int64:
				number = float64(value)
			case float64:
				number = value // JSON-originated integral config values
			default:
				return cfg, fmt.Errorf("%s must be an integer", setting.key)
			}
			if math.IsNaN(number) || math.IsInf(number, 0) || number != math.Trunc(number) || number < float64(setting.min) || number > float64(setting.max) {
				return cfg, fmt.Errorf("%s must be an integer between %d and %d", setting.key, setting.min, setting.max)
			}
			*setting.target = int(number)
		}
	}
	return cfg, nil
}

// MessageContextEnabled is false for private, synthetic, and proactive
// targets. The live event path sets contextEligible only after reply-trigger and
// access checks; persisting a reply target does not preserve that authority.
func (p *Platform) MessageContextEnabled(target any) bool {
	rctx, ok := target.(replyContext)
	return ok && p.groupContext.enabled && rctx.contextEligible && rctx.chatID != "" && p.allowsChat(rctx.chatID)
}

func (p *Platform) RuntimeCapabilityAvailability(_ string, target any) map[string]core.CapabilityAvailability {
	availability := core.CapabilityAvailability{
		State: core.CapabilityConditional, Reason: "Read-only context is enabled for authorized group triggers using existing history access. First participation catches up on recent discussion; later inputs read only new messages since the delivered position, including busy follow-ups.",
		ReasonZH: "已启用只读上下文，使用授权群触发和已有历史权限。首次参与补近期背景，后续输入（包括忙时追加）只补已交付位置之后的新消息。",
	}
	if !p.groupContext.enabled {
		availability = core.CapabilityAvailability{State: core.CapabilityUnavailable, Reason: "Recent conversation context is disabled in platform configuration.", ReasonZH: "平台配置未启用近期讨论上下文。"}
	} else if target != nil && !p.MessageContextEnabled(target) {
		availability = core.CapabilityAvailability{State: core.CapabilityUnavailable, Reason: "This target is not a verified group trigger.", ReasonZH: "当前目标不是已核验的群内触发消息。"}
	}
	if p.groupConsent != nil && availability.State == core.CapabilityConditional {
		availability.Reason += " Only a direct mention by the paired owner can trigger a group. Private approval for that group is required before reading history."
		availability.ReasonZH += " 群里仅接受配对人明确 @，先在私聊确认该群再补读历史。"
	}
	if p.groupContext.includePeerBots && availability.State == core.CapabilityConditional {
		availability.Reason += " Explicit peer-bot sharing includes attributed public snapshots in the same group/topic and recent window; it does not share native Agent sessions or dispatch bot messages."
		availability.ReasonZH += " 已显式开启对端机器人共享：仅补读同群同话题、近期窗口内带归因的公开快照，不合并原生 Agent 会话，不因机器人消息触发回复。"
	}
	batches := core.CapabilityAvailability{State: core.CapabilityAvailable, Reason: "Multiple images are sent as two-column Card 2.0 galleries, up to five originals per message; single images stay native.", ReasonZH: "多张图片按每批最多 5 张原图发送双列 Card 2.0 图集；单张保持原生图片消息。"}
	receipts := core.CapabilityAvailability{State: core.CapabilityAvailable, Reason: "Interactive callbacks can return an owner-bound private form receipt. The optional callback value cc_card_schema=\"2.0\" retains a Card 2.0 envelope; omitted values keep legacy Card 1.0. Unknown values are rejected.", ReasonZH: "交互回调支持返回绑定用户的私聊表单回执。可选回调值 cc_card_schema=\"2.0\" 保持 Card 2.0 封装；省略时保持旧版 Card 1.0，未知值拒绝处理。"}
	if !p.useInteractiveCard {
		batches = core.CapabilityAvailability{State: core.CapabilityUnavailable, Reason: "enable_feishu_card is false; images are sent individually.", ReasonZH: "enable_feishu_card 为 false，图片逐张发送。"}
		receipts = core.CapabilityAvailability{State: core.CapabilityUnavailable, Reason: "Interactive cards are disabled.", ReasonZH: "交互卡片已禁用。"}
	}
	return map[string]core.CapabilityAvailability{"recent_conversation_context": availability, "image_batches": batches, "direct_user_form_receipts": receipts}
}

func (p *Platform) MessageContextScope(target any) string {
	if !p.MessageContextEnabled(target) {
		return ""
	}
	rctx := target.(replyContext)
	return p.Name() + ":" + p.appID + ":" + rctx.chatID + ":" + rctx.threadID
}

func (p *Platform) LoadMessageContext(ctx context.Context, target any, after time.Time) (result core.MessageContext, err error) {
	if !p.MessageContextEnabled(target) {
		return core.MessageContext{}, nil
	}
	rctx := target.(replyContext)
	result = core.MessageContext{
		Scope:        p.MessageContextScope(target),
		MaxChars:     p.groupContext.maxChars,
		MediaTimeout: groupContextMediaTimeout,
	}
	forwardIDs := make(map[string]bool)
	var referenceErr error
	defer func() {
		err = errors.Join(err, referenceErr)
		finishGroupContext(&result, p.groupContext.maxMessages)
		p.expandGroupContextForwards(ctx, rctx, result.Messages, forwardIDs)
		rctx.forwardedResourceSources = make(map[forwardedResourceSource]bool)
		for _, entry := range result.Messages {
			if entry.Referenced && entry.Time.Before(rctx.mediaStart) {
				rctx.mediaStart = entry.Time
			}
			if forwardIDs[entry.ID] {
				for _, resource := range entry.Resources {
					rctx.forwardedResourceSources[forwardedResourceSource{containerID: entry.ID, messageID: resource.MessageID}] = true
				}
			}
		}
		result.MediaTarget = rctx
	}()
	cutoff := time.UnixMilli(rctx.contextTimeMs)
	if rctx.contextTimeMs <= 0 {
		return result, fmt.Errorf("%s: recent context has no trigger timestamp", p.tag())
	}
	start := cutoff.Add(-time.Duration(p.groupContext.minutes) * time.Minute)
	if !after.IsZero() {
		start = after.Add(time.Millisecond)
	}
	rctx.mediaStart = start
	result.MediaTarget = rctx
	result.Through = cutoff
	// Explicit replies are request anchors, not incremental background. Keep
	// their real timestamps and run them through the same scope/media checks.
	rctx.referenceIDs = make(map[string]bool)
	if rctx.contextParentID != "" && rctx.contextParentID != rctx.messageID {
		rctx.referenceIDs[rctx.contextParentID] = true
	}
	if after.IsZero() && rctx.contextRootID != "" && rctx.contextRootID != rctx.messageID {
		rctx.referenceIDs[rctx.contextRootID] = true
	}
	seen := make(map[string]bool)
	for index, id := range []string{rctx.contextParentID, rctx.contextRootID} {
		if !rctx.referenceIDs[id] || (index == 1 && id == rctx.contextParentID) {
			continue
		}
		resp, readErr := p.client.Im.Message.Get(ctx, larkim.NewGetMessageReqBuilder().
			MessageId(id).WithSenderName(true).CardMsgContentType("user_card_content").Build())
		if readErr != nil || resp == nil || !resp.Success() || resp.Data == nil {
			referenceErr = errors.Join(referenceErr, fmt.Errorf("%s: read explicit reference %s failed", p.tag(), id), readErr, ctx.Err())
			continue
		}
		seen[id] = true
		found := false
		for _, item := range resp.Data.Items {
			if item == nil || stringValue(item.MessageId) != id {
				continue
			}
			entry, usable, _ := p.contextMessage(item, rctx, start, cutoff)
			if !usable {
				continue
			}
			found = true
			result.Messages = append(result.Messages, entry)
			forwardIDs[id] = stringValue(item.MsgType) == "merge_forward"
			break
		}
		result.Unreadable = result.Unreadable || !found
	}
	if start.After(cutoff) {
		return result, nil
	}
	containerType, containerID := "chat", rctx.chatID
	if rctx.threadID != "" {
		containerType, containerID = "thread", rctx.threadID
	}
	seenPageTokens := make(map[string]bool)
	pageToken := ""
	for page := 0; page < groupContextMaxPages; page++ {
		builder := larkim.NewListMessageReqBuilder().ContainerIdType(containerType).ContainerId(containerID).
			SortType("ByCreateTimeDesc").PageSize(groupContextPageSize).WithSenderName(true).
			CardMsgContentType("user_card_content")
		if pageToken != "" {
			builder.PageToken(pageToken)
		}
		// Thread history does not support server-side time filters. Both
		// container types are checked locally as well, including millisecond bounds.
		if containerType == "chat" {
			builder.StartTime(strconv.FormatInt(start.Unix(), 10)).EndTime(strconv.FormatInt(cutoff.Unix()+1, 10))
		}
		data, err := p.listRecentMessages(ctx, builder.Build())
		if err != nil {
			return result, err
		}
		pastWindow := false
		for _, item := range data.Items {
			entry, usable, unreadable := p.contextMessage(item, rctx, start, cutoff)
			if !usable && unreadable {
				result.Unreadable = true
			}
			if item != nil {
				if ms, err := strconv.ParseInt(stringValue(item.CreateTime), 10, 64); err == nil && ms < start.UnixMilli() {
					pastWindow = true
				}
			}
			if !usable || seen[entry.ID] {
				continue
			}
			seen[entry.ID] = true
			forwardIDs[entry.ID] = stringValue(item.MsgType) == "merge_forward"
			result.Messages = append(result.Messages, entry)
		}
		hasMore := data.HasMore != nil && *data.HasMore
		if pastWindow || !hasMore {
			break
		}
		if len(result.Messages) >= p.groupContext.maxMessages || page == groupContextMaxPages-1 {
			result.Incomplete = true
			break
		}
		nextToken := stringValue(data.PageToken)
		if nextToken == "" || seenPageTokens[nextToken] {
			return result, fmt.Errorf("%s: list recent messages returned a missing or repeated next page token", p.tag())
		}
		seenPageTokens[nextToken] = true
		pageToken = nextToken
	}
	return result, nil
}

func (p *Platform) listRecentMessages(ctx context.Context, req *larkim.ListMessageReq) (*larkim.ListMessageRespData, error) {
	var data *larkim.ListMessageRespData
	err := p.withFreshTenantAccessTokenRetry(ctx, "list recent messages", func(client *lark.Client, options ...larkcore.RequestOptionFunc) error {
		resp, err := client.Im.Message.List(ctx, req, options...)
		if err != nil {
			// The SDK can flatten an HTTP cancellation or deadline into text.
			if cause := ctx.Err(); cause != nil && !errors.Is(err, cause) {
				err = errors.Join(err, cause)
			}
			return fmt.Errorf("%s: list recent messages: %w", p.tag(), err)
		}
		if resp == nil || !resp.Success() || resp.Data == nil {
			code := -1
			if resp != nil {
				code = resp.Code
			}
			return fmt.Errorf("%s: list recent messages failed (code %d)", p.tag(), code)
		}
		data = resp.Data
		return nil
	})
	return data, err
}

func finishGroupContext(result *core.MessageContext, maxMessages int) {
	sort.Slice(result.Messages, func(i, j int) bool {
		// Core selects from the end: explicit references take priority within
		// the existing message/text budgets, followed by recent background.
		if result.Messages[i].Referenced != result.Messages[j].Referenced {
			return !result.Messages[i].Referenced
		}
		if result.Messages[i].Time.Equal(result.Messages[j].Time) {
			return result.Messages[i].ID < result.Messages[j].ID
		}
		return result.Messages[i].Time.Before(result.Messages[j].Time)
	})
	if n := len(result.Messages); n > maxMessages {
		result.Messages = result.Messages[n-maxMessages:]
		result.Incomplete = true
	}
}

func (p *Platform) contextMessage(item *larkim.Message, rctx replyContext, start, cutoff time.Time) (core.ContextMessage, bool, bool) {
	if item == nil {
		return core.ContextMessage{}, false, true
	}
	if (item.Deleted != nil && *item.Deleted) || p.isMessageRecalled(stringValue(item.MessageId)) {
		return core.ContextMessage{}, false, false
	}
	id := stringValue(item.MessageId)
	reference := rctx.referenceIDs[id]
	if id == rctx.messageID {
		return core.ContextMessage{}, false, false
	}
	senderType, senderID, senderName := "", "", ""
	if item.Sender != nil {
		senderType, senderID = stringValue(item.Sender.SenderType), stringValue(item.Sender.Id)
		senderName = stringValue(item.Sender.SenderName)
	}
	// Feishu system events (group creation, invitations, role changes) have
	// no user/app sender. Attribute them explicitly instead of treating a
	// perfectly readable new group's history as a failed read.
	systemMessage := stringValue(item.MsgType) == "system"
	if systemMessage {
		senderType, senderID, senderName = "system", "system", "System"
	}
	if !reference && senderType == "app" && (!p.groupContext.includePeerBots || senderID == p.appID || p.peerBots[senderID] == "") {
		return core.ContextMessage{}, false, false
	}
	if stringValue(item.ChatId) != rctx.chatID {
		return core.ContextMessage{}, false, true
	}
	threadID := stringValue(item.ThreadId)
	if (rctx.threadID == "" && threadID != "") || (rctx.threadID != "" && threadID != rctx.threadID && (id != rctx.contextRootID || threadID != "")) {
		return core.ContextMessage{}, false, false
	}
	ms, err := strconv.ParseInt(stringValue(item.CreateTime), 10, 64)
	if err != nil || id == "" ||
		(!systemMessage && (item.Sender == nil || (senderType != "user" && senderType != "app") || senderID == "")) {
		return core.ContextMessage{}, false, true
	}
	at := time.UnixMilli(ms).UTC()
	if (!reference && at.Before(start)) || at.After(cutoff) {
		return core.ContextMessage{}, false, false
	}
	// A queued trigger cannot read the old version of a card edited after it
	// arrived. Omit that snapshot visibly; the next trigger can pick it up.
	if stringValue(item.UpdateTime) != "" {
		updated, err := strconv.ParseInt(*item.UpdateTime, 10, 64)
		if err != nil || updated > cutoff.UnixMilli() {
			return core.ContextMessage{}, false, true
		}
	}
	content := ""
	if item.Body != nil {
		content = stringValue(item.Body.Content)
	}
	parsed := parseGroupContextContent(stringValue(item.MsgType), content, id)
	text := replaceContextMentions(parsed.Text, item.Mentions)
	if strings.TrimSpace(text) == "" {
		return core.ContextMessage{}, false, false
	}
	entry := core.ContextMessage{ID: id, SenderID: senderID, SenderName: senderName, SenderType: senderType, Time: at, ReplyTo: stringValue(item.ParentId), Resources: parsed.Resources, Incomplete: parsed.Incomplete, TextTruncated: parsed.TextTruncated}
	entry.Referenced = reference
	if senderType == "app" {
		if reference {
			if entry.SenderName == "" {
				entry.SenderName = p.resolveBotSenderName(senderID)
			}
		} else {
			entry.SenderName = p.peerBots[senderID]
		}
	}
	entry.Text = text
	boundGroupContextText(&entry, p.groupContext.maxChars)
	return entry, true, entry.Incomplete
}

// Retain the card title: in cc-connect it distinguishes working, completed,
// failed and interrupted replies. streaming_mode=false alone is not completion.
func extractGroupContextCardText(content string) string {
	var wrapper struct {
		JSONCard string `json:"json_card"`
	}
	if json.Unmarshal([]byte(content), &wrapper) == nil && wrapper.JSONCard != "" {
		content = wrapper.JSONCard
	}
	var card struct {
		Body struct {
			Elements []json.RawMessage `json:"elements"`
		} `json:"body"`
		Elements []json.RawMessage `json:"elements"`
		Header   struct {
			Title struct {
				Content string `json:"content"`
			} `json:"title"`
			Property struct {
				Title struct {
					Property struct {
						Content string `json:"content"`
					} `json:"property"`
				} `json:"title"`
			} `json:"property"`
		} `json:"header"`
		Config struct {
			Streaming    bool `json:"streaming_mode"`
			RawStreaming bool `json:"streamingMode"`
		} `json:"config"`
	}
	if json.Unmarshal([]byte(content), &card) != nil {
		return ""
	}
	text := extractInteractiveCardText(content)
	// user_card_content returns original cards, including direct nested
	// elements rather than the AST's property.elements representation.
	elements := append(card.Body.Elements, card.Elements...)
	if len(elements) > 0 {
		var parts []string
		extractContextSourceElements(elements, &parts)
		text = strings.Join(parts, "\n")
	}
	if text == "[interactive card]" {
		return ""
	}
	title := card.Header.Title.Content
	if title == "" {
		title = card.Header.Property.Title.Property.Content
	}
	if strings.TrimSpace(text) == "" || (len(elements) == 0 && text == title) {
		return "" // a title alone does not prove the card body was readable
	}
	if title != "" && text != title && !strings.HasPrefix(text, title+"\n") {
		text = title + "\n" + text
	}
	if card.Config.Streaming || card.Config.RawStreaming {
		text = "[in-progress card snapshot]\n" + text
	}
	return text
}

func extractContextSourceElements(elements []json.RawMessage, parts *[]string) {
	for _, raw := range elements {
		var node struct {
			Tag      string            `json:"tag"`
			Content  string            `json:"content"`
			Text     json.RawMessage   `json:"text"`
			Elements []json.RawMessage `json:"elements"`
			Columns  []json.RawMessage `json:"columns"`
			Fields   []json.RawMessage `json:"fields"`
		}
		if json.Unmarshal(raw, &node) != nil {
			continue
		}
		if node.Content != "" {
			*parts = append(*parts, node.Content)
		}
		if len(node.Text) > 0 {
			var text string
			if json.Unmarshal(node.Text, &text) == nil {
				if text != "" {
					*parts = append(*parts, text)
				}
			} else {
				extractContextSourceElements([]json.RawMessage{node.Text}, parts)
			}
		}
		if node.Tag == "img" {
			*parts = append(*parts, "[card image]")
		}
		extractContextSourceElements(node.Elements, parts)
		extractContextSourceElements(node.Columns, parts)
		extractContextSourceElements(node.Fields, parts)
	}
}
