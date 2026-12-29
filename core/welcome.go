package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode"
)

// lookupExistingWorkspaceState reads an already-initialized workspace's agent
// and session manager without creating, initializing, or mutating any workspace.
func (e *Engine) lookupExistingWorkspaceState(channelKey string) (wsAgent Agent, wsSessions *SessionManager, bound bool) {
	if e == nil || !e.multiWorkspace || e.workspaceBindings == nil || channelKey == "" {
		return nil, nil, false
	}
	binding, _ := e.workspaceBindings.LookupEffective("project:"+e.name, channelKey)
	if binding == nil || strings.TrimSpace(binding.Workspace) == "" {
		return nil, nil, false
	}
	bound = true

	e.interactiveMu.Lock()
	pool := e.workspacePool
	e.interactiveMu.Unlock()
	if pool == nil {
		return nil, nil, true
	}
	ws := pool.Get(binding.Workspace)
	if ws == nil {
		return nil, nil, true
	}

	ws.mu.Lock()
	wsAgent = ws.agent
	wsSessions = ws.sessions
	ws.mu.Unlock()
	return wsAgent, wsSessions, true
}

// hasPriorDirectConversation checks whether the user already has recorded
// conversation activity in this engine without creating a session, spawning an
// agent, or mutating store state.
func (e *Engine) hasPriorDirectConversation(sessionKey, channelKey string) bool {
	if e == nil || strings.TrimSpace(sessionKey) == "" {
		return false
	}
	if e.sessions != nil && e.sessions.HasPriorConversation(sessionKey) {
		return true
	}
	if _, wsSessions, _ := e.lookupExistingWorkspaceState(channelKey); wsSessions != nil {
		if wsSessions.HasPriorConversation(sessionKey) {
			return true
		}
	}
	return false
}

// handleDirectWelcome delivers a concise first-DM welcome message for a
// platform-verified private conversation entry. It never bypasses /start
// command restrictions, creates a session, injects model context, mutates
// history, or changes the user's language.
func (e *Engine) handleDirectWelcome(p Platform, ev DirectWelcomeEvent) error {
	if e == nil || p == nil || strings.TrimSpace(ev.UserID) == "" || ev.ReplyCtx == nil {
		return nil
	}
	if e.isCommandDisabledForUser(ev.UserID, "start") {
		return nil
	}
	if e.hasPriorDirectConversation(ev.SessionKey, ev.ChannelKey) {
		return nil
	}

	ctx, cancel := e.welcomeDeliveryContext(ev.Context)
	defer cancel()
	if err := e.waitOutgoingWithContext(ctx, p); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Re-check after waiting on outgoing rate limits so a message that arrived
	// while queued suppresses any late welcome.
	if e.isCommandDisabledForUser(ev.UserID, "start") || e.hasPriorDirectConversation(ev.SessionKey, ev.ChannelKey) {
		return nil
	}
	return e.sendWelcomePayload(ctx, p, ev.ReplyCtx, ev.ChannelKey, ev.UserID, ev.AmbiguousProjects, false)
}

func (e *Engine) welcomeDeliveryContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		return context.WithCancel(e.ctx)
	}
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(e.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (e *Engine) isCommandDisabledForUser(userID, cmdID string) bool {
	if e == nil || cmdID == "" {
		return false
	}
	e.userRolesMu.RLock()
	disabledCmds := e.disabledCmds
	urm := e.userRoles
	e.userRolesMu.RUnlock()
	if urm != nil && userID != "" {
		if role := urm.ResolveRole(userID); role != nil {
			disabledCmds = role.DisabledCmds
		}
	}
	return disabledCmds[cmdID]
}

// sanitizeWelcomeInlineText redacts secrets and neutralizes control characters,
// mentions, links, and formatting markers in dynamic labels (such as project
// names or agent identifiers) before rendering them in cards or plain text.
func sanitizeWelcomeInlineText(raw string, escapeMarkdown bool) string {
	s := strings.TrimSpace(redactFeedbackText(raw))
	if s == "" {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(s))
	lastSpace := false
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' || unicode.IsControl(r) {
			if !lastSpace {
				sb.WriteByte(' ')
				lastSpace = true
			}
			continue
		}
		lastSpace = false
		switch r {
		case '<':
			sb.WriteRune('＜')
		case '>':
			sb.WriteRune('＞')
		case '[':
			sb.WriteRune('［')
		case ']':
			sb.WriteRune('］')
		case '`':
			sb.WriteByte('\'')
		case '\\', '*', '_', '~':
			if escapeMarkdown {
				sb.WriteByte('\\')
			}
			sb.WriteRune(r)
		default:
			sb.WriteRune(r)
		}
	}
	return strings.TrimSpace(sb.String())
}

func (e *Engine) welcomeAgentDisplayName(escapeMarkdown bool) string {
	if e == nil || e.agent == nil {
		return ""
	}
	if info, ok := e.agent.(AgentDoctorInfo); ok {
		if name := sanitizeWelcomeInlineText(info.CLIDisplayName(), escapeMarkdown); name != "" {
			return name
		}
	}
	return sanitizeWelcomeInlineText(e.agent.Name(), escapeMarkdown)
}

func (e *Engine) welcomeProjectSummary(channelKey string, ambiguous, escapeMarkdown bool) string {
	if ambiguous {
		return e.i18n.T(MsgWelcomeProjectMulti)
	}
	name := sanitizeWelcomeInlineText(e.name, escapeMarkdown)
	if name == "" {
		return e.i18n.T(MsgWelcomeProjectUnknown)
	}
	if e.multiWorkspace {
		_, _, bound := e.lookupExistingWorkspaceState(channelKey)
		if bound {
			return e.i18n.Tf(MsgWelcomeProjectMultiWorkspaceBound, name)
		}
		return e.i18n.Tf(MsgWelcomeProjectMultiWorkspaceUnbound, name)
	}
	return name
}

func (e *Engine) welcomePermissionSummary(channelKey string, ambiguous, escapeMarkdown bool) string {
	if ambiguous {
		return e.i18n.T(MsgWelcomePermissionMulti)
	}
	if e == nil {
		return e.i18n.T(MsgWelcomePermissionUnknown)
	}

	targetAgent := e.agent
	if e.multiWorkspace {
		wsAgent, _, _ := e.lookupExistingWorkspaceState(channelKey)
		if wsAgent == nil {
			// Multi-workspace mode without an already-initialized workspace
			// agent: do not initialize a workspace or present the root agent's
			// mode as the workspace's effective permission.
			return e.i18n.T(MsgWelcomePermissionUnknown)
		}
		targetAgent = wsAgent
	}
	if targetAgent == nil {
		return e.i18n.T(MsgWelcomePermissionUnknown)
	}

	ms, ok := targetAgent.(ModeSwitcher)
	if !ok {
		return e.i18n.T(MsgWelcomePermissionUnknown)
	}
	current := strings.TrimSpace(ms.GetMode())
	if current == "" {
		return e.i18n.T(MsgWelcomePermissionUnknown)
	}
	zhLike := e.i18n.IsZhLike()
	for _, m := range ms.PermissionModes() {
		if !strings.EqualFold(m.Key, current) {
			continue
		}
		label, desc := m.Name, m.Desc
		if zhLike {
			if m.NameZh != "" {
				label = m.NameZh
			}
			if m.DescZh != "" {
				desc = m.DescZh
			}
		}
		// Keep user-facing Full Access naming consistent with onboarding/docs.
		if strings.EqualFold(m.Key, "yolo") {
			label = "Full Access"
		}
		label = sanitizeWelcomeInlineText(label, escapeMarkdown)
		desc = sanitizeWelcomeInlineText(desc, escapeMarkdown)
		key := sanitizeWelcomeInlineText(m.Key, false)
		if label == "" {
			label = key
		}
		if escapeMarkdown {
			if desc != "" {
				return fmt.Sprintf("%s (`%s`) — %s", label, key, desc)
			}
			return fmt.Sprintf("%s (`%s`)", label, key)
		}
		if desc != "" {
			return fmt.Sprintf("%s (%s) — %s", label, key, desc)
		}
		return fmt.Sprintf("%s (%s)", label, key)
	}
	if escapeMarkdown {
		return fmt.Sprintf("`%s`", sanitizeWelcomeInlineText(current, false))
	}
	return sanitizeWelcomeInlineText(current, false)
}

func (e *Engine) welcomeTitle(escapeMarkdown bool) string {
	agentName := e.welcomeAgentDisplayName(escapeMarkdown)
	if agentName == "" {
		return e.i18n.T(MsgWelcomeCardTitleGeneric)
	}
	return e.i18n.Tf(MsgWelcomeCardTitle, agentName)
}

func (e *Engine) welcomeFooterText(userID string) string {
	var hints []string
	if !e.isCommandDisabledForUser(userID, "status") {
		hints = append(hints, e.i18n.T(MsgWelcomeHintStatus))
	}
	if !e.isCommandDisabledForUser(userID, "help") {
		hints = append(hints, e.i18n.T(MsgWelcomeHintHelp))
	}
	if !e.isCommandDisabledForUser(userID, "start") {
		hints = append(hints, e.i18n.T(MsgWelcomeHintStart))
	}
	if len(hints) == 0 {
		return ""
	}
	return e.i18n.Tf(MsgWelcomeFooterFormat, strings.Join(hints, e.i18n.T(MsgWelcomeHintSep)))
}

func (e *Engine) welcomeBodyMarkdown(channelKey string, ambiguous, escapeMarkdown bool) string {
	projectSummary := e.welcomeProjectSummary(channelKey, ambiguous, escapeMarkdown)
	permSummary := e.welcomePermissionSummary(channelKey, ambiguous, escapeMarkdown)

	projectLine := e.i18n.Tf(MsgWelcomeProjectLine, projectSummary)
	permLine := e.i18n.Tf(MsgWelcomePermissionLine, permSummary)
	examplesHeader := e.i18n.T(MsgWelcomeExamplesHeader)
	if !escapeMarkdown {
		projectLine = strings.ReplaceAll(projectLine, "**", "")
		permLine = strings.ReplaceAll(permLine, "**", "")
		examplesHeader = strings.ReplaceAll(examplesHeader, "**", "")
	}

	var sb strings.Builder
	sb.WriteString(e.i18n.T(MsgWelcomeIntro))
	sb.WriteString("\n\n")
	sb.WriteString(projectLine)
	sb.WriteString("\n")
	sb.WriteString(permLine)
	sb.WriteString("\n\n")
	sb.WriteString(examplesHeader)
	sb.WriteString("\n• ")
	sb.WriteString(e.i18n.T(MsgWelcomeExample1))
	sb.WriteString("\n• ")
	sb.WriteString(e.i18n.T(MsgWelcomeExample2))
	sb.WriteString("\n• ")
	sb.WriteString(e.i18n.T(MsgWelcomeExample3))
	return sb.String()
}

func (e *Engine) renderWelcomeCard(channelKey, userID string, ambiguous bool) *Card {
	cb := NewCard().
		Title(e.welcomeTitle(false), "blue").
		Markdown(e.welcomeBodyMarkdown(channelKey, ambiguous, true))

	if !ambiguous {
		var btns []CardButton
		if !e.isCommandDisabledForUser(userID, "status") {
			btns = append(btns, DefaultBtn(e.i18n.T(MsgWelcomeBtnStatus), "cmd:/status"))
		}
		if !e.isCommandDisabledForUser(userID, "help") {
			btns = append(btns, DefaultBtn(e.i18n.T(MsgWelcomeBtnHelp), "cmd:/help"))
		}
		if len(btns) > 0 {
			cb.Buttons(btns...)
		}
	}

	if footer := e.welcomeFooterText(userID); footer != "" {
		cb.Note(footer)
	}
	return cb.Build()
}

func (e *Engine) renderWelcomeText(channelKey, userID string, ambiguous bool) string {
	var sb strings.Builder
	sb.WriteString(e.welcomeTitle(false))
	sb.WriteString("\n\n")
	sb.WriteString(e.welcomeBodyMarkdown(channelKey, ambiguous, false))
	if footer := e.welcomeFooterText(userID); footer != "" {
		sb.WriteString("\n\n")
		sb.WriteString(footer)
	}
	return sb.String()
}

func (e *Engine) deliverGroupStartReply(p Platform, msg *Message) {
	text := e.i18n.T(MsgWelcomeGroupGreeting)
	if !e.isCommandDisabledForUser(msg.UserID, "help") {
		text = e.i18n.T(MsgWelcomeGroupGreetingWithHelp)
	}
	e.reply(p, msg.ReplyCtx, text)
}

func (e *Engine) deliverWelcome(ctx context.Context, p Platform, replyCtx any, channelKey, userID string, ambiguous, asReply bool) error {
	if err := e.waitOutgoingWithContext(ctx, p); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return e.sendWelcomePayload(ctx, p, replyCtx, channelKey, userID, ambiguous, asReply)
}

func (e *Engine) sendWelcomePayload(ctx context.Context, p Platform, replyCtx any, channelKey, userID string, ambiguous, asReply bool) error {
	if cs, ok := p.(CardSender); ok {
		card := e.renderCardForPlatform(p, e.renderWelcomeCard(channelKey, userID, ambiguous))
		var err error
		if asReply {
			err = cs.ReplyCard(ctx, replyCtx, card)
		} else {
			err = cs.SendCard(ctx, replyCtx, card)
		}
		if err == nil {
			return nil
		}
		// Only degrade to plain text when the platform definitively rejected
		// or does not support cards before delivery. Uncertain transport or
		// timeout errors may have already delivered the card.
		if !errors.Is(err, ErrNotSupported) && !errors.Is(err, ErrCardRejected) {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		slog.Warn("welcome card rejected before delivery, falling back to plain text",
			"platform", p.Name(), "project", e.name, "error", err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	text := e.renderWelcomeText(channelKey, userID, ambiguous)
	if asReply {
		return p.Reply(ctx, replyCtx, text)
	}
	return p.Send(ctx, replyCtx, text)
}
