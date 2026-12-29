package core

import (
	"fmt"
	"sync"
)

// Language represents a supported language
type Language string

const (
	LangAuto               Language = "" // auto-detect from user messages
	LangEnglish            Language = "en"
	LangChinese            Language = "zh"
	LangTraditionalChinese Language = "zh-TW"
	LangJapanese           Language = "ja"
	LangSpanish            Language = "es"
)

// I18n provides internationalized messages.
//
// All exported methods are safe to call from multiple goroutines: codex-on-lark
// fans out platform message handlers concurrently, all of which can call
// DetectAndSet (writes `detected`) and T / CurrentLang (read `lang`/`detected`)
// at the same time. Without the mutex `go test -race` flags real data races
// on the language fields.
type I18n struct {
	mu       sync.RWMutex
	lang     Language
	detected Language
	saveFunc func(Language) error
}

func NewI18n(lang Language) *I18n {
	return &I18n{lang: lang}
}

func (i *I18n) SetSaveFunc(fn func(Language) error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.saveFunc = fn
}

func DetectLanguage(text string) Language {
	for _, r := range text {
		if isJapanese(r) {
			return LangJapanese
		}
	}
	for _, r := range text {
		if isChinese(r) {
			return LangChinese
		}
	}
	if isSpanishHint(text) {
		return LangSpanish
	}
	return LangEnglish
}

func isChinese(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x20000 && r <= 0x2A6DF) ||
		(r >= 0x2A700 && r <= 0x2B73F) ||
		(r >= 0x2B740 && r <= 0x2B81F) ||
		(r >= 0x2B820 && r <= 0x2CEAF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0x2F800 && r <= 0x2FA1F)
}

func isJapanese(r rune) bool {
	return (r >= 0x3040 && r <= 0x309F) || // Hiragana
		(r >= 0x30A0 && r <= 0x30FF) || // Katakana
		(r >= 0x31F0 && r <= 0x31FF) || // Katakana Phonetic Extensions
		(r >= 0xFF65 && r <= 0xFF9F) // Half-width Katakana
}

// isSpanishHint checks for characters common in Spanish but not English (ñ, ¿, ¡, accented vowels).
func isSpanishHint(text string) bool {
	for _, r := range text {
		switch r {
		case 'ñ', 'Ñ', '¿', '¡', 'á', 'é', 'í', 'ó', 'ú', 'ü':
			return true
		}
	}
	return false
}

func (i *I18n) DetectAndSet(text string) {
	i.mu.RLock()
	if i.lang != LangAuto {
		i.mu.RUnlock()
		return
	}
	currentDetected := i.detected
	i.mu.RUnlock()

	detected := DetectLanguage(text)
	if currentDetected == detected {
		return
	}

	i.mu.Lock()
	// Re-check under the write lock — another goroutine may have updated
	// i.detected between our RUnlock above and the Lock here.
	if i.lang != LangAuto || i.detected == detected {
		i.mu.Unlock()
		return
	}
	i.detected = detected
	saveFunc := i.saveFunc
	i.mu.Unlock()

	if saveFunc != nil {
		if err := saveFunc(detected); err != nil {
			fmt.Printf("failed to save language: %v\n", err)
		}
	}
}

func (i *I18n) currentLang() Language {
	// Caller holds either no lock (most public methods take RLock and call
	// this) or RLock; this helper just reads the protected fields. All
	// public methods that call currentLang() acquire i.mu.RLock first.
	if i.lang == LangAuto {
		if i.detected != "" {
			return i.detected
		}
		return LangEnglish
	}
	return i.lang
}

// CurrentLang returns the resolved language (exported for mode display).
func (i *I18n) CurrentLang() Language {
	i.mu.RLock()
	defer i.mu.RUnlock()
	return i.currentLang()
}

// IsZhLike returns true for Simplified and Traditional Chinese.
func (i *I18n) IsZhLike() bool {
	i.mu.RLock()
	defer i.mu.RUnlock()
	l := i.currentLang()
	return l == LangChinese || l == LangTraditionalChinese
}

// SetLang overrides the language (disabling auto-detect).
func (i *I18n) SetLang(lang Language) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.lang = lang
	i.detected = ""
}

// SetLangAndSave switches the language and persists it through the save func,
// mirroring how auto-detection writes its result back.
//
// SetLang alone only changes the running process, so a chat-issued language
// change silently reverted on the next restart once the configured language
// stopped defaulting to auto-detect. Returns the save error, if any; the
// in-memory switch always takes effect.
func (i *I18n) SetLangAndSave(lang Language) error {
	i.mu.Lock()
	i.lang = lang
	i.detected = ""
	saveFunc := i.saveFunc
	i.mu.Unlock()

	if saveFunc == nil {
		return nil
	}
	return saveFunc(lang)
}

// Message keys
type MsgKey string

const (
	MsgFolderUnsupported       MsgKey = "folder_unsupported"
	MsgCardHookAccepted        MsgKey = "card_hook_accepted"
	MsgCardHookUnavailable     MsgKey = "card_hook_unavailable"
	MsgImageUnavailable        MsgKey = "image_unavailable"
	MsgImageDeliveryIncomplete MsgKey = "image_delivery_incomplete"
	MsgFileUnavailable         MsgKey = "file_unavailable"
	MsgVideoUnavailable        MsgKey = "video_unavailable"
)

const (
	MsgStarting                            MsgKey = "starting"
	MsgThinking                            MsgKey = "thinking"
	MsgTool                                MsgKey = "tool"
	MsgToolResult                          MsgKey = "tool_result"
	MsgToolResultFmtStatus                 MsgKey = "tool_result_fmt_status"
	MsgToolResultFmtExit                   MsgKey = "tool_result_fmt_exit"
	MsgToolResultFmtNoOutput               MsgKey = "tool_result_fmt_no_output"
	MsgToolResultFmtOk                     MsgKey = "tool_result_fmt_ok"
	MsgToolResultFmtFailed                 MsgKey = "tool_result_fmt_failed"
	MsgExecutionStopped                    MsgKey = "execution_stopped"
	MsgSessionCancelled                    MsgKey = "session_cancelled"
	MsgNoExecution                         MsgKey = "no_execution"
	MsgPreviousProcessing                  MsgKey = "previous_processing"
	MsgQueueFull                           MsgKey = "queue_full"
	MsgMessageQueued                       MsgKey = "message_queued"
	MsgProfileUsage                        MsgKey = "answer_profile_usage"
	MsgProfileNotConfigured                MsgKey = "answer_profile_not_configured"
	MsgProfileNotSupported                 MsgKey = "answer_profile_not_supported"
	MsgTaskModelNotSupported               MsgKey = "task_model_not_supported"
	MsgTaskReasoningNotSupported           MsgKey = "task_reasoning_not_supported"
	MsgNoToolsAllowed                      MsgKey = "no_tools_allowed"
	MsgCurrentTools                        MsgKey = "current_tools"
	MsgCurrentSession                      MsgKey = "current_session"
	MsgToolAuthNotSupported                MsgKey = "tool_auth_not_supported"
	MsgToolAllowFailed                     MsgKey = "tool_allow_failed"
	MsgToolAllowedNew                      MsgKey = "tool_allowed_new"
	MsgError                               MsgKey = "error"
	MsgSessionNotFound                     MsgKey = "session_not_found"
	MsgFailedToStartAgentSession           MsgKey = "failed_to_start_agent_session"
	MsgFailedToDeleteSession               MsgKey = "failed_to_delete_session"
	MsgEmptyResponse                       MsgKey = "empty_response"
	MsgPermissionPrompt                    MsgKey = "permission_prompt"
	MsgPermissionAllowed                   MsgKey = "permission_allowed"
	MsgPermissionApproveAll                MsgKey = "permission_approve_all"
	MsgPermissionDenied                    MsgKey = "permission_denied_msg"
	MsgPermissionHint                      MsgKey = "permission_hint"
	MsgQuietOn                             MsgKey = "quiet_on"
	MsgQuietOff                            MsgKey = "quiet_off"
	MsgDisplayModeCompact                  MsgKey = "display_mode_compact"
	MsgQuietGlobalOn                       MsgKey = "quiet_global_on"
	MsgQuietGlobalOff                      MsgKey = "quiet_global_off"
	MsgModeChanged                         MsgKey = "mode_changed"
	MsgModeNotSupported                    MsgKey = "mode_not_supported"
	MsgSessionRestarting                   MsgKey = "session_restarting"
	MsgSessionNotStarted                   MsgKey = "session_not_started"
	MsgUntitled                            MsgKey = "untitled"
	MsgNewConversationTitle                MsgKey = "new_conversation_title"
	MsgLangChanged                         MsgKey = "lang_changed"
	MsgLangInvalid                         MsgKey = "lang_invalid"
	MsgLangCurrent                         MsgKey = "lang_current"
	MsgUnknownCommand                      MsgKey = "unknown_command"
	MsgWelcome                             MsgKey = "welcome"
	MsgWelcomeCardTitle                    MsgKey = "welcome_card_title"
	MsgWelcomeCardTitleGeneric             MsgKey = "welcome_card_title_generic"
	MsgWelcomeIntro                        MsgKey = "welcome_intro"
	MsgWelcomeProjectLine                  MsgKey = "welcome_project_line"
	MsgWelcomePermissionLine               MsgKey = "welcome_permission_line"
	MsgWelcomeProjectUnknown               MsgKey = "welcome_project_unknown"
	MsgWelcomeProjectMulti                 MsgKey = "welcome_project_multi"
	MsgWelcomeProjectMultiWorkspaceUnbound MsgKey = "welcome_project_multi_workspace_unbound"
	MsgWelcomeProjectMultiWorkspaceBound   MsgKey = "welcome_project_multi_workspace_bound"
	MsgWelcomePermissionUnknown            MsgKey = "welcome_permission_unknown"
	MsgWelcomePermissionMulti              MsgKey = "welcome_permission_multi"
	MsgWelcomeExamplesHeader               MsgKey = "welcome_examples_header"
	MsgWelcomeExample1                     MsgKey = "welcome_example_1"
	MsgWelcomeExample2                     MsgKey = "welcome_example_2"
	MsgWelcomeExample3                     MsgKey = "welcome_example_3"
	MsgWelcomeBtnStatus                    MsgKey = "welcome_btn_status"
	MsgWelcomeBtnHelp                      MsgKey = "welcome_btn_help"
	MsgWelcomeHintStatus                   MsgKey = "welcome_hint_status"
	MsgWelcomeHintHelp                     MsgKey = "welcome_hint_help"
	MsgWelcomeHintStart                    MsgKey = "welcome_hint_start"
	MsgWelcomeHintSep                      MsgKey = "welcome_hint_sep"
	MsgWelcomeFooterFormat                 MsgKey = "welcome_footer_format"
	MsgWelcomeGroupGreeting                MsgKey = "welcome_group_greeting"
	MsgWelcomeGroupGreetingWithHelp        MsgKey = "welcome_group_greeting_with_help"
	MsgHelp                                MsgKey = "message_help" // change from "help", which is used now for builtin command help
	MsgHelpTitle                           MsgKey = "help_title"
	MsgHelpSessionSection                  MsgKey = "help_session_section"
	MsgHelpAgentSection                    MsgKey = "help_agent_section"
	MsgHelpToolsSection                    MsgKey = "help_tools_section"
	MsgHelpSystemSection                   MsgKey = "help_system_section"
	MsgHelpTip                             MsgKey = "help_tip"
	MsgListTitle                           MsgKey = "list_title"
	MsgListTitlePaged                      MsgKey = "list_title_paged"
	MsgListEmpty                           MsgKey = "list_empty"
	MsgListMore                            MsgKey = "list_more"
	MsgListPageHint                        MsgKey = "list_page_hint"
	MsgListSwitchHint                      MsgKey = "list_switch_hint"
	MsgListError                           MsgKey = "list_error"
	MsgHistoryEmpty                        MsgKey = "history_empty"
	MsgNameUsage                           MsgKey = "name_usage"
	MsgNameSet                             MsgKey = "name_set"
	MsgNameNoSession                       MsgKey = "name_no_session"
	MsgProviderNotSupported                MsgKey = "provider_not_supported"
	MsgProviderNone                        MsgKey = "provider_none"
	MsgProviderCurrent                     MsgKey = "provider_current"
	MsgProviderListTitle                   MsgKey = "provider_list_title"
	MsgProviderListEmpty                   MsgKey = "provider_list_empty"
	MsgProviderSwitchHint                  MsgKey = "provider_switch_hint"
	MsgProviderNotFound                    MsgKey = "provider_not_found"
	MsgProviderSwitched                    MsgKey = "provider_switched"
	MsgProviderCleared                     MsgKey = "provider_cleared"
	MsgProviderAdded                       MsgKey = "provider_added"
	MsgProviderAddUsage                    MsgKey = "provider_add_usage"
	MsgProviderAddFailed                   MsgKey = "provider_add_failed"
	MsgProviderRemoved                     MsgKey = "provider_removed"
	MsgProviderRemoveFailed                MsgKey = "provider_remove_failed"
	MsgCardTitleProviderAdd                MsgKey = "card_title_provider_add"
	MsgProviderAddPickHint                 MsgKey = "provider_add_pick_hint"
	MsgProviderAddOther                    MsgKey = "provider_add_other"
	MsgProviderAddApiKeyPrompt             MsgKey = "provider_add_api_key_prompt"
	MsgProviderAddInviteHint               MsgKey = "provider_add_invite_hint"
	MsgProviderLinkGlobal                  MsgKey = "provider_link_global"
	MsgProviderLinked                      MsgKey = "provider_linked"

	MsgVoiceNotEnabled               MsgKey = "voice_not_enabled"
	MsgVoiceUsingPlatformRecognition MsgKey = "voice_using_platform_recognition"
	MsgVoiceNoFFmpeg                 MsgKey = "voice_no_ffmpeg"
	MsgVoiceTranscribing             MsgKey = "voice_transcribing"
	MsgVoiceTranscribed              MsgKey = "voice_transcribed"
	MsgVoiceTranscribeFailed         MsgKey = "voice_transcribe_failed"
	MsgVoiceEmpty                    MsgKey = "voice_empty"

	MsgTTSNotEnabled MsgKey = "tts_not_enabled"
	MsgTTSStatus     MsgKey = "tts_status"
	MsgTTSSwitched   MsgKey = "tts_switched"
	MsgTTSUsage      MsgKey = "tts_usage"

	MsgHeartbeatNotAvailable MsgKey = "heartbeat_not_available"
	MsgHeartbeatStatus       MsgKey = "heartbeat_status"
	MsgHeartbeatPaused       MsgKey = "heartbeat_paused"
	MsgHeartbeatResumed      MsgKey = "heartbeat_resumed"
	MsgHeartbeatInterval     MsgKey = "heartbeat_interval"
	MsgHeartbeatTriggered    MsgKey = "heartbeat_triggered"
	MsgHeartbeatUsage        MsgKey = "heartbeat_usage"
	MsgHeartbeatInvalidMins  MsgKey = "heartbeat_invalid_mins"

	MsgCronNotAvailable       MsgKey = "cron_not_available"
	MsgCronUsage              MsgKey = "cron_usage"
	MsgCronAddUsage           MsgKey = "cron_add_usage"
	MsgCronAdded              MsgKey = "cron_added"
	MsgCronAddedExec          MsgKey = "cron_added_exec"
	MsgCronTargetUnsupported  MsgKey = "persistent_scheduled_delivery_unsupported"
	MsgCronAddExecUsage       MsgKey = "cron_addexec_usage"
	MsgCronEmpty              MsgKey = "cron_empty"
	MsgCronListTitle          MsgKey = "cron_list_title"
	MsgCronListFooter         MsgKey = "cron_list_footer"
	MsgCronExecUsage          MsgKey = "cron_exec_usage"
	MsgCronTriggered          MsgKey = "cron_triggered"
	MsgCronProjectUnavailable MsgKey = "cron_project_unavailable"
	MsgCronDelUsage           MsgKey = "cron_del_usage"
	MsgCronDeleted            MsgKey = "cron_deleted"
	MsgCronNotFound           MsgKey = "cron_not_found"
	MsgCronEnabled            MsgKey = "cron_enabled"
	MsgCronDisabled           MsgKey = "cron_disabled"
	MsgCronMuted              MsgKey = "cron_muted"
	MsgCronUnmuted            MsgKey = "cron_unmuted"
	MsgCronCardHint           MsgKey = "cron_card_hint"
	MsgCronNextShort          MsgKey = "cron_next_short"
	MsgCronLastShort          MsgKey = "cron_last_short"
	MsgCronBtnEnable          MsgKey = "cron_btn_enable"
	MsgCronBtnDisable         MsgKey = "cron_btn_disable"
	MsgCronBtnMute            MsgKey = "cron_btn_mute"
	MsgCronBtnUnmute          MsgKey = "cron_btn_unmute"
	MsgCronBtnDelete          MsgKey = "cron_btn_delete"

	MsgStatusTitle                      MsgKey = "status_title"
	MsgReplyFooterRemaining             MsgKey = "reply_footer_remaining"
	MsgReplyFooterElapsedLessThanSecond MsgKey = "reply_footer_elapsed_less_than_second"
	MsgReplyFooterElapsedSeconds        MsgKey = "reply_footer_elapsed_seconds"
	MsgReplyFooterElapsedMinutes        MsgKey = "reply_footer_elapsed_minutes"
	MsgReplyFooterElapsedHours          MsgKey = "reply_footer_elapsed_hours"
	MsgModelCurrent                     MsgKey = "model_current"
	MsgModelChangeFailed                MsgKey = "model_change_failed"
	MsgModelNotSupported                MsgKey = "model_not_supported"
	MsgModelChatOnly                    MsgKey = "model_chat_only"
	MsgModelChatStorageUnavailable      MsgKey = "model_chat_storage_unavailable"
	MsgChatModelBindingsDisabled        MsgKey = "chat_model_bindings_disabled"
	MsgModelChatUnsupported             MsgKey = "model_chat_unsupported"
	MsgModelChatProviderChanged         MsgKey = "model_chat_provider_changed"
	MsgModelChatSessionProviderChanged  MsgKey = "model_chat_session_provider_changed"
	MsgModelChatUnknown                 MsgKey = "model_chat_unknown"
	MsgModelChatUsage                   MsgKey = "model_chat_usage"
	MsgModelChatReset                   MsgKey = "model_chat_reset"
	MsgModelChatChanged                 MsgKey = "model_chat_changed"
	MsgModelChatCurrent                 MsgKey = "model_chat_current"
	MsgModelChatDefault                 MsgKey = "model_chat_default"
	MsgModelChatResetButton             MsgKey = "model_chat_reset_button"
	MsgModelChatSelect                  MsgKey = "model_chat_select"
	MsgModelScopeProject                MsgKey = "model_scope_project"
	MsgModelDefaultUsage                MsgKey = "model_default_usage"
	MsgModelDefaultButton               MsgKey = "model_default_button"
	MsgModelDefaultTitle                MsgKey = "model_default_title"
	MsgModelDefaultChanged              MsgKey = "model_default_changed"
	MsgSpeedNotSupported                MsgKey = "speed_not_supported"
	MsgSpeedUnavailable                 MsgKey = "speed_unavailable"
	MsgSpeedInvalid                     MsgKey = "speed_invalid"
	MsgSpeedSaveFailed                  MsgKey = "speed_save_failed"
	MsgSpeedChanged                     MsgKey = "speed_changed"
	MsgSpeedCurrent                     MsgKey = "speed_current"
	MsgSpeedActive                      MsgKey = "speed_active"
	MsgSpeedInherited                   MsgKey = "speed_inherited"
	MsgSpeedScopeSaved                  MsgKey = "speed_scope_saved"
	MsgSpeedScopeMemory                 MsgKey = "speed_scope_memory"
	MsgBuiltinCmdSpeed                  MsgKey = "speed"
	MsgReasoningGroupOnly               MsgKey = "reasoning_group_only"
	MsgReasoningGroupStorageUnavailable MsgKey = "reasoning_group_storage_unavailable"
	MsgReasoningGroupUnsupported        MsgKey = "reasoning_group_unsupported"
	MsgReasoningGroupProviderChanged    MsgKey = "reasoning_group_provider_changed"
	MsgReasoningGroupUsage              MsgKey = "reasoning_group_usage"
	MsgReasoningGroupFailed             MsgKey = "reasoning_group_failed"
	MsgReasoningGroupReset              MsgKey = "reasoning_group_reset"
	MsgReasoningGroupChanged            MsgKey = "reasoning_group_changed"
	MsgReasoningGroupCurrent            MsgKey = "reasoning_group_current"
	MsgReasoningGroupDefault            MsgKey = "reasoning_group_default"
	MsgReasoningGroupSelect             MsgKey = "reasoning_group_select"
	MsgReasoningCurrent                 MsgKey = "reasoning_current"
	MsgReasoningChanged                 MsgKey = "reasoning_changed"
	MsgReasoningNotSupported            MsgKey = "reasoning_not_supported"

	MsgCompressNotSupported MsgKey = "compress_not_supported"
	MsgCompressing          MsgKey = "compressing"
	MsgCompressNoSession    MsgKey = "compress_no_session"
	MsgCompressDone         MsgKey = "compress_done"

	MsgMemoryNotSupported MsgKey = "memory_not_supported"
	MsgMemoryShowProject  MsgKey = "memory_show_project"
	MsgMemoryShowGlobal   MsgKey = "memory_show_global"
	MsgMemoryEmpty        MsgKey = "memory_empty"
	MsgMemoryAdded        MsgKey = "memory_added"
	MsgMemoryAddFailed    MsgKey = "memory_add_failed"
	MsgMemoryAddUsage     MsgKey = "memory_add_usage"
	MsgUsageNotSupported  MsgKey = "usage_not_supported"
	MsgUsageFetchFailed   MsgKey = "usage_fetch_failed"

	// Inline strings previously hardcoded in engine.go
	MsgStatusMode             MsgKey = "status_mode"
	MsgStatusSession          MsgKey = "status_session"
	MsgStatusCron             MsgKey = "status_cron"
	MsgStatusThinkingMessages MsgKey = "status_thinking_messages"
	MsgStatusToolMessages     MsgKey = "status_tool_messages"
	MsgStatusSessionKey       MsgKey = "status_session_key"
	MsgStatusAgentSID         MsgKey = "status_agent_sid"
	MsgStatusUserID           MsgKey = "status_user_id"
	MsgEnabledShort           MsgKey = "enabled_short"
	MsgDisabledShort          MsgKey = "disabled_short"

	MsgModelDefault               MsgKey = "model_default"
	MsgModelListTitle             MsgKey = "model_list_title"
	MsgModelUsage                 MsgKey = "model_usage"
	MsgReasoningDefault           MsgKey = "reasoning_default"
	MsgReasoningListTitle         MsgKey = "reasoning_list_title"
	MsgReasoningUsage             MsgKey = "reasoning_usage"
	MsgReasoningSelectPlaceholder MsgKey = "reasoning_select_placeholder"

	MsgModeUsage                     MsgKey = "mode_usage"
	MsgLangSelectPlaceholder         MsgKey = "lang_select_placeholder"
	MsgModelSelectPlaceholder        MsgKey = "model_select_placeholder"
	MsgModeSelectPlaceholder         MsgKey = "mode_select_placeholder"
	MsgProviderSelectPlaceholder     MsgKey = "provider_select_placeholder"
	MsgProviderClearOption           MsgKey = "provider_clear_option"
	MsgCardBack                      MsgKey = "card_back"
	MsgCardPrev                      MsgKey = "card_prev"
	MsgCardNext                      MsgKey = "card_next"
	MsgCardTitleStatus               MsgKey = "card_title_status"
	MsgCardTitleLanguage             MsgKey = "card_title_language"
	MsgRichCardThinking              MsgKey = "rich_card_thinking"
	MsgRichCardCallingTools          MsgKey = "rich_card_calling_tools"
	MsgRichCardAnswering             MsgKey = "rich_card_answering"
	MsgRichCardDone                  MsgKey = "rich_card_done"
	MsgRichCardError                 MsgKey = "rich_card_error"
	MsgRichCardCompletedBody         MsgKey = "rich_card_completed_body"
	MsgRichCardErrorBody             MsgKey = "rich_card_error_body"
	MsgRichCardPrivacyNotice         MsgKey = "rich_card_privacy_notice"
	MsgRichCardProgressFormat        MsgKey = "rich_card_progress_format"
	MsgRichCardThinkingSummary       MsgKey = "rich_card_thinking_summary"
	MsgRichCardToolSummary           MsgKey = "rich_card_tool_summary"
	MsgRichCardAnswerSummary         MsgKey = "rich_card_answer_summary"
	MsgRichCardUpstreamError         MsgKey = "rich_card_upstream_error"
	MsgRichCardErrorSummary          MsgKey = "rich_card_error_summary"
	MsgRichCardUsageLimit            MsgKey = "rich_card_usage_limit"
	MsgRichCardUsageLimitBody        MsgKey = "rich_card_usage_limit_body"
	MsgRichCardUsageLimitSummary     MsgKey = "rich_card_usage_limit_summary"
	MsgRichCardModelCapacity         MsgKey = "rich_card_model_capacity"
	MsgRichCardModelCapacityBody     MsgKey = "rich_card_model_capacity_body"
	MsgRichCardModelCapacitySummary  MsgKey = "rich_card_model_capacity_summary"
	MsgRecentContextIncomplete       MsgKey = "recent_context_incomplete"
	MsgRecentContextHistoryTimeout   MsgKey = "recent_context_history_timeout"
	MsgRecentContextLimited          MsgKey = "recent_context_limited"
	MsgRecentContextMediaUnavailable MsgKey = "recent_context_media_unavailable"
	MsgRecentContextMediaTimeout     MsgKey = "recent_context_media_timeout"
	MsgRichCardAuthRequired          MsgKey = "rich_card_authentication_required"
	MsgRichCardAuthRequiredBody      MsgKey = "rich_card_authentication_required_body"
	MsgRichCardAuthRequiredSummary   MsgKey = "rich_card_authentication_required_summary"
	// Steer / presentation handoff (issue #27)
	MsgRichCardSteering          MsgKey = "rich_card_steering"
	MsgRichCardStopped           MsgKey = "rich_card_stopped"
	MsgRichCardStoppedBody       MsgKey = "rich_card_stopped_body"
	MsgRichCardRedirected        MsgKey = "rich_card_redirected"
	MsgRichCardRedirectedBody    MsgKey = "rich_card_redirected_body"
	MsgRichCardRedirectedSummary MsgKey = "rich_card_redirected_summary"
	MsgCardTitleModel            MsgKey = "card_title_model"
	MsgCardTitleReasoning        MsgKey = "card_title_reasoning"
	MsgCardTitleMode             MsgKey = "card_title_mode"
	MsgCardTitleSessions         MsgKey = "card_title_sessions"
	MsgCardTitleSessionsPaged    MsgKey = "card_title_sessions_paged"
	MsgCardTitleCurrentSession   MsgKey = "card_title_current_session"
	MsgCardTitleHistory          MsgKey = "card_title_history"
	MsgCardTitleHistoryLast      MsgKey = "card_title_history_last"
	MsgCardTitleProvider         MsgKey = "card_title_provider"
	MsgCardTitleCron             MsgKey = "card_title_cron"
	MsgCardTitleTimer            MsgKey = "card_title_timer"
	MsgCardTitleHeartbeat        MsgKey = "card_title_heartbeat"
	MsgCardTitleCommands         MsgKey = "card_title_commands"
	MsgCardTitleAlias            MsgKey = "card_title_alias"
	MsgCardTitleConfig           MsgKey = "card_title_config"
	MsgCardTitleSkills           MsgKey = "card_title_skills"
	MsgCardTitleDoctor           MsgKey = "card_title_doctor"
	MsgCardTitleVersion          MsgKey = "card_title_version"
	MsgCardTitleUpgrade          MsgKey = "card_title_upgrade"
	MsgListItem                  MsgKey = "list_item"
	MsgListEmptySummary          MsgKey = "list_empty_summary"
	MsgCronIDLabel               MsgKey = "cron_id_label"
	MsgCronFailedSuffix          MsgKey = "cron_failed_suffix"

	MsgTimerNotAvailable    MsgKey = "timer_not_available"
	MsgTimerUsage           MsgKey = "timer_usage"
	MsgTimerAddUsage        MsgKey = "timer_add_usage"
	MsgTimerAdded           MsgKey = "timer_added"
	MsgTimerAddedExec       MsgKey = "timer_added_exec"
	MsgTimerAddExecUsage    MsgKey = "timer_addexec_usage"
	MsgTimerEmpty           MsgKey = "timer_empty"
	MsgTimerListTitle       MsgKey = "timer_list_title"
	MsgTimerListFooter      MsgKey = "timer_list_footer"
	MsgTimerDelUsage        MsgKey = "timer_del_usage"
	MsgTimerMuteUsage       MsgKey = "timer_mute_usage"
	MsgTimerDeleted         MsgKey = "timer_deleted"
	MsgTimerNotFound        MsgKey = "timer_not_found"
	MsgTimerMuted           MsgKey = "timer_muted"
	MsgTimerUnmuted         MsgKey = "timer_unmuted"
	MsgTimerCardHint        MsgKey = "timer_card_hint"
	MsgTimerBtnMute         MsgKey = "timer_btn_mute"
	MsgTimerBtnUnmute       MsgKey = "timer_btn_unmute"
	MsgTimerBtnDelete       MsgKey = "timer_btn_delete"
	MsgTimerIDLabel         MsgKey = "timer_id_label"
	MsgTimerScheduledLabel  MsgKey = "timer_scheduled_label"
	MsgTimerFailedSuffix    MsgKey = "timer_failed_suffix"
	MsgCommandsTagAgent     MsgKey = "commands_tag_agent"
	MsgCommandsTagShell     MsgKey = "commands_tag_shell"
	MsgUpgradeTimeoutSuffix MsgKey = "upgrade_timeout_suffix"

	MsgCronScheduleLabel MsgKey = "cron_schedule_label"
	MsgCronNextRunLabel  MsgKey = "cron_next_run_label"
	MsgCronLastRunLabel  MsgKey = "cron_last_run_label"

	MsgPermBtnAllow    MsgKey = "perm_btn_allow"
	MsgPermBtnDeny     MsgKey = "perm_btn_deny"
	MsgPermBtnAllowAll MsgKey = "perm_btn_allow_all"
	MsgPermCardTitle   MsgKey = "perm_card_title"
	MsgPermCardBody    MsgKey = "perm_card_body"
	MsgPermCardNote    MsgKey = "perm_card_note"

	MsgAskQuestionTitle     MsgKey = "ask_question_title"
	MsgAskQuestionNote      MsgKey = "ask_question_note"
	MsgAskQuestionNoteMulti MsgKey = "ask_question_note_multi"
	MsgAskQuestionMulti     MsgKey = "ask_question_multi"
	MsgAskQuestionPrompt    MsgKey = "ask_question_prompt"
	MsgAskQuestionAnswered  MsgKey = "ask_question_answered"

	MsgCommandsTitle        MsgKey = "commands_title"
	MsgCommandsEmpty        MsgKey = "commands_empty"
	MsgCommandsHint         MsgKey = "commands_hint"
	MsgCommandsUsage        MsgKey = "commands_usage"
	MsgCommandsAddUsage     MsgKey = "commands_add_usage"
	MsgCommandsAddExecUsage MsgKey = "commands_addexec_usage"
	MsgCommandsAdded        MsgKey = "commands_added"
	MsgCommandsExecAdded    MsgKey = "commands_exec_added"
	MsgCommandsAddExists    MsgKey = "commands_add_exists"
	MsgCommandsDelUsage     MsgKey = "commands_del_usage"
	MsgCommandsDeleted      MsgKey = "commands_deleted"
	MsgCommandsNotFound     MsgKey = "commands_not_found"

	MsgScheduledShellCanceled MsgKey = "scheduled_shell_canceled"
	MsgScheduledShellTimeout  MsgKey = "scheduled_shell_timeout"
	MsgCommandExecTimeout     MsgKey = "command_exec_timeout"
	MsgCommandExecError       MsgKey = "command_exec_error"
	MsgCommandExecSuccess     MsgKey = "command_exec_success"

	MsgSkillsTitle MsgKey = "skills_title"
	MsgSkillsEmpty MsgKey = "skills_empty"
	MsgSkillsHint  MsgKey = "skills_hint"

	MsgConfigTitle                 MsgKey = "config_title"
	MsgConfigHint                  MsgKey = "config_hint"
	MsgConfigGetUsage              MsgKey = "config_get_usage"
	MsgConfigSetUsage              MsgKey = "config_set_usage"
	MsgConfigUpdated               MsgKey = "config_updated"
	MsgConfigKeyNotFound           MsgKey = "config_key_not_found"
	MsgConfigReloaded              MsgKey = "config_reloaded"
	MsgChatRecoveryIdentityChanged MsgKey = "chat_recovery_identity_changed"
	MsgSessionRecovering           MsgKey = "session_recovering"
	MsgSessionRecovered            MsgKey = "session_recovered"

	MsgDoctorRunning           MsgKey = "doctor_running"
	MsgDoctorProcessName       MsgKey = "doctor_process_name"
	MsgDoctorPrivacyName       MsgKey = "doctor_privacy_name"
	MsgDoctorProcessIncomplete MsgKey = "doctor_process_incomplete"
	MsgDoctorPrivacyUnknown    MsgKey = "doctor_privacy_unknown"
	MsgDoctorTitle             MsgKey = "doctor_title"
	MsgDoctorSummary           MsgKey = "doctor_summary"

	MsgRestarting        MsgKey = "restarting"
	MsgRestartSuccess    MsgKey = "restart_success"
	MsgMigrationComplete MsgKey = "migration_complete"

	MsgUpgradeChecking            MsgKey = "upgrade_checking"
	MsgUpgradeCheckingChannel     MsgKey = "upgrade_checking_channel"
	MsgUpgradeUpToDate            MsgKey = "upgrade_up_to_date"
	MsgUpgradeUpToDateChannel     MsgKey = "upgrade_up_to_date_channel"
	MsgUpgradeChannelUsage        MsgKey = "upgrade_channel_usage"
	MsgUpgradeChannelSummary      MsgKey = "upgrade_channel_summary"
	MsgUpgradeAvailable           MsgKey = "upgrade_available"
	MsgUpgradeAvailableAction     MsgKey = "upgrade_available_action"
	MsgUpgradePlanDetails         MsgKey = "upgrade_plan_details"
	MsgUpgradePlanMissing         MsgKey = "upgrade_plan_missing"
	MsgUpgradePlanChannelMismatch MsgKey = "upgrade_plan_channel_mismatch"
	MsgUpgradeDownloading         MsgKey = "upgrade_downloading"
	MsgUpgradeSuccess             MsgKey = "upgrade_success"
	MsgUpgradeInstalledUnverified MsgKey = "upgrade_installed_unverified"
	MsgUpgradeDevBuild            MsgKey = "upgrade_dev_build"

	MsgSetupOtherDirectory MsgKey = "setup_other_directory"

	MsgSetupDesktopCodex  MsgKey = "setup_desktop_codex"
	MsgSetupCheckCodex    MsgKey = "setup_check_codex"
	MsgSetupScanProject   MsgKey = "setup_scan_project"
	MsgSetupRetryOwner    MsgKey = "setup_retry_owner"
	MsgSetupMissingOwner  MsgKey = "setup_missing_owner"
	MsgSetupServiceFailed MsgKey = "setup_service_failed"
	MsgSetupChatReady     MsgKey = "setup_chat_ready"
	MsgSetupGroupAccess   MsgKey = "setup_group_access"

	MsgWebNotSupported MsgKey = "web_not_supported"
	MsgWebNotEnabled   MsgKey = "web_not_enabled"
	MsgWebSetupSuccess MsgKey = "web_setup_success"
	MsgWebNeedRestart  MsgKey = "web_need_restart"
	MsgWebStatus       MsgKey = "web_status"

	MsgSetupToolsUnavailable MsgKey = "setup_tools_unavailable"

	MsgAliasEmpty      MsgKey = "alias_empty"
	MsgAliasListHeader MsgKey = "alias_list_header"
	MsgAliasAdded      MsgKey = "alias_added"
	MsgAliasDeleted    MsgKey = "alias_deleted"
	MsgAliasNotFound   MsgKey = "alias_not_found"
	MsgAliasUsage      MsgKey = "alias_usage"

	MsgNewSessionCreated      MsgKey = "new_session_created"
	MsgSessionAutoResetIdle   MsgKey = "session_auto_reset_idle"
	MsgSessionClosingGraceful MsgKey = "session_closing_graceful"
	MsgSessionCloseFailed     MsgKey = "session_close_failed"
	MsgSessionResumeUnsafe    MsgKey = "session_resume_unsafe"

	MsgDeleteUsage              MsgKey = "delete_usage"
	MsgDeleteSuccess            MsgKey = "delete_success"
	MsgDeleteActiveDenied       MsgKey = "delete_active_denied"
	MsgDeleteNotSupported       MsgKey = "delete_not_supported"
	MsgDeleteModeTitle          MsgKey = "delete_mode_title"
	MsgDeleteModeSelect         MsgKey = "delete_mode_select"
	MsgDeleteModeSelected       MsgKey = "delete_mode_selected"
	MsgDeleteModeSelectedCount  MsgKey = "delete_mode_selected_count"
	MsgDeleteModeDeleteSelected MsgKey = "delete_mode_delete_selected"
	MsgDeleteModeCancel         MsgKey = "delete_mode_cancel"
	MsgDeleteModeConfirmTitle   MsgKey = "delete_mode_confirm_title"
	MsgDeleteModeConfirmButton  MsgKey = "delete_mode_confirm_button"
	MsgDeleteModeBackButton     MsgKey = "delete_mode_back_button"
	MsgDeleteModeEmptySelection MsgKey = "delete_mode_empty_selection"
	MsgDeleteModeResultTitle    MsgKey = "delete_mode_result_title"
	MsgDeleteModeDeletingTitle  MsgKey = "delete_mode_deleting_title"
	MsgDeleteModeDeletingBody   MsgKey = "delete_mode_deleting_body"
	MsgDeleteModeMissingSession MsgKey = "delete_mode_missing_session"

	MsgSwitchSuccess   MsgKey = "switch_success"
	MsgSwitchNoMatch   MsgKey = "switch_no_match"
	MsgSwitchNoSession MsgKey = "switch_no_session"

	MsgCommandTimeout MsgKey = "command_timeout"

	MsgBannedWordBlocked MsgKey = "banned_word_blocked"
	MsgCommandDisabled   MsgKey = "command_disabled"
	MsgAdminRequired     MsgKey = "admin_required"
	MsgRateLimited       MsgKey = "rate_limited"
	MsgPsSent            MsgKey = "ps_sent"
	MsgPsSendFailed      MsgKey = "ps_send_failed"
	MsgPsEmpty           MsgKey = "ps_empty"
	MsgPsNoSession       MsgKey = "ps_no_session"

	// Steer (append input to the in-flight turn, issue #27)
	MsgSteered                 MsgKey = "steered"
	MsgSteerPending            MsgKey = "steer_pending"
	MsgSteerUnsupportedBackend MsgKey = "steer_unsupported_backend"
	MsgSteerTurnGone           MsgKey = "steer_turn_gone"
	MsgSteerOutcomeUnknown     MsgKey = "steer_outcome_unknown"
	MsgSteerMergedCompleted    MsgKey = "steer_merged_completed"

	MsgCompletionNotification     MsgKey = "completion_notification"
	MsgCompletionOpenConversation MsgKey = "completion_open_conversation"

	// Proactive update notice (daemon-side)
	MsgUpdateNoticeAvailable MsgKey = "update_notice_available"
	// Keep typed reply instructions in the footnote on interactive cards.
	MsgUpdateNoticeAvailableAction MsgKey = "update_notice_available_action"
	MsgUpdateBtnNow                MsgKey = "update_btn_now"
	MsgUpdateBtnDirect             MsgKey = "update_btn_direct"
	MsgUpdateBtnChangelog          MsgKey = "update_btn_changelog"
	// Hint footnotes: shown alongside a button to make the
	// natural-language route discoverable without competing with it.
	MsgUpdateHintReplyUpdate  MsgKey = "update_hint_reply_update"
	MsgUpdateHintReplyConfirm MsgKey = "update_hint_reply_confirm"

	// Feedback channel (/feedback and proactive capability-gap prompts)
	MsgFeedbackUsage          MsgKey = "feedback_usage"
	MsgFeedbackSubmitted      MsgKey = "feedback_submitted"
	MsgFeedbackSubmitFailed   MsgKey = "feedback_submit_failed"
	MsgFeedbackDisabled       MsgKey = "feedback_disabled"
	MsgFeedbackHint           MsgKey = "feedback_hint"
	MsgFeedbackOfferSubmit    MsgKey = "feedback_offer_submit"
	MsgFeedbackAskTitle       MsgKey = "feedback_ask_title"
	MsgFeedbackBtnSubmit      MsgKey = "feedback_btn_submit"
	MsgFeedbackPendingMissing MsgKey = "feedback_pending_missing"

	MsgWhoamiTitle     MsgKey = "whoami_title"
	MsgWhoamiCardTitle MsgKey = "whoami_card_title"
	MsgWhoamiName      MsgKey = "whoami_name"
	MsgWhoamiPlatform  MsgKey = "whoami_platform"
	MsgWhoamiUsage     MsgKey = "whoami_usage"

	MsgRelayNoBinding     MsgKey = "relay_no_binding"
	MsgRelayBound         MsgKey = "relay_bound"
	MsgRelayBindRemoved   MsgKey = "relay_bind_removed"
	MsgRelayBindNotFound  MsgKey = "relay_bind_not_found"
	MsgRelayBindSuccess   MsgKey = "relay_bind_success"
	MsgRelayUsage         MsgKey = "relay_usage"
	MsgRelayNotAvailable  MsgKey = "relay_not_available"
	MsgRelayUnbound       MsgKey = "relay_unbound"
	MsgRelayBindSelf      MsgKey = "relay_bind_self"
	MsgRelayNotFound      MsgKey = "relay_not_found"
	MsgRelayNoTarget      MsgKey = "relay_no_target"
	MsgRelaySetupHint     MsgKey = "relay_setup_hint"
	MsgRelaySetupOK       MsgKey = "relay_setup_ok"
	MsgRelaySetupExists   MsgKey = "relay_setup_exists"
	MsgRelaySetupNoMemory MsgKey = "relay_setup_no_memory"
	MsgSetupNative        MsgKey = "setup_native"
	MsgCronSetupOK        MsgKey = "cron_setup_ok"

	MsgSearchUsage    MsgKey = "search_usage"
	MsgSearchError    MsgKey = "search_error"
	MsgSearchNoResult MsgKey = "search_no_result"
	MsgSearchResult   MsgKey = "search_result"
	MsgSearchHint     MsgKey = "search_hint"

	MsgBuiltinCmdNew       MsgKey = "new"
	MsgBuiltinCmdList      MsgKey = "list"
	MsgBuiltinCmdSearch    MsgKey = "search"
	MsgBuiltinCmdSwitch    MsgKey = "switch"
	MsgBuiltinCmdDelete    MsgKey = "delete"
	MsgBuiltinCmdName      MsgKey = "name"
	MsgBuiltinCmdCurrent   MsgKey = "current"
	MsgBuiltinCmdHistory   MsgKey = "history"
	MsgBuiltinCmdProvider  MsgKey = "provider"
	MsgBuiltinCmdMemory    MsgKey = "memory"
	MsgBuiltinCmdAllow     MsgKey = "allow"
	MsgBuiltinCmdModel     MsgKey = "model"
	MsgBuiltinCmdReasoning MsgKey = "reasoning"
	MsgBuiltinCmdMode      MsgKey = "mode"
	MsgBuiltinCmdLang      MsgKey = "lang"
	MsgBuiltinCmdQuiet     MsgKey = "quiet"
	MsgBuiltinCmdCompress  MsgKey = "compress"
	MsgBuiltinCmdStop      MsgKey = "stop"
	MsgBuiltinCmdCron      MsgKey = "cron"
	MsgBuiltinCmdCommands  MsgKey = "commands"
	MsgBuiltinCmdAlias     MsgKey = "alias"
	MsgBuiltinCmdSkills    MsgKey = "skills"
	MsgBuiltinCmdConfig    MsgKey = "config"
	MsgMacTitle            MsgKey = "mac_setup_Title"
	MsgMacLegacyIntro      MsgKey = "mac_setup_LegacyIntro"
	MsgMacReopen           MsgKey = "mac_setup_Reopen"
	MsgMacIntro            MsgKey = "mac_setup_Intro"
	MsgMacAccess           MsgKey = "mac_setup_Access"
	MsgMacAccessHint       MsgKey = "mac_setup_AccessHint"
	MsgMacScreen           MsgKey = "mac_setup_Screen"
	MsgMacScreenHint       MsgKey = "mac_setup_ScreenHint"
	MsgMacFolders          MsgKey = "mac_setup_Folders"
	MsgMacFoldersHint      MsgKey = "mac_setup_FoldersHint"
	MsgMacApps             MsgKey = "mac_setup_Apps"
	MsgMacAppsHint         MsgKey = "mac_setup_AppsHint"
	MsgMacGranted          MsgKey = "mac_setup_Granted"
	MsgMacLater            MsgKey = "mac_setup_Later"
	MsgMacDone             MsgKey = "mac_setup_Done"
	MsgMacMore             MsgKey = "mac_setup_More"
	MsgMacBack             MsgKey = "mac_setup_Back"
	MsgMacDrag             MsgKey = "mac_setup_Drag"
	MsgMacOpen             MsgKey = "mac_setup_Open"
	MsgMacCheck            MsgKey = "mac_setup_Check"
	MsgMacAlternative      MsgKey = "mac_setup_Alternative"
	MsgMacPrompt           MsgKey = "mac_setup_Prompt"
	MsgMacReveal           MsgKey = "mac_setup_Reveal"
	MsgMacFallback         MsgKey = "mac_setup_Fallback"
	MsgMacPending          MsgKey = "mac_setup_Pending"
	MsgMacFailed           MsgKey = "mac_setup_Failed"
	MsgMacFolderHelp       MsgKey = "mac_setup_FolderHelp"
	MsgMacAppHelp          MsgKey = "mac_setup_AppHelp"
	MsgMacDesktop          MsgKey = "mac_setup_Desktop"
	MsgMacDocuments        MsgKey = "mac_setup_Documents"
	MsgMacDownloads        MsgKey = "mac_setup_Downloads"
	MsgMacAllow            MsgKey = "mac_setup_Allow"
	MsgMacUnconfirmed      MsgKey = "mac_setup_Unconfirmed"
	MsgMacNotRunning       MsgKey = "mac_setup_NotRunning"
	MsgMacAllowedDetail    MsgKey = "mac_setup_AllowedDetail"
	MsgMacAccess27         MsgKey = "mac_setup_Access27"
	MsgMacPrivacy27        MsgKey = "mac_setup_Privacy27"
	MsgMacPrivacy12        MsgKey = "mac_setup_Privacy12"
	MsgMacScreenAudio      MsgKey = "mac_setup_ScreenAudio"
	MsgMacAudioOnly        MsgKey = "mac_setup_AudioOnly"
	MsgMacExample          MsgKey = "mac_setup_Example"
	MsgMacSwitch           MsgKey = "mac_setup_Switch"
	MsgMacTick             MsgKey = "mac_setup_Tick"
	MsgMacMissing          MsgKey = "mac_setup_Missing"
	MsgMacListed           MsgKey = "mac_setup_Listed"
	MsgMacThen             MsgKey = "mac_setup_Then"
	MsgMacCopyPath         MsgKey = "mac_setup_CopyPath"
	MsgMacCopied           MsgKey = "mac_setup_Copied"
	MsgMacConfirm          MsgKey = "mac_setup_Confirm"
	MsgMacCancelled        MsgKey = "mac_setup_Cancelled"
	MsgMacMissingFile      MsgKey = "mac_setup_MissingFile"
	MsgMacRetryHint        MsgKey = "mac_setup_RetryHint"
	MsgMacRetryFolders     MsgKey = "mac_setup_RetryFolders"
	MsgMacRetry            MsgKey = "mac_setup_Retry"
	MsgMacUnchecked        MsgKey = "mac_setup_Unchecked"
	MsgMacChecking         MsgKey = "mac_setup_Checking"
	MsgMacStop             MsgKey = "mac_setup_Stop"
	MsgMacDenied           MsgKey = "mac_setup_Denied"
	MsgMacAvailable        MsgKey = "mac_setup_Available"
	MsgMacSelected         MsgKey = "mac_setup_Selected"
	MsgMacCopyCommand      MsgKey = "mac_setup_CopyCommand"
	MsgMacSettings12       MsgKey = "mac_setup_Settings12"
	MsgMacRecheck          MsgKey = "mac_setup_Recheck"

	MsgBuiltinCmdPermissions MsgKey = "permissions"
	MsgPermissionPrivate     MsgKey = "permission_private"
	MsgPermissionReport      MsgKey = "permission_report"
	MsgBuiltinCmdDoctor      MsgKey = "doctor"
	MsgBuiltinCmdUpgrade     MsgKey = "upgrade"
	MsgBuiltinCmdRestart     MsgKey = "restart"
	MsgBuiltinCmdStatus      MsgKey = "status"
	MsgBuiltinCmdUsage       MsgKey = "usage"
	MsgBuiltinCmdVersion     MsgKey = "version"
	MsgBuiltinCmdHelp        MsgKey = "help"
	MsgBuiltinCmdStart       MsgKey = "start"
	MsgBuiltinCmdBind        MsgKey = "bind"
	MsgBuiltinCmdShell       MsgKey = "shell"
	MsgBuiltinCmdDir         MsgKey = "dir"
	MsgBuiltinCmdDiff        MsgKey = "diff"
	MsgBuiltinCmdPs          MsgKey = "ps"

	MsgDiffEmpty       MsgKey = "diff_empty"
	MsgDiffNoDiff2HTML MsgKey = "diff_no_diff2html"

	MsgDirChanged          MsgKey = "dir_changed"
	MsgDirCurrent          MsgKey = "dir_current"
	MsgDirReset            MsgKey = "dir_reset"
	MsgDirUsage            MsgKey = "dir_usage"
	MsgDirNotSupported     MsgKey = "dir_not_supported"
	MsgDirInvalidPath      MsgKey = "dir_invalid_path"
	MsgDirHistoryTitle     MsgKey = "dir_history_title"
	MsgDirHistoryHint      MsgKey = "dir_history_hint"
	MsgDirInvalidIndex     MsgKey = "dir_invalid_index"
	MsgDirNoHistory        MsgKey = "dir_no_history"
	MsgDirNoPrevious       MsgKey = "dir_no_previous"
	MsgDirCardTitle        MsgKey = "dir_card_title"
	MsgDirCardPageHint     MsgKey = "dir_card_page_hint"
	MsgDirCardEmptyHistory MsgKey = "dir_card_empty_history"
	MsgDirCardReset        MsgKey = "dir_card_reset"
	MsgDirCardPrev         MsgKey = "dir_card_prev"
	MsgShow                MsgKey = "show"
	MsgShowUsage           MsgKey = "show_usage"
	MsgShowParseError      MsgKey = "show_parse_error"
	MsgShowNotFound        MsgKey = "show_not_found"
	MsgShowDirWithLocation MsgKey = "show_dir_with_location"
	MsgShowReadFailed      MsgKey = "show_read_failed"

	// Multi-workspace messages
	MsgWsNotEnabled             MsgKey = "ws_not_enabled"
	MsgWsNoBinding              MsgKey = "ws_no_binding"
	MsgWsInfo                   MsgKey = "ws_info"
	MsgWsInfoShared             MsgKey = "ws_info_shared"
	MsgWsUsage                  MsgKey = "ws_usage"
	MsgWsInitUsage              MsgKey = "ws_init_usage"
	MsgWsBindUsage              MsgKey = "ws_bind_usage"
	MsgWsBindSuccess            MsgKey = "ws_bind_success"
	MsgWsBindNotFound           MsgKey = "ws_bind_not_found"
	MsgWsRouteUsage             MsgKey = "ws_route_usage"
	MsgWsRouteSuccess           MsgKey = "ws_route_success"
	MsgWsRouteAbsoluteRequired  MsgKey = "ws_route_absolute_required"
	MsgWsRouteNotFound          MsgKey = "ws_route_not_found"
	MsgWsRouteNotDirectory      MsgKey = "ws_route_not_directory"
	MsgWsUnbindSuccess          MsgKey = "ws_unbind_success"
	MsgWsListEmpty              MsgKey = "ws_list_empty"
	MsgWsListTitle              MsgKey = "ws_list_title"
	MsgWsSharedNoBinding        MsgKey = "ws_shared_no_binding"
	MsgWsSharedUsage            MsgKey = "ws_shared_usage"
	MsgWsSharedBindSuccess      MsgKey = "ws_shared_bind_success"
	MsgWsSharedRouteSuccess     MsgKey = "ws_shared_route_success"
	MsgWsSharedUnbindSuccess    MsgKey = "ws_shared_unbind_success"
	MsgWsSharedListEmpty        MsgKey = "ws_shared_list_empty"
	MsgWsSharedListTitle        MsgKey = "ws_shared_list_title"
	MsgWsSharedOnlyHint         MsgKey = "ws_shared_only_hint"
	MsgWsNotFoundHint           MsgKey = "ws_not_found_hint"
	MsgWsNotFoundHintGitOnly    MsgKey = "ws_not_found_hint_git_only"
	MsgWsResolutionError        MsgKey = "ws_resolution_error"
	MsgWsCloneProgress          MsgKey = "ws_clone_progress"
	MsgWsCloneSuccess           MsgKey = "ws_clone_success"
	MsgWsCloneFailed            MsgKey = "ws_clone_failed"
	MsgWsInitDirNotFound        MsgKey = "ws_init_dir_not_found"
	MsgWsInitInvalidTarget      MsgKey = "ws_init_invalid_target"
	MsgWsInitLocalPathsDisabled MsgKey = "ws_init_local_paths_disabled"
	MsgBackgroundAutoDenied     MsgKey = "background_auto_denied"
)

const (
	MsgUpdateReviewTitle      MsgKey = "update_flow_reviewtitle"
	MsgUpdateInstall          MsgKey = "update_flow_install"
	MsgUpdateAfterTasks       MsgKey = "update_flow_aftertasks"
	MsgUpdateLater            MsgKey = "update_flow_later"
	MsgUpdateCancel           MsgKey = "update_flow_cancel"
	MsgUpdateCheckAgain       MsgKey = "update_flow_checkagain"
	MsgUpdateCancelCheck      MsgKey = "update_flow_cancel_check"
	MsgUpdateVerifyingPackage MsgKey = "update_flow_verifying_package"
	MsgUpdateRetry            MsgKey = "update_flow_retry"
	MsgUpdateDetails          MsgKey = "update_flow_details"
	MsgUpdateImpact           MsgKey = "update_flow_impact"
	MsgUpdateActiveTasks      MsgKey = "update_flow_activetasks"
	MsgUpdateCheckingState    MsgKey = "update_flow_checkingstate"
	MsgUpdateWaitingState     MsgKey = "update_flow_waitingstate"
	MsgUpdateInstallingState  MsgKey = "update_flow_installingstate"
	MsgUpdateDownloadingState MsgKey = "update_flow_downloadingstate"
	MsgUpdateVerifyingState   MsgKey = "update_flow_verifyingstate"
	MsgUpdateRestartingState  MsgKey = "update_flow_restartingstate"
	MsgUpdateCompleteState    MsgKey = "update_flow_completestate"
	MsgUpdateFailureState     MsgKey = "update_flow_failurestate"
	MsgUpdateCancelledState   MsgKey = "update_flow_cancelledstate"
	MsgUpdateExpiredState     MsgKey = "update_flow_expiredstate"
	MsgUpdateBusyState        MsgKey = "update_flow_busystate"
	MsgUpdateElapsed          MsgKey = "update_flow_elapsed"
	MsgUpdateStillWaiting     MsgKey = "update_flow_stillwaiting"
	MsgUpdateRecoveryHint     MsgKey = "update_flow_recoveryhint"
	MsgUpdateAdmissionClosed  MsgKey = "update_flow_admissionclosed"
	MsgUpdateNPMScripts       MsgKey = "update_npm_scripts_blocked"
	MsgUpdateSafeFailure      MsgKey = "update_flow_safefailure"
	MsgUpdateUncertainFailure MsgKey = "update_flow_uncertainfailure"
	MsgUpdateMismatch         MsgKey = "update_flow_mismatch"
	MsgUpdateConnected        MsgKey = "update_flow_connected"
	MsgUpdatePartial          MsgKey = "update_flow_partial"
	MsgUpdateSummaryFallback  MsgKey = "update_flow_summaryfallback"
	MsgUpdateStable           MsgKey = "update_flow_stable"
	MsgUpdateBeta             MsgKey = "update_flow_beta"
	MsgUpdateNoResult         MsgKey = "update_flow_noresult"
	MsgUpdateInterrupted      MsgKey = "update_flow_interrupted"
	MsgUpdateWaitingExpired   MsgKey = "update_flow_waitingexpired"
)

var messages = map[MsgKey]map[Language]string{
	MsgUpdateReviewTitle: {
		LangEnglish:            "Review update",
		LangChinese:            "准备更新",
		LangTraditionalChinese: "準備更新",
		LangJapanese:           "更新の確認",
		LangSpanish:            "Revisar actualización",
	},
	MsgUpdateInstall: {
		LangEnglish:            "Update and restart",
		LangChinese:            "更新并重启",
		LangTraditionalChinese: "更新並重新啟動",
		LangJapanese:           "更新して再起動",
		LangSpanish:            "Actualizar y reiniciar",
	},
	MsgUpdateAfterTasks: {
		LangEnglish:            "Update when tasks finish",
		LangChinese:            "任务结束后更新",
		LangTraditionalChinese: "任務結束後更新",
		LangJapanese:           "タスク完了後に更新",
		LangSpanish:            "Actualizar al terminar las tareas",
	},
	MsgUpdateLater: {
		LangEnglish:            "Later",
		LangChinese:            "稍后",
		LangTraditionalChinese: "稍後",
		LangJapanese:           "あとで",
		LangSpanish:            "Más tarde",
	},
	MsgUpdateCancel: {
		LangEnglish:            "Cancel waiting",
		LangChinese:            "取消等待",
		LangTraditionalChinese: "取消等待",
		LangJapanese:           "待機をキャンセル",
		LangSpanish:            "Cancelar espera",
	},
	MsgUpdateCheckAgain: {
		LangEnglish:            "Check again",
		LangChinese:            "重新检查",
		LangTraditionalChinese: "重新檢查",
		LangJapanese:           "再確認",
		LangSpanish:            "Volver a comprobar",
	},
	MsgUpdateCancelCheck: {
		LangEnglish: "Cancel check", LangChinese: "取消检查", LangTraditionalChinese: "取消檢查", LangJapanese: "確認をキャンセル", LangSpanish: "Cancelar comprobación",
	},
	MsgUpdateVerifyingPackage: {
		LangEnglish: "Verifying update package", LangChinese: "正在校验安装包", LangTraditionalChinese: "正在驗證安裝套件", LangJapanese: "更新パッケージを検証中", LangSpanish: "Verificando el paquete",
	},
	MsgUpdateRetry: {
		LangEnglish:            "Retry this update",
		LangChinese:            "重试本次更新",
		LangTraditionalChinese: "重試本次更新",
		LangJapanese:           "この更新を再試行",
		LangSpanish:            "Reintentar esta actualización",
	},
	MsgUpdateDetails: {
		LangEnglish:            "Full release notes",
		LangChinese:            "完整更新说明",
		LangTraditionalChinese: "完整更新說明",
		LangJapanese:           "リリースノート",
		LangSpanish:            "Notas completas",
	},
	MsgUpdateImpact: {
		LangEnglish:            "The service and all its bots will briefly go offline during restart. Existing tasks finish first; configuration and conversation history are kept.",
		LangChinese:            "更新后将重启此服务，所有机器人会短暂离线。先等待已有任务结束，保留配置和对话记录。",
		LangTraditionalChinese: "更新後將重新啟動此服務，所有機器人會短暫離線。先等待現有任務結束，保留設定和對話記錄。",
		LangJapanese:           "再起動中は全ボットが一時的にオフラインになります。実行中のタスクの完了を待ち、設定と会話履歴を保持します。",
		LangSpanish:            "El servicio y sus bots quedarán brevemente sin conexión. Se espera a las tareas activas y se conservan la configuración y el historial.",
	},
	MsgUpdateActiveTasks: {
		LangEnglish:            "%d tasks are running in this service.",
		LangChinese:            "此服务有 %d 项任务正在运行。",
		LangTraditionalChinese: "此服務有 %d 項任務正在執行。",
		LangJapanese:           "このサービスで %d 件のタスクが実行中です。",
		LangSpanish:            "Hay %d tareas activas en este servicio.",
	},
	MsgUpdateCheckingState: {
		LangEnglish:            "Checking for updates",
		LangChinese:            "正在检查更新",
		LangTraditionalChinese: "正在檢查更新",
		LangJapanese:           "更新を確認中",
		LangSpanish:            "Buscando actualizaciones",
	},
	MsgUpdateWaitingState: {
		LangEnglish:            "Waiting for running tasks to finish",
		LangChinese:            "等待运行中的任务结束",
		LangTraditionalChinese: "等待執行中的任務結束",
		LangJapanese:           "実行中のタスクの完了を待機中",
		LangSpanish:            "Esperando a que terminen las tareas",
	},
	MsgUpdateInstallingState: {
		LangEnglish:            "Installing update",
		LangChinese:            "正在安装更新",
		LangTraditionalChinese: "正在安裝更新",
		LangJapanese:           "更新をインストール中",
		LangSpanish:            "Instalando actualización",
	},
	MsgUpdateDownloadingState: {
		LangEnglish:            "Downloading update",
		LangChinese:            "正在下载更新",
		LangTraditionalChinese: "正在下載更新",
		LangJapanese:           "更新をダウンロード中",
		LangSpanish:            "Descargando actualización",
	},
	MsgUpdateVerifyingState: {
		LangEnglish:            "Verifying installed version",
		LangChinese:            "正在校验安装版本",
		LangTraditionalChinese: "正在驗證安裝版本",
		LangJapanese:           "インストール済みバージョンを検証中",
		LangSpanish:            "Verificando la versión instalada",
	},
	MsgUpdateRestartingState: {
		LangEnglish:            "Installed · restoring the service connection",
		LangChinese:            "安装完成 · 正在恢复服务连接",
		LangTraditionalChinese: "安裝完成 · 正在恢復服務連線",
		LangJapanese:           "インストール完了・接続を復元中",
		LangSpanish:            "Instalada · restableciendo la conexión",
	},
	MsgUpdateCompleteState: {
		LangEnglish:            "Update complete",
		LangChinese:            "更新完成",
		LangTraditionalChinese: "更新完成",
		LangJapanese:           "更新完了",
		LangSpanish:            "Actualización completada",
	},
	MsgUpdateFailureState: {
		LangEnglish:            "Update needs attention",
		LangChinese:            "更新需要处理",
		LangTraditionalChinese: "更新需要處理",
		LangJapanese:           "更新を確認してください",
		LangSpanish:            "La actualización requiere atención",
	},
	MsgUpdateCancelledState: {
		LangEnglish:            "Update cancelled · nothing was installed",
		LangChinese:            "已取消更新 · 尚未安装新版本",
		LangTraditionalChinese: "已取消更新 · 尚未安裝新版本",
		LangJapanese:           "更新をキャンセルしました・未インストール",
		LangSpanish:            "Actualización cancelada · sin instalar",
	},
	MsgUpdateExpiredState: {
		LangEnglish:            "This update confirmation expired. Check again before installing.",
		LangChinese:            "本次更新确认已过期，请重新检查后安装。",
		LangTraditionalChinese: "本次更新確認已過期，請重新檢查後安裝。",
		LangJapanese:           "更新の確認が期限切れです。再確認してください。",
		LangSpanish:            "La confirmación caducó. Vuelve a comprobar antes de instalar.",
	},
	MsgUpdateBusyState: {
		LangEnglish:            "An update is already in progress in this service.",
		LangChinese:            "此服务已有更新正在进行。",
		LangTraditionalChinese: "此服務已有更新正在進行。",
		LangJapanese:           "このサービスは既に更新中です。",
		LangSpanish:            "Ya hay una actualización en curso.",
	},
	MsgUpdateElapsed: {
		LangEnglish:            "Elapsed: %s",
		LangChinese:            "已用时：%s",
		LangTraditionalChinese: "已用時：%s",
		LangJapanese:           "経過時間：%s",
		LangSpanish:            "Tiempo transcurrido: %s",
	},
	MsgUpdateStillWaiting: {
		LangEnglish:            "Waiting for the current step to return. No new progress has been reported.",
		LangChinese:            "仍在等待当前步骤返回，暂未收到新的进度。",
		LangTraditionalChinese: "仍在等待目前步驟返回，暫未收到新的進度。",
		LangJapanese:           "現在の処理の応答を待っています。新しい進捗はありません。",
		LangSpanish:            "Esperando al paso actual; aún no hay nuevos avances.",
	},
	MsgUpdateRecoveryHint: {
		LangEnglish:            "If the service does not reconnect, run codex-on-lark daemon status and codex-on-lark doctor on the host. The update result is kept for recovery.",
		LangChinese:            "若服务未恢复，请在本机运行 codex-on-lark daemon status 和 codex-on-lark doctor。更新结果已保留，可恢复后查看。",
		LangTraditionalChinese: "若服務未恢復，請在本機執行 codex-on-lark daemon status 和 codex-on-lark doctor。更新結果已保留。",
		LangJapanese:           "再接続しない場合はホストで codex-on-lark daemon status と codex-on-lark doctor を実行してください。結果は保存されています。",
		LangSpanish:            "Si no vuelve la conexión, ejecuta codex-on-lark daemon status y codex-on-lark doctor en el equipo. El resultado queda guardado.",
	},
	MsgUpdateAdmissionClosed: {
		LangEnglish:            "The service is preparing an update. This request has not started; send it again after the update, or cancel the pending update.",
		LangChinese:            "服务正在准备更新，本条请求尚未开始。请更新结束后重发，或取消等待中的更新。",
		LangTraditionalChinese: "服務正在準備更新，本則請求尚未開始。請更新結束後重傳，或取消等待中的更新。",
		LangJapanese:           "更新の準備中です。このリクエストは未開始です。更新後に再送するか待機中の更新をキャンセルしてください。",
		LangSpanish:            "El servicio prepara una actualización. Esta petición no ha empezado; reenvíala al terminar o cancela la actualización pendiente.",
	},
	MsgUpdateNPMScripts: {
		LangEnglish:            "npm blocked the required install script. Before retrying, check that ignore-scripts is off and allow-scripts includes codex-on-lark for this installation prefix.",
		LangChinese:            "npm 阻止了更新所需的安装脚本。请检查此安装目录的 npm 配置，确认 ignore-scripts 已关闭、allow-scripts 已包含 codex-on-lark，然后重试。",
		LangTraditionalChinese: "npm 阻擋了更新所需的安裝指令碼。請檢查此安裝目錄的 npm 設定，確認 ignore-scripts 已關閉、allow-scripts 已包含 codex-on-lark，然後重試。",
		LangJapanese:           "更新に必要なインストールスクリプトが npm によってブロックされました。このインストール先の npm 設定で ignore-scripts が無効で、allow-scripts に codex-on-lark が含まれていることを確認してから、もう一度お試しください。",
		LangSpanish:            "npm bloqueó el script de instalación necesario. Antes de reintentar, comprueba que ignore-scripts esté desactivado y que allow-scripts incluya codex-on-lark para este prefijo de instalación.",
	},
	MsgUpdateSafeFailure: {
		LangEnglish:            "The update was not installed. The current service is still running.",
		LangChinese:            "尚未安装新版本，当前服务仍在运行。",
		LangTraditionalChinese: "尚未安裝新版本，目前服務仍在執行。",
		LangJapanese:           "更新は未インストールです。現在のサービスは実行中です。",
		LangSpanish:            "La actualización no se instaló. El servicio actual sigue ejecutándose.",
	},
	MsgUpdateUncertainFailure: {
		LangEnglish:            "Installation may have changed files. The service was not restarted. Check the installed version before retrying.",
		LangChinese:            "安装可能已更改文件，服务尚未重启。请检查已安装版本后再重试。",
		LangTraditionalChinese: "安裝可能已更改檔案，服務尚未重新啟動。請檢查已安裝版本後再重試。",
		LangJapanese:           "ファイルが変更された可能性があります。再起動はしていません。再試行の前にインストール済みのバージョンを確認してください。",
		LangSpanish:            "La instalación puede haber cambiado archivos. El servicio no se reinició. Comprueba la versión instalada antes de reintentar.",
	},
	MsgUpdateMismatch: {
		LangEnglish:            "Expected %s, but the running version is %s. The requested update has not been activated.",
		LangChinese:            "目标版本为 %s，实际运行版本为 %s。本次更新尚未生效。",
		LangTraditionalChinese: "目標版本為 %s，實際執行版本為 %s。本次更新尚未生效。",
		LangJapanese:           "期待するバージョンは %s ですが、実行中は %s です。更新は有効になっていません。",
		LangSpanish:            "Se esperaba %s, pero está ejecutándose %s. La actualización aún no está activa.",
	},
	MsgUpdateConnected: {
		LangEnglish:            "Running %s · this chat connection is restored.",
		LangChinese:            "正在运行 %s · 当前聊天连接已恢复。",
		LangTraditionalChinese: "正在執行 %s · 目前聊天連線已恢復。",
		LangJapanese:           "%s が実行中・このチャットの接続を復元しました。",
		LangSpanish:            "Ejecutando %s · conexión de este chat restablecida.",
	},
	MsgUpdatePartial: {
		LangEnglish:            "Some other service connections are still unavailable.",
		LangChinese:            "此服务的部分其他连接尚未恢复。",
		LangTraditionalChinese: "此服務的部分其他連線尚未恢復。",
		LangJapanese:           "ほかの接続の一部はまだ利用できません。",
		LangSpanish:            "Algunas otras conexiones del servicio siguen sin estar disponibles.",
	},
	MsgUpdateSummaryFallback: {
		LangEnglish:            "A new version is available. See the release notes for the changes.",
		LangChinese:            "有新版本可用，具体变化请查看完整更新说明。",
		LangTraditionalChinese: "有新版本可用，具體變化請查看完整更新說明。",
		LangJapanese:           "新しいバージョンがあります。変更内容はリリースノートをご覧ください。",
		LangSpanish:            "Hay una nueva versión. Consulta las notas para ver los cambios.",
	},
	MsgUpdateStable: {
		LangEnglish:            "Stable",
		LangChinese:            "稳定版",
		LangTraditionalChinese: "穩定版",
		LangJapanese:           "安定版",
		LangSpanish:            "Estable",
	},
	MsgUpdateBeta: {
		LangEnglish:            "Beta",
		LangChinese:            "测试版",
		LangTraditionalChinese: "測試版",
		LangJapanese:           "ベータ版",
		LangSpanish:            "Beta",
	},
	MsgUpdateNoResult: {
		LangEnglish:            "There is no saved update result for this chat.",
		LangChinese:            "当前聊天没有已保存的更新结果。",
		LangTraditionalChinese: "目前聊天沒有已儲存的更新結果。",
		LangJapanese:           "このチャットに保存された更新結果はありません。",
		LangSpanish:            "No hay un resultado de actualización guardado para este chat.",
	},
	MsgUpdateInterrupted: {
		LangEnglish:            "The previous update was interrupted. Check the installed version before starting another update.",
		LangChinese:            "上次更新被中断。请先检查已安装版本，再开始新的更新。",
		LangTraditionalChinese: "上次更新被中斷。請先檢查已安裝版本，再開始新的更新。",
		LangJapanese:           "前回の更新が中断されました。インストール済みのバージョンを確認してください。",
		LangSpanish:            "La actualización anterior se interrumpió. Comprueba la versión instalada antes de empezar otra.",
	},
	MsgUpdateWaitingExpired: {
		LangEnglish:            "Waiting timed out. Existing tasks were not interrupted and no update was installed. Check again when the service is idle.",
		LangChinese:            "等待超时，未中断已有任务，也未安装更新。请空闲后重新检查。",
		LangTraditionalChinese: "等待逾時，未中斷現有任務，也未安裝更新。請閒置後重新檢查。",
		LangJapanese:           "待機がタイムアウトしました。タスクは中断されず、更新も未インストールです。",
		LangSpanish:            "La espera agotó el plazo. No se interrumpieron tareas ni se instaló nada. Vuelve a comprobar cuando esté libre.",
	},
	MsgImageDeliveryIncomplete: {
		LangEnglish:            "Image delivery incomplete: %d/%d confirmed. Check the failed group before retrying only the unconfirmed remainder: %v",
		LangChinese:            "图片发送未完成：已确认 %d/%d 张。请核对失败批次后，仅补发未确认的剩余图片：%v",
		LangTraditionalChinese: "圖片傳送未完成：已確認 %d/%d 張。請核對失敗批次後，僅補傳未確認的剩餘圖片：%v",
		LangJapanese:           "画像送信未完了：%d/%d 枚を確認済み。失敗したグループを確認し、未確認の画像のみ再送してください：%v",
		LangSpanish:            "Envío incompleto: %d/%d imágenes confirmadas. Comprueba el grupo fallido antes de reenviar solo las restantes sin confirmar: %v",
	},
	MsgFolderUnsupported: {
		LangEnglish:            "[Folder attachment is not supported. Please send individual files.]",
		LangChinese:            "[暂不支持文件夹附件，请发送单个文件。]",
		LangTraditionalChinese: "[暫不支援資料夾附件，請傳送個別檔案。]",
		LangJapanese:           "[フォルダー添付は未対応です。個別のファイルを送信してください。]",
		LangSpanish:            "[No se admiten carpetas adjuntas. Envía archivos individuales.]",
	},
	MsgCardHookAccepted: {
		LangEnglish:            "Action received. Processing.",
		LangChinese:            "已收到操作，正在处理。",
		LangTraditionalChinese: "已收到操作，正在處理。",
		LangJapanese:           "操作を受け付けました。処理中です。",
		LangSpanish:            "Acción recibida. Procesando.",
	},
	MsgCardHookUnavailable: {
		LangEnglish:            "This action could not be accepted. Please contact the operator.",
		LangChinese:            "暂时无法受理此操作，请联系维护者。",
		LangTraditionalChinese: "暫時無法受理此操作，請聯絡維護者。",
		LangJapanese:           "この操作を受け付けられませんでした。管理者に連絡してください。",
		LangSpanish:            "No se pudo aceptar esta acción. Contacta con el administrador.",
	},
	MsgImageUnavailable: {
		LangEnglish:            "[Image unavailable: download failed or resource missing. Please resend.]",
		LangChinese:            "[图片不可用：下载失败或资源缺失，请重新发送。]",
		LangTraditionalChinese: "[圖片不可用：下載失敗或資源缺失，請重新傳送。]",
		LangJapanese:           "[画像を利用できません。ダウンロード失敗またはリソース欠落のため、再送してください。]",
		LangSpanish:            "[Imagen no disponible: descarga fallida o recurso ausente. Vuelve a enviarla.]",
	},
	MsgFileUnavailable: {
		LangEnglish:            "[File unavailable: download failed or resource missing. Please resend.]",
		LangChinese:            "[文件不可用：下载失败或资源缺失，请重新发送。]",
		LangTraditionalChinese: "[檔案不可用：下載失敗或資源缺失，請重新傳送。]",
		LangJapanese:           "[ファイルを利用できません。ダウンロード失敗またはリソース欠落のため、再送してください。]",
		LangSpanish:            "[Archivo no disponible: descarga fallida o recurso ausente. Vuelve a enviarlo.]",
	},
	MsgVideoUnavailable: {
		LangEnglish:            "[Video unavailable: download failed or resource missing. A cover image is not the video. Please resend.]",
		LangChinese:            "[视频不可用：下载失败或资源缺失，封面不等于视频，请重新发送。]",
		LangTraditionalChinese: "[影片不可用：下載失敗或資源缺失，封面不等於影片，請重新傳送。]",
		LangJapanese:           "[動画を利用できません。ダウンロード失敗またはリソース欠落です。表紙画像は動画ではありません。再送してください。]",
		LangSpanish:            "[Vídeo no disponible: descarga fallida o recurso ausente. La portada no es el vídeo. Vuelve a enviarlo.]",
	},
	MsgStarting: {
		LangEnglish:            "⏳ Processing...",
		LangChinese:            "⏳ 处理中...",
		LangTraditionalChinese: "⏳ 處理中...",
		LangJapanese:           "⏳ 処理中...",
		LangSpanish:            "⏳ Procesando...",
	},
	MsgThinking: {
		LangEnglish: "💭 %s",
		LangChinese: "💭 %s",
	},
	MsgTool: {
		LangEnglish:            "🔧 **Tool #%d: %s**\n---\n%s",
		LangChinese:            "🔧 **工具 #%d: %s**\n---\n%s",
		LangTraditionalChinese: "🔧 **工具 #%d: %s**\n---\n%s",
		LangJapanese:           "🔧 **ツール #%d: %s**\n---\n%s",
		LangSpanish:            "🔧 **Herramienta #%d: %s**\n---\n%s",
	},
	MsgToolResult: {
		LangEnglish:            "📤 **%s**\n---\n%s",
		LangChinese:            "📤 **%s**\n---\n%s",
		LangTraditionalChinese: "📤 **%s**\n---\n%s",
		LangJapanese:           "📤 **%s**\n---\n%s",
		LangSpanish:            "📤 **%s**\n---\n%s",
	},
	MsgToolResultFmtStatus: {
		LangEnglish:            "Status",
		LangChinese:            "状态",
		LangTraditionalChinese: "狀態",
		LangJapanese:           "ステータス",
		LangSpanish:            "Estado",
	},
	MsgToolResultFmtExit: {
		LangEnglish:            "Exit",
		LangChinese:            "退出码",
		LangTraditionalChinese: "結束代碼",
		LangJapanese:           "終了コード",
		LangSpanish:            "Salida",
	},
	MsgToolResultFmtNoOutput: {
		LangEnglish:            "No output",
		LangChinese:            "无输出",
		LangTraditionalChinese: "無輸出",
		LangJapanese:           "出力なし",
		LangSpanish:            "Sin salida",
	},
	MsgToolResultFmtOk: {
		LangEnglish:            "ok",
		LangChinese:            "ok",
		LangTraditionalChinese: "ok",
		LangJapanese:           "ok",
		LangSpanish:            "ok",
	},
	MsgToolResultFmtFailed: {
		LangEnglish:            "failed",
		LangChinese:            "failed",
		LangTraditionalChinese: "failed",
		LangJapanese:           "failed",
		LangSpanish:            "fallido",
	},
	MsgExecutionStopped: {
		LangEnglish:            "⏹ Execution stopped.",
		LangChinese:            "⏹ 执行已停止。",
		LangTraditionalChinese: "⏹ 執行已停止。",
		LangJapanese:           "⏹ 実行を停止しました。",
		LangSpanish:            "⏹ Ejecución detenida.",
	},
	MsgSessionCancelled: {
		LangEnglish:            "Session cancelled. Ready for new instructions.",
		LangChinese:            "会话已取消。可以继续新的对话。",
		LangTraditionalChinese: "會話已取消。可以繼續新的對話。",
		LangJapanese:           "セッションをキャンセルしました。新しい指示を受け付けます。",
		LangSpanish:            "Sesion cancelada. Listo para nuevas instrucciones.",
	},
	MsgNoExecution: {
		LangEnglish:            "No execution in progress.",
		LangChinese:            "没有正在执行的任务。",
		LangTraditionalChinese: "沒有正在執行的任務。",
		LangJapanese:           "実行中のタスクはありません。",
		LangSpanish:            "No hay ejecución en progreso.",
	},
	MsgPreviousProcessing: {
		LangEnglish:            "⏳ Previous request still processing. Use `/ps <message>` to send a P.S. to the running task.",
		LangChinese:            "⏳ 上一个请求仍在处理中。使用 `/ps <消息>` 可向正在执行的任务追加补充信息。",
		LangTraditionalChinese: "⏳ 上一個請求仍在處理中。使用 `/ps <訊息>` 可向正在執行的任務追加補充資訊。",
		LangJapanese:           "⏳ 前のリクエストを処理中です。`/ps <メッセージ>` で実行中のタスクに補足情報を送れます。",
		LangSpanish:            "⏳ La solicitud anterior aún se está procesando. Use `/ps <mensaje>` para enviar un P.S. a la tarea en curso.",
	},
	MsgMessageQueued: {
		LangEnglish:            "📬 Message received — will process after the current task finishes.",
		LangChinese:            "📬 消息已收到，将在当前任务完成后处理。",
		LangTraditionalChinese: "📬 訊息已收到，將在目前任務完成後處理。",
		LangJapanese:           "📬 メッセージを受信しました。現在のタスク完了後に処理します。",
		LangSpanish:            "📬 Mensaje recibido — se procesará después de que termine la tarea actual.",
	},
	MsgQueueFull: {
		LangEnglish:            "📬 Message queue is full (%d pending). Please wait for current tasks to complete.",
		LangChinese:            "📬 消息队列已满（%d 条待处理）。请等待当前任务完成。",
		LangTraditionalChinese: "📬 訊息佇列已滿（%d 則待處理）。請等待目前任務完成。",
		LangJapanese:           "📬 メッセージキューが満杯です（%d 件待ち）。現在のタスク完了をお待ちください。",
		LangSpanish:            "📬 La cola de mensajes está llena (%d pendientes). Espere a que las tareas actuales se completen.",
	},
	MsgNoToolsAllowed: {
		LangEnglish:            "No tools pre-allowed.\nUsage: `/allow <tool_name>`\nExample: `/allow Bash`",
		LangChinese:            "尚未预授权任何工具。\n用法: `/allow <工具名>`\n示例: `/allow Bash`",
		LangTraditionalChinese: "尚未預授權任何工具。\n用法: `/allow <工具名>`\n範例: `/allow Bash`",
		LangJapanese:           "事前許可されたツールはありません。\n使い方: `/allow <ツール名>`\n例: `/allow Bash`",
		LangSpanish:            "No hay herramientas pre-autorizadas.\nUso: `/allow <nombre_herramienta>`\nEjemplo: `/allow Bash`",
	},
	MsgCurrentTools: {
		LangEnglish:            "Pre-allowed tools: %s",
		LangChinese:            "预授权的工具: %s",
		LangTraditionalChinese: "預授權的工具: %s",
		LangJapanese:           "事前許可済みツール: %s",
		LangSpanish:            "Herramientas pre-autorizadas: %s",
	},
	MsgCurrentSession: {
		LangEnglish:            "📌 Current session\nName: %s\nSession ID: %s\nLocal messages: %d",
		LangChinese:            "📌 当前会话\n名称: %s\n会话 ID: %s\n本地消息数: %d",
		LangTraditionalChinese: "📌 目前工作階段\n名稱: %s\n工作階段 ID: %s\n本機訊息數: %d",
		LangJapanese:           "📌 現在のセッション\n名前: %s\nセッション ID: %s\nローカルメッセージ数: %d",
		LangSpanish:            "📌 Sesión actual\nNombre: %s\nID de sesión: %s\nMensajes locales: %d",
	},
	MsgToolAuthNotSupported: {
		LangEnglish:            "This agent does not support tool authorization.",
		LangChinese:            "此代理不支持工具授权。",
		LangTraditionalChinese: "此代理不支援工具授權。",
		LangJapanese:           "このエージェントはツール認可をサポートしていません。",
		LangSpanish:            "Este agente no soporta la autorización de herramientas.",
	},
	MsgToolAllowFailed: {
		LangEnglish:            "Failed to allow tool: %v",
		LangChinese:            "授权工具失败: %v",
		LangTraditionalChinese: "授權工具失敗: %v",
		LangJapanese:           "ツール許可に失敗しました: %v",
		LangSpanish:            "Error al autorizar herramienta: %v",
	},
	MsgToolAllowedNew: {
		LangEnglish:            "✅ Tool `%s` pre-allowed. Takes effect on next session.",
		LangChinese:            "✅ 工具 `%s` 已预授权。将在下次会话生效。",
		LangTraditionalChinese: "✅ 工具 `%s` 已預授權。將在下次會話生效。",
		LangJapanese:           "✅ ツール `%s` を事前許可しました。次のセッションから有効になります。",
		LangSpanish:            "✅ Herramienta `%s` pre-autorizada. Se aplicará en la próxima sesión.",
	},
	MsgError: {
		LangEnglish:            "❌ Error: %v",
		LangChinese:            "❌ 错误: %v",
		LangTraditionalChinese: "❌ 錯誤: %v",
		LangJapanese:           "❌ エラー: %v",
		LangSpanish:            "❌ Error: %v",
	},
	MsgBackgroundAutoDenied: {
		LangEnglish:            "⚠️ Background task requested permission for `%s` but was auto-denied (no active user turn). Send a message or use `/yolo` to approve future requests.",
		LangChinese:            "⚠️ 后台任务请求使用工具 `%s` 的权限，但已自动拒绝（当前无活跃会话）。请发送消息或使用 `/yolo` 授权后续请求。",
		LangTraditionalChinese: "⚠️ 後台任務請求使用工具 `%s` 的權限，但已自動拒絕（目前無活躍會話）。請發送訊息或使用 `/yolo` 授權後續請求。",
		LangJapanese:           "⚠️ バックグラウンドタスクがツール `%s` の権限を要求しましたが、自動的に拒否されました（アクティブなユーザーターンなし）。メッセージを送信するか `/yolo` を使用して今後のリクエストを承認してください。",
		LangSpanish:            "⚠️ Una tarea en segundo plano solicitó permiso para `%s` pero se denegó automáticamente (sin turno de usuario activo). Envía un mensaje o usa `/yolo` para aprobar solicitudes futuras.",
	},
	MsgSessionNotFound: {
		LangEnglish:            "⚠️ Session expired. Use /new to start a fresh conversation.",
		LangChinese:            "⚠️ 会话已过期，请发送 /new 开始新会话",
		LangTraditionalChinese: "⚠️ 會話已過期，請發送 /new 開始新會話",
		LangJapanese:           "⚠️ セッションが期限切れです。/new で新しい会話を開始してください。",
		LangSpanish:            "⚠️ Sesión expirada. Usa /new para iniciar una nueva conversación.",
	},
	MsgFailedToStartAgentSession: {
		LangEnglish:            "❌ Error: failed to start agent session",
		LangChinese:            "❌ 错误: 启动 Agent 会话失败",
		LangTraditionalChinese: "❌ 錯誤: 啟動 Agent 會話失敗",
		LangJapanese:           "❌ エラー: Agentセッションの起動に失敗しました",
		LangSpanish:            "❌ Error: error al iniciar la sesión del agente",
	},
	MsgFailedToDeleteSession: {
		LangEnglish:            "❌ %s: %v",
		LangChinese:            "❌ %s: %v",
		LangTraditionalChinese: "❌ %s: %v",
		LangJapanese:           "❌ %s: %v",
		LangSpanish:            "❌ %s: %v",
	},
	MsgEmptyResponse: {
		LangEnglish:            "(empty response)",
		LangChinese:            "(空响应)",
		LangTraditionalChinese: "(空回應)",
		LangJapanese:           "（空のレスポンス）",
		LangSpanish:            "(respuesta vacía)",
	},
	MsgPermissionPrompt: {
		LangEnglish:            "⚠️ **Permission Request**\n\nAgent wants to use **%s**:\n\n```\n%s\n```\n\nReply **allow** / **deny** / **allow all** (skip all future prompts this session).",
		LangChinese:            "⚠️ **权限请求**\n\nAgent 想要使用 **%s**:\n\n```\n%s\n```\n\n回复 **允许** / **拒绝** / **允许所有**（本次会话不再提醒）。",
		LangTraditionalChinese: "⚠️ **權限請求**\n\nAgent 想要使用 **%s**:\n\n```\n%s\n```\n\n回覆 **允許** / **拒絕** / **允許所有**（本次會話不再提醒）。",
		LangJapanese:           "⚠️ **権限リクエスト**\n\nエージェントが **%s** を使用しようとしています:\n\n```\n%s\n```\n\n**allow** / **deny** / **allow all**（このセッション中は全て自動許可）で返信してください。",
		LangSpanish:            "⚠️ **Solicitud de permiso**\n\nEl agente quiere usar **%s**:\n\n```\n%s\n```\n\nResponda **allow** / **deny** / **allow all** (omitir futuras solicitudes en esta sesión).",
	},
	MsgPermissionAllowed: {
		LangEnglish:            "✅ Allowed, continuing...",
		LangChinese:            "✅ 已允许，继续执行...",
		LangTraditionalChinese: "✅ 已允許，繼續執行...",
		LangJapanese:           "✅ 許可しました。続行中...",
		LangSpanish:            "✅ Permitido, continuando...",
	},
	MsgPermissionApproveAll: {
		LangEnglish:            "✅ All permissions auto-approved for this session.",
		LangChinese:            "✅ 本次会话已开启自动批准，后续权限请求将自动允许。",
		LangTraditionalChinese: "✅ 本次會話已開啟自動批准，後續權限請求將自動允許。",
		LangJapanese:           "✅ このセッションの全ての権限を自動承認に設定しました。",
		LangSpanish:            "✅ Todos los permisos se aprobarán automáticamente en esta sesión.",
	},
	MsgPermissionDenied: {
		LangEnglish:            "❌ Denied. Agent will stop this tool use.",
		LangChinese:            "❌ 已拒绝。Agent 将停止此工具使用。",
		LangTraditionalChinese: "❌ 已拒絕。Agent 將停止此工具使用。",
		LangJapanese:           "❌ 拒否しました。エージェントはこのツールの使用を中止します。",
		LangSpanish:            "❌ Denegado. El agente detendrá el uso de esta herramienta.",
	},
	MsgPermissionHint: {
		LangEnglish:            "⚠️ Waiting for permission response. Reply **allow** / **deny** / **allow all**.",
		LangChinese:            "⚠️ 等待权限响应。请回复 **允许** / **拒绝** / **允许所有**。",
		LangTraditionalChinese: "⚠️ 等待權限回應。請回覆 **允許** / **拒絕** / **允許所有**。",
		LangJapanese:           "⚠️ 権限の応答を待っています。**allow** / **deny** / **allow all** で返信してください。",
		LangSpanish:            "⚠️ Esperando respuesta de permiso. Responda **allow** / **deny** / **allow all**.",
	},
	MsgQuietOn: {
		LangEnglish:            "🔇 Quiet mode ON — thinking and tool progress messages will be hidden.",
		LangChinese:            "🔇 安静模式已开启 — 将不再推送思考和工具调用进度消息。",
		LangTraditionalChinese: "🔇 安靜模式已開啟 — 將不再推送思考和工具調用進度訊息。",
		LangJapanese:           "🔇 静音モード ON — 思考とツール実行の進捗メッセージを非表示にします。",
		LangSpanish:            "🔇 Modo silencioso activado — los mensajes de progreso se ocultarán.",
	},
	MsgQuietOff: {
		LangEnglish:            "🔔 Quiet mode OFF — thinking and tool progress messages will be shown.",
		LangChinese:            "🔔 安静模式已关闭 — 将恢复推送思考和工具调用进度消息。",
		LangTraditionalChinese: "🔔 安靜模式已關閉 — 將恢復推送思考和工具調用進度訊息。",
		LangJapanese:           "🔔 静音モード OFF — 思考とツール実行の進捗メッセージを表示します。",
		LangSpanish:            "🔔 Modo silencioso desactivado — los mensajes de progreso se mostrarán.",
	},
	MsgDisplayModeCompact: {
		LangEnglish:            "📋 Compact mode — thinking/tool hidden, each text segment sent separately.",
		LangChinese:            "📋 紧凑模式 — 隐藏思考和工具消息，每段文本独立发送。",
		LangTraditionalChinese: "📋 緊湊模式 — 隱藏思考和工具訊息，每段文字獨立發送。",
		LangJapanese:           "📋 コンパクトモード — 思考・ツール非表示、テキストは個別に送信。",
		LangSpanish:            "📋 Modo compacto — pensamiento/herramientas ocultos, cada segmento de texto enviado por separado.",
	},
	MsgQuietGlobalOn: {
		LangEnglish:            "🔇 Global quiet mode ON — all sessions will hide thinking and tool progress.",
		LangChinese:            "🔇 全局安静模式已开启 — 所有会话将不再推送思考和工具调用进度消息。",
		LangTraditionalChinese: "🔇 全域安靜模式已開啟 — 所有會話將不再推送思考和工具調用進度訊息。",
		LangJapanese:           "🔇 グローバル静音モード ON — 全セッションで思考とツール進捗を非表示にします。",
		LangSpanish:            "🔇 Modo silencioso global activado — todas las sesiones ocultarán los mensajes de progreso.",
	},
	MsgQuietGlobalOff: {
		LangEnglish:            "🔔 Global quiet mode OFF — all sessions will show thinking and tool progress.",
		LangChinese:            "🔔 全局安静模式已关闭 — 所有会话将恢复推送思考和工具调用进度消息。",
		LangTraditionalChinese: "🔔 全域安靜模式已關閉 — 所有會話將恢復推送思考和工具調用進度訊息。",
		LangJapanese:           "🔔 グローバル静音モード OFF — 全セッションで思考とツール進捗を表示します。",
		LangSpanish:            "🔔 Modo silencioso global desactivado — todas las sesiones mostrarán los mensajes de progreso.",
	},
	MsgModeChanged: {
		LangEnglish:            "🔄 Permission mode switched to **%s**. New sessions will use this mode.",
		LangChinese:            "🔄 权限模式已切换为 **%s**，新会话将使用此模式。",
		LangTraditionalChinese: "🔄 權限模式已切換為 **%s**，新會話將使用此模式。",
		LangJapanese:           "🔄 権限モードを **%s** に切り替えました。新しいセッションで有効になります。",
		LangSpanish:            "🔄 Modo de permisos cambiado a **%s**. Las nuevas sesiones usarán este modo.",
	},
	MsgModeNotSupported: {
		LangEnglish:            "This agent does not support permission mode switching.",
		LangChinese:            "当前 Agent 不支持权限模式切换。",
		LangTraditionalChinese: "當前 Agent 不支援權限模式切換。",
		LangJapanese:           "このエージェントは権限モードの切り替えをサポートしていません。",
		LangSpanish:            "Este agente no soporta el cambio de modo de permisos.",
	},
	MsgProfileUsage: {
		LangEnglish:            "Add a task after the profile, for example: `/fast check this quickly` or `/quality analyze this deeply`.",
		LangChinese:            "请在档位后写出任务，例如：`/fast 快速检查这个问题` 或 `/quality 深入分析这个问题`。",
		LangTraditionalChinese: "請在檔位後寫出任務，例如：`/fast 快速檢查這個問題` 或 `/quality 深入分析這個問題`。",
		LangJapanese:           "プロファイルの後にタスクを入力してください。例: `/fast すばやく確認` または `/quality 詳しく分析`。",
		LangSpanish:            "Añade una tarea después del perfil, por ejemplo: `/fast revisa esto rápido` o `/quality analízalo a fondo`.",
	},
	MsgProfileNotConfigured: {
		LangEnglish:            "Answer profile `%s` is not configured for this project.",
		LangChinese:            "当前项目尚未配置 `%s` 回答档位。",
		LangTraditionalChinese: "目前專案尚未配置 `%s` 回答檔位。",
		LangJapanese:           "このプロジェクトには回答プロファイル `%s` が設定されていません。",
		LangSpanish:            "El perfil de respuesta `%s` no está configurado para este proyecto.",
	},
	MsgProfileNotSupported: {
		LangEnglish:            "The current agent session does not support one-shot answer profiles.",
		LangChinese:            "当前 Agent 会话不支持单条消息回答档位。",
		LangTraditionalChinese: "目前 Agent 會話不支援單則訊息回答檔位。",
		LangJapanese:           "現在のエージェントセッションは単発の回答プロファイルをサポートしていません。",
		LangSpanish:            "La sesión actual del agente no admite perfiles de respuesta de un solo turno.",
	},
	MsgTaskModelNotSupported: {
		LangEnglish:            "The current agent session does not support a task-specific model. The task was not sent.",
		LangChinese:            "当前 Agent 会话不支持任务级模型，任务未发送。",
		LangTraditionalChinese: "目前 Agent 會話不支援任務級模型，任務未傳送。",
		LangJapanese:           "現在のエージェントセッションはタスク単位のモデル指定をサポートしていません。タスクは送信されませんでした。",
		LangSpanish:            "La sesión actual del agente no admite un modelo por tarea. La tarea no se ha enviado.",
	},
	MsgTaskReasoningNotSupported: {
		LangEnglish:            "The current agent session does not support task-specific reasoning effort. The task was not sent.",
		LangChinese:            "当前 Agent 会话不支持任务级推理强度，任务未发送。",
		LangTraditionalChinese: "目前 Agent 會話不支援任務級推理強度，任務未傳送。",
		LangJapanese:           "現在のエージェントセッションはタスク単位の推論強度をサポートしていません。タスクは送信されませんでした。",
		LangSpanish:            "La sesión actual del agente no admite un esfuerzo de razonamiento por tarea. La tarea no se ha enviado.",
	},
	MsgSessionRestarting: {
		LangEnglish:            "🔄 Session process exited, restarting...",
		LangChinese:            "🔄 会话进程已退出，正在重启...",
		LangTraditionalChinese: "🔄 會話進程已退出，正在重啟...",
		LangJapanese:           "🔄 セッションプロセスが終了しました。再起動中...",
		LangSpanish:            "🔄 El proceso de sesión finalizó, reiniciando...",
	},
	MsgSessionNotStarted: {
		LangEnglish:            "(new — not yet started)",
		LangChinese:            "(新会话 — 尚未开始)",
		LangTraditionalChinese: "(新會話 — 尚未開始)",
		LangJapanese:           "(新規 — まだ開始されていません)",
		LangSpanish:            "(nuevo — aún no iniciado)",
	},
	MsgUntitled: {
		LangEnglish:            "(untitled)",
		LangChinese:            "(未命名)",
		LangTraditionalChinese: "(未命名)",
		LangJapanese:           "(無題)",
		LangSpanish:            "(sin título)",
	},
	MsgNewConversationTitle: {
		LangEnglish:            "New conversation",
		LangChinese:            "新会话",
		LangTraditionalChinese: "新會話",
		LangJapanese:           "新しい会話",
		LangSpanish:            "Nueva conversación",
	},
	MsgLangChanged: {
		LangEnglish:            "🌐 Language switched to **%s**.",
		LangChinese:            "🌐 语言已切换为 **%s**。",
		LangTraditionalChinese: "🌐 語言已切換為 **%s**。",
		LangJapanese:           "🌐 言語を **%s** に切り替えました。",
		LangSpanish:            "🌐 Idioma cambiado a **%s**.",
	},
	MsgLangInvalid: {
		LangEnglish:            "Unknown language. Supported: `en`, `zh`, `zh-TW`, `ja`, `es`, `auto`.",
		LangChinese:            "未知语言。支持: `en`, `zh`, `zh-TW`, `ja`, `es`, `auto`。",
		LangTraditionalChinese: "未知語言。支援: `en`, `zh`, `zh-TW`, `ja`, `es`, `auto`。",
		LangJapanese:           "不明な言語です。対応: `en`, `zh`, `zh-TW`, `ja`, `es`, `auto`。",
		LangSpanish:            "Idioma desconocido. Soportados: `en`, `zh`, `zh-TW`, `ja`, `es`, `auto`.",
	},
	MsgLangCurrent: {
		LangEnglish:            "🌐 Current language: **%s**\n\nUsage: /lang <en|zh|zh-TW|ja|es|auto>",
		LangChinese:            "🌐 当前语言: **%s**\n\n用法: /lang <en|zh|zh-TW|ja|es|auto>",
		LangTraditionalChinese: "🌐 當前語言: **%s**\n\n用法: /lang <en|zh|zh-TW|ja|es|auto>",
		LangJapanese:           "🌐 現在の言語: **%s**\n\n使い方: /lang <en|zh|zh-TW|ja|es|auto>",
		LangSpanish:            "🌐 Idioma actual: **%s**\n\nUso: /lang <en|zh|zh-TW|ja|es|auto>",
	},
	MsgUnknownCommand: {
		LangEnglish:            "`%s` is not a codex-on-lark command, forwarding to agent...",
		LangChinese:            "`%s` 不是 codex-on-lark 命令，已转发给 Agent 处理...",
		LangTraditionalChinese: "`%s` 不是 codex-on-lark 命令，已轉發給 Agent 處理...",
		LangJapanese:           "`%s` は codex-on-lark のコマンドではありません。エージェントに転送します...",
		LangSpanish:            "`%s` no es un comando de codex-on-lark, reenviando al agente...",
	},
	MsgWelcome: {
		LangEnglish:            "👋 Hi! I'm codex-on-lark, bridging you to **%s**.\n\nJust send a message to chat with the agent. Type /help to see built-in commands.",
		LangChinese:            "👋 你好！我是 codex-on-lark，已为你连接到 **%s**。\n\n直接发送消息即可与 Agent 对话。输入 /help 查看内置命令。",
		LangTraditionalChinese: "👋 你好！我是 codex-on-lark，已為你連接到 **%s**。\n\n直接發送訊息即可與 Agent 對話。輸入 /help 查看內建命令。",
		LangJapanese:           "👋 こんにちは！codex-on-lark が **%s** に接続しました。\n\nメッセージを送信すればエージェントと会話できます。/help で組み込みコマンド一覧を確認できます。",
		LangSpanish:            "👋 ¡Hola! Soy codex-on-lark, conectándote con **%s**.\n\nEnvía un mensaje para chatear con el agente. Usa /help para ver los comandos integrados.",
	},
	MsgWelcomeCardTitle: {
		LangEnglish:            "👋 Connected to local %s",
		LangChinese:            "👋 已连接到本机 %s",
		LangTraditionalChinese: "👋 已連接到本機 %s",
		LangJapanese:           "👋 ローカルの %s に接続しました",
		LangSpanish:            "👋 Conectado a %s local",
	},
	MsgWelcomeCardTitleGeneric: {
		LangEnglish:            "👋 Ready to chat",
		LangChinese:            "👋 已连接到本机助手",
		LangTraditionalChinese: "👋 已連接到本機助手",
		LangJapanese:           "👋 ローカルアシスタントに接続しました",
		LangSpanish:            "👋 Listo para conversar",
	},
	MsgWelcomeIntro: {
		LangEnglish:            "Just send a message to start a task — no slash command needed first.",
		LangChinese:            "直接发消息就可以布置任务，不需要先输入命令。",
		LangTraditionalChinese: "直接發送訊息就可以布置任務，不需要先輸入命令。",
		LangJapanese:           "そのままメッセージを送るだけでタスクを始められます。先にコマンドを入力する必要はありません。",
		LangSpanish:            "Envía un mensaje directamente para empezar una tarea; no necesitas escribir ningún comando primero.",
	},
	MsgWelcomeProjectLine: {
		LangEnglish:            "• **Project**: %s",
		LangChinese:            "• **当前项目**：%s",
		LangTraditionalChinese: "• **目前專案**：%s",
		LangJapanese:           "• **現在のプロジェクト**: %s",
		LangSpanish:            "• **Proyecto actual**: %s",
	},
	MsgWelcomePermissionLine: {
		LangEnglish:            "• **Permissions**: %s",
		LangChinese:            "• **执行权限**：%s",
		LangTraditionalChinese: "• **執行權限**：%s",
		LangJapanese:           "• **実行権限**: %s",
		LangSpanish:            "• **Permisos de ejecución**: %s",
	},
	MsgWelcomeProjectUnknown: {
		LangEnglish:            "Unknown (not yet resolved)",
		LangChinese:            "未知（暂未确定）",
		LangTraditionalChinese: "未知（暫未確定）",
		LangJapanese:           "不明（未確定）",
		LangSpanish:            "Desconocido (aún sin resolver)",
	},
	MsgWelcomeProjectMulti: {
		LangEnglish:            "Multiple projects share this bot (not pinned to a single project)",
		LangChinese:            "多个项目共用此机器人（未指定单个项目）",
		LangTraditionalChinese: "多個專案共用此機器人（未指定單一專案）",
		LangJapanese:           "複数のプロジェクトがこのボットを共有しています（単一プロジェクトに未固定）",
		LangSpanish:            "Varios proyectos comparten este bot (sin fijar a un solo proyecto)",
	},
	MsgWelcomeProjectMultiWorkspaceUnbound: {
		LangEnglish:            "%s (multi-workspace; not bound yet)",
		LangChinese:            "%s（多工作区模式，暂未绑定仓库）",
		LangTraditionalChinese: "%s（多工作區模式，暫未綁定儲存庫）",
		LangJapanese:           "%s（マルチワークスペース未バインド）",
		LangSpanish:            "%s (modo multiespacio; aún sin vincular)",
	},
	MsgWelcomeProjectMultiWorkspaceBound: {
		LangEnglish:            "%s (workspace bound)",
		LangChinese:            "%s（已绑定工作区）",
		LangTraditionalChinese: "%s（已綁定工作區）",
		LangJapanese:           "%s（ワークスペース連携済み）",
		LangSpanish:            "%s (espacio de trabajo vinculado)",
	},
	MsgWelcomePermissionUnknown: {
		LangEnglish:            "Unknown (to be confirmed)",
		LangChinese:            "未知（待确认）",
		LangTraditionalChinese: "未知（待確認）",
		LangJapanese:           "不明（未確認）",
		LangSpanish:            "Desconocido (por confirmar)",
	},
	MsgWelcomePermissionMulti: {
		LangEnglish:            "Varies by project",
		LangChinese:            "以各项目实际配置为准",
		LangTraditionalChinese: "以各專案實際設定為準",
		LangJapanese:           "プロジェクトごとの設定に従います",
		LangSpanish:            "Depende de cada proyecto",
	},
	MsgWelcomeExamplesHeader: {
		LangEnglish:            "**You can copy and ask directly:**",
		LangChinese:            "**你可以直接这样说：**",
		LangTraditionalChinese: "**你可以直接這樣說：**",
		LangJapanese:           "**そのまま送れる例：**",
		LangSpanish:            "**Puedes copiar y preguntar directamente:**",
	},
	MsgWelcomeExample1: {
		LangEnglish:            "Summarize this project's folder structure and main modules",
		LangChinese:            "帮我总结当前项目的目录结构和主要模块",
		LangTraditionalChinese: "幫我總結目前專案的目錄結構和主要模組",
		LangJapanese:           "このプロジェクトのディレクトリ構成と主なモジュールを要約して",
		LangSpanish:            "Resume la estructura de carpetas y los módulos principales de este proyecto",
	},
	MsgWelcomeExample2: {
		LangEnglish:            "Show the last 5 git commits and summarize recent changes",
		LangChinese:            "查看最近 5 次 git 提交，概括近期改动",
		LangTraditionalChinese: "查看最近 5 次 git 提交，概括近期改動",
		LangJapanese:           "直近5件の git コミットを確認し、最近の変更をまとめて",
		LangSpanish:            "Muestra los últimos 5 commits de git y resume los cambios recientes",
	},
	MsgWelcomeExample3: {
		LangEnglish:            "List open TODOs or explain what a specific file does",
		LangChinese:            "列出待处理的 TODO，或解释某个文件的作用",
		LangTraditionalChinese: "列出待處理的 TODO，或解釋某個檔案的作用",
		LangJapanese:           "未対応の TODO を一覧にするか、指定したファイルの役割を説明して",
		LangSpanish:            "Lista los TODO pendientes o explica qué hace un archivo concreto",
	},
	MsgWelcomeBtnStatus: {
		LangEnglish:            "Project & Status",
		LangChinese:            "项目与状态",
		LangTraditionalChinese: "專案與狀態",
		LangJapanese:           "プロジェクトと状態",
		LangSpanish:            "Proyecto y estado",
	},
	MsgWelcomeBtnHelp: {
		LangEnglish:            "Help",
		LangChinese:            "查看帮助",
		LangTraditionalChinese: "查看說明",
		LangJapanese:           "ヘルプを見る",
		LangSpanish:            "Ver ayuda",
	},
	MsgWelcomeHintStatus: {
		LangEnglish:            "/status (project & permissions)",
		LangChinese:            "/status 查看项目与权限",
		LangTraditionalChinese: "/status 查看專案與權限",
		LangJapanese:           "/status でプロジェクトと権限",
		LangSpanish:            "/status (proyecto y permisos)",
	},
	MsgWelcomeHintHelp: {
		LangEnglish:            "/help (commands)",
		LangChinese:            "/help 查看命令",
		LangTraditionalChinese: "/help 查看命令",
		LangJapanese:           "/help でコマンド一覧",
		LangSpanish:            "/help (comandos)",
	},
	MsgWelcomeHintStart: {
		LangEnglish:            "/start (reopen this guide)",
		LangChinese:            "/start 再看本说明",
		LangTraditionalChinese: "/start 再看本說明",
		LangJapanese:           "/start でこの案内を再表示",
		LangSpanish:            "/start (volver a ver esta guía)",
	},
	MsgWelcomeHintSep: {
		LangEnglish:            " · ",
		LangChinese:            "、",
		LangTraditionalChinese: "、",
		LangJapanese:           "・",
		LangSpanish:            " · ",
	},
	MsgWelcomeFooterFormat: {
		LangEnglish:            "Shortcuts: %s",
		LangChinese:            "随时可发：%s。",
		LangTraditionalChinese: "隨時可發：%s。",
		LangJapanese:           "ショートカット: %s",
		LangSpanish:            "Atajos: %s",
	},
	MsgWelcomeGroupGreeting: {
		LangEnglish:            "👋 Ready in this group. Mention me with a task to get started.",
		LangChinese:            "👋 已在当前群就绪，直接 @ 我即可发起任务。",
		LangTraditionalChinese: "👋 已在目前群組就緒，直接 @ 我即可發起任務。",
		LangJapanese:           "👋 このグループで利用できます。メンションしてタスクを送ってください。",
		LangSpanish:            "👋 Listo en este grupo. Menciónenme con una tarea para empezar.",
	},
	MsgWelcomeGroupGreetingWithHelp: {
		LangEnglish:            "👋 Ready in this group. Mention me with a task, or send /help to view commands.",
		LangChinese:            "👋 已在当前群就绪，直接 @ 我即可发起任务，或发送 /help 查看命令。",
		LangTraditionalChinese: "👋 已在目前群組就緒，直接 @ 我即可發起任務，或發送 /help 查看命令。",
		LangJapanese:           "👋 このグループで利用できます。メンションしてタスクを送るか、/help でコマンド一覧を確認できます。",
		LangSpanish:            "👋 Listo en este grupo. Menciónenme con una tarea o envíen /help para ver los comandos.",
	},
	MsgHelp: {
		LangEnglish: "📖 Available Commands\n\n" +
			"/new [prompt]\n  Start a new session and optionally handle its first prompt\n\n" +
			"/list\n  List agent sessions\n\n" +
			"/search <keyword>\n  Search sessions by name or ID\n\n" +
			"/switch <number>\n  Resume a session by its list number\n\n" +
			"/delete <number>|1,2,3|3-7|1,3-5,8\n  Delete sessions by list number(s)\n\n" +
			"/name [number] <text>\n  Name a session for easy identification\n\n" +
			"/current\n  Show current active session\n\n" +
			"/history [n]\n  Show last n messages (default 10)\n\n" +
			"/provider [list|add|remove|switch|clear]\n  Manage API providers\n\n" +
			"/memory [add|global|global add]\n  View/edit agent memory files\n\n" +
			"/allow <tool>\n  Pre-allow a tool (next session)\n\n" +
			"/model [<name|alias|number>|reset]\n  View/set this chat's model; reset follows the default\n\n/model default [<name|alias|number>]\n  View this bot/project's global default; changes require admin\n\n" +
			"/reasoning [<level>|chat [<level>|reset]] (/effort)\n  View reasoning effort; set default or this chat's effort\n\n" +
			"/speed [default|fast|tier]\n  View/switch saved conversation speed (next turn)\n\n" +
			"/mode [name]\n  View/switch permission mode\n\n" +
			"/lang [en|zh|zh-TW|ja|es|auto]\n  View/switch language\n\n" +
			"/compress\n  Compress conversation context\n\n" +
			"/tts [always|voice_only]\n  View/switch text-to-speech mode\n\n" +
			"/shell [--timeout <sec>] <command>\n  Run a shell command and return the output (! prefix shortcut: !cmd)\n\n" +
			"/show <ref>\n  View a file, directory, or code snippet by reference\n\n" +
			"/dir [path|reset]\n  Show, switch, or reset agent working directory\n\n" +
			"/stop\n  Stop current execution\n\n" +
			"/cron [add|list|exec|del|enable|disable]\n  Manage scheduled tasks\n\n" +
			"/timer [add|list|del|mute|unmute]\n  Manage one-shot timers\n\n" +
			"/heartbeat [status|pause|resume|run|interval]\n  Manage heartbeat\n\n" +
			"/commands [add|del]\n  Manage custom slash commands\n\n" +
			"/alias [add|del]\n  Manage command aliases (e.g. 帮助 → /help)\n\n" +
			"/skills\n  List agent skills (from SKILL.md)\n\n" +
			"/config [get|set|reload] [key] [value]\n  View/update runtime configuration\n\n" +
			"/bind [project|remove]\n  Manage relay binding in group chats\n\n" +
			"/workspace [init]\n  Manage workspace\n\n" +
			"/doctor\n  Run system diagnostics\n\n" +
			"/usage\n  Show account/model quota usage\n\n" +
			"/upgrade\n  Check for updates and self-update\n\n" +
			"/restart\n  Restart codex-on-lark service\n\n" +
			"/status\n  Show system status\n\n" +
			"/version\n  Show codex-on-lark version\n\n" +
			"/whoami\n  Show your User ID (for allow_from / admin_from)\n\n" +
			"/start\n  Show welcome guide, project, and permissions\n\n" +
			"/help\n  Show this help\n\n" +
			"Tip: Commands support prefix matching, e.g. `/pro l` = `/provider list`, `/sw 2` = `/switch 2`.\n\n" +
			"Custom commands: define via `/commands add` or `[[commands]]` in config.toml.\n\n" +
			"Command aliases: use `/alias add <trigger> <command>` or `[[aliases]]` in config.toml.\n\n" +
			"Agent skills: auto-discovered from .codex/skills/<name>/SKILL.md and .agents/skills/<name>/SKILL.md.\n\n" +
			"Permission modes: suggest / auto-edit / full-auto / yolo (use /mode to view or switch)",
		LangChinese: "📖 可用命令\n\n" +
			"/new [问题]\n  创建新会话，并可立即处理首个问题\n\n" +
			"/list\n  列出 Agent 会话列表\n\n" +
			"/search <关键词>\n  搜索会话名称或 ID\n\n" +
			"/switch <序号>\n  按列表序号切换会话\n\n" +
			"/delete <序号>|1,2,3|3-7|1,3-5,8\n  按列表序号批量/单个删除会话\n\n" +
			"/name [序号] <名称>\n  给会话命名，方便识别\n\n" +
			"/current\n  查看当前活跃会话\n\n" +
			"/history [n]\n  查看最近 n 条消息（默认 10）\n\n" +
			"/provider [list|add|remove|switch|clear]\n  管理 API Provider\n\n" +
			"/memory [add|global|global add]\n  查看/编辑 Agent 记忆文件\n\n" +
			"/allow <工具名>\n  预授权工具（下次会话生效）\n\n" +
			"/model [<name|alias|number>|reset]\n  查看/设置本聊天模型；reset 恢复跟随默认\n\n/model default [<name|alias|number>]\n  查看当前机器人/项目的全局默认；修改需要管理员权限\n\n" +
			"/reasoning [<级别>|chat [<级别>|reset]] (/effort)\n  查看推理强度；设置默认值或本聊天强度\n\n" +
			"/speed [default|fast|tier]\n  查看/切换会话速度并保存（后续回合生效）\n\n" +
			"/mode [名称]\n  查看/切换权限模式\n\n" +
			"/lang [en|zh|zh-TW|ja|es|auto]\n  查看/切换语言\n\n" +
			"/compress\n  压缩会话上下文\n\n" +
			"/tts [always|voice_only]\n  查看/切换语音合成模式\n\n" +
			"/shell [--timeout <秒>] <命令>\n  执行 Shell 命令并返回结果（快捷方式：!命令）\n\n" +
			"/show <引用>\n  按引用查看文件、目录或代码片段\n\n" +
			"/dir [路径|reset]\n  查看、切换或重置 Agent 工作目录\n\n" +
			"/stop\n  停止当前执行\n\n" +
			"/cron [add|list|exec|del|enable|disable]\n  管理定时任务\n\n" +
			"/timer [add|list|del|mute|unmute]\n  管理一次性定时器\n\n" +
			"/heartbeat [status|pause|resume|run|interval]\n  管理心跳\n\n" +
			"/commands [add|del]\n  管理自定义命令\n\n" +
			"/alias [add|del]\n  管理命令别名（如 帮助 → /help）\n\n" +
			"/skills\n  列出 Agent Skills（来自 SKILL.md）\n\n" +
			"/config [get|set|reload] [key] [value]\n  查看/修改运行时配置\n\n" +
			"/bind [项目名|remove]\n  管理群聊中继绑定\n\n" +
			"/workspace [init]\n  管理工作区\n\n" +
			"/doctor\n  运行系统诊断\n\n" +
			"/usage\n  查看账号/模型限额使用情况\n\n" +
			"/upgrade\n  检查更新并自动升级\n\n" +
			"/restart\n  重启 codex-on-lark 服务\n\n" +
			"/status\n  查看系统状态\n\n" +
			"/version\n  查看 codex-on-lark 版本\n\n" +
			"/whoami\n  查看你的 User ID（用于 allow_from / admin_from 配置）\n\n" +
			"/start\n  查看欢迎引导、当前项目与执行权限\n\n" +
			"/help\n  显示此帮助\n\n" +
			"提示：命令支持前缀匹配，如 `/pro l` = `/provider list`，`/sw 2` = `/switch 2`。\n\n" +
			"自定义命令：通过 `/commands add` 添加，或在 config.toml 中配置 `[[commands]]`。\n\n" +
			"命令别名：使用 `/alias add <触发词> <命令>` 或在 config.toml 中配置 `[[aliases]]`。\n\n" +
			"Agent Skills：自动发现自 .codex/skills/<name>/SKILL.md 和 .agents/skills/<name>/SKILL.md 等目录。\n\n" +
			"权限模式：suggest / auto-edit / full-auto / yolo（用 /mode 查看或切换）",
		LangTraditionalChinese: "📖 可用命令\n\n" +
			"/new [問題]\n  建立新會話，並可立即處理第一個問題\n\n" +
			"/list\n  列出 Agent 會話列表\n\n" +
			"/search <關鍵詞>\n  搜尋會話名稱或 ID\n\n" +
			"/switch <序號>\n  按列表序號切換會話\n\n" +
			"/delete <序號>|1,2,3|3-7|1,3-5,8\n  按列表序號批量/單筆刪除會話\n\n" +
			"/name [序號] <名稱>\n  為會話命名，方便辨識\n\n" +
			"/current\n  查看當前活躍會話\n\n" +
			"/history [n]\n  查看最近 n 條訊息（預設 10）\n\n" +
			"/provider [list|add|remove|switch|clear]\n  管理 API Provider\n\n" +
			"/memory [add|global|global add]\n  查看/編輯 Agent 記憶檔案\n\n" +
			"/allow <工具名>\n  預授權工具（下次會話生效）\n\n" +
			"/model [<name|alias|number>|reset]\n  查看/設定本聊天模型；reset 恢復跟隨預設\n\n/model default [<name|alias|number>]\n  查看目前機器人/專案的全域預設；修改需要管理員權限\n\n" +
			"/reasoning [<級別>|chat [<級別>|reset]] (/effort)\n  查看推理強度；設定預設值或本聊天強度\n\n" +
			"/speed [default|fast|tier]\n  查看/切換會話速度並儲存（後續回合生效）\n\n" +
			"/mode [名稱]\n  查看/切換權限模式\n\n" +
			"/lang [en|zh|zh-TW|ja|es|auto]\n  查看/切換語言\n\n" +
			"/compress\n  壓縮會話上下文\n\n" +
			"/tts [always|voice_only]\n  查看/切換語音合成模式\n\n" +
			"/shell [--timeout <秒>] <命令>\n  執行 Shell 命令並返回結果（快捷方式：!命令）\n\n" +
			"/dir [路徑|reset]\n  查看、切換或重置 Agent 工作目錄\n\n" +
			"/stop\n  停止當前執行\n\n" +
			"/cron [add|list|exec|del|enable|disable]\n  管理定時任務\n\n" +
			"/timer [add|list|del|mute|unmute]\n  管理一次性定時器\n\n" +
			"/heartbeat [status|pause|resume|run|interval]\n  管理心跳\n\n" +
			"/commands [add|del]\n  管理自訂命令\n\n" +
			"/alias [add|del]\n  管理命令別名（如 幫助 → /help）\n\n" +
			"/skills\n  列出 Agent Skills（來自 SKILL.md）\n\n" +
			"/config [get|set|reload] [key] [value]\n  查看/修改執行階段配置\n\n" +
			"/bind [項目名|remove]\n  管理群聊中繼綁定\n\n" +
			"/workspace [init]\n  管理工作區\n\n" +
			"/doctor\n  執行系統診斷\n\n" +
			"/usage\n  查看帳號/模型限額使用情況\n\n" +
			"/upgrade\n  檢查更新並自動升級\n\n" +
			"/restart\n  重啟 codex-on-lark 服務\n\n" +
			"/status\n  查看系統狀態\n\n" +
			"/version\n  查看 codex-on-lark 版本\n\n" +
			"/whoami\n  查看你的 User ID（用於 allow_from / admin_from 設定）\n\n" +
			"/start\n  查看歡迎引導、目前專案與執行權限\n\n" +
			"/help\n  顯示此說明\n\n" +
			"提示：命令支持前綴匹配，如 `/pro l` = `/provider list`，`/sw 2` = `/switch 2`。\n\n" +
			"自訂命令：透過 `/commands add` 新增，或在 config.toml 中配置 `[[commands]]`。\n\n" +
			"命令別名：使用 `/alias add <觸發詞> <命令>` 或在 config.toml 中配置 `[[aliases]]`。\n\n" +
			"Agent Skills：自動發現自 .codex/skills/<name>/SKILL.md 和 .agents/skills/<name>/SKILL.md 等目錄。\n\n" +
			"權限模式：suggest / auto-edit / full-auto / yolo（用 /mode 查看或切換）",
		LangJapanese: "📖 利用可能なコマンド\n\n" +
			"/new [プロンプト]\n  新しいセッションを開始し、最初のプロンプトを任意で処理\n\n" +
			"/list\n  エージェントセッション一覧\n\n" +
			"/switch <番号>\n  リスト番号でセッションを切り替え\n\n" +
			"/delete <番号>|1,2,3|3-7|1,3-5,8\n  リスト番号でセッションを単体/複数削除\n\n" +
			"/name [番号] <名前>\n  セッションに名前を付ける\n\n" +
			"/current\n  現在のアクティブセッションを表示\n\n" +
			"/history [n]\n  直近 n 件のメッセージを表示（デフォルト 10）\n\n" +
			"/provider [list|add|remove|switch|clear]\n  API プロバイダ管理\n\n" +
			"/memory [add|global|global add]\n  エージェントメモリの表示/編集\n\n" +
			"/allow <ツール名>\n  ツールを事前許可（次のセッションで有効）\n\n" +
			"/model [<name|alias|number>|reset]\n  このチャットのモデルを表示・設定。reset で既定値に戻る\n\n/model default [<name|alias|number>]\n  このボット/プロジェクトの全体の既定値を表示。変更は管理者のみ\n\n" +
			"/reasoning [<レベル>|chat [<レベル>|reset]] (/effort)\n  推論強度を表示し、既定値またはこのチャットの強度を設定\n\n" +
			"/speed [default|fast|tier]\n  会話の速度を表示/保存（次のターンから）\n\n" +
			"/mode [名前]\n  権限モードの表示/切り替え\n\n" +
			"/lang [en|zh|zh-TW|ja|es|auto]\n  言語の表示/切り替え\n\n" +
			"/compress\n  会話コンテキストを圧縮\n\n" +
			"/tts [always|voice_only]\n  音声合成モードの表示/切り替え\n\n" +
			"/shell [--timeout <秒>] <コマンド>\n  シェルコマンドを実行して結果を返す（ショートカット：!コマンド）\n\n" +
			"/dir [パス|reset]\n  エージェントの作業ディレクトリを表示/切り替え/リセット\n\n" +
			"/stop\n  現在の実行を停止\n\n" +
			"/cron [add|list|exec|del|enable|disable]\n  スケジュールタスク管理\n\n" +
			"/timer [add|list|del|mute|unmute]\n  ワンショットタイマー管理\n\n" +
			"/heartbeat [status|pause|resume|run|interval]\n  ハートビート管理\n\n" +
			"/commands [add|del]\n  カスタムコマンド管理\n\n" +
			"/alias [add|del]\n  コマンドエイリアス管理（例: ヘルプ → /help）\n\n" +
			"/skills\n  エージェントスキル一覧（SKILL.md から）\n\n" +
			"/config [get|set|reload] [key] [value]\n  ランタイム設定の表示/変更\n\n" +
			"/bind [プロジェクト|remove]\n  グループチャットのリレー管理\n\n" +
			"/workspace [init]\n  ワークスペース管理\n\n" +
			"/doctor\n  システム診断を実行\n\n" +
			"/usage\n  アカウント/モデル使用量を表示\n\n" +
			"/upgrade\n  アップデートを確認して自動更新\n\n" +
			"/restart\n  codex-on-lark サービスを再起動\n\n" +
			"/status\n  システム状態を表示\n\n" +
			"/version\n  codex-on-lark のバージョンを表示\n\n" +
			"/whoami\n  あなたの User ID を表示（allow_from / admin_from 設定用）\n\n" +
			"/start\n  ウェルカム案内・プロジェクト・実行権限を表示\n\n" +
			"/help\n  このヘルプを表示\n\n" +
			"ヒント：コマンドはプレフィックスマッチに対応しています。例: `/pro l` = `/provider list`、`/sw 2` = `/switch 2`。\n\n" +
			"カスタムコマンド: `/commands add` または config.toml の `[[commands]]` で定義。\n\n" +
			"コマンドエイリアス: `/alias add <トリガー> <コマンド>` または config.toml の `[[aliases]]` で定義。\n\n" +
			"エージェントスキル: .codex/skills/<name>/SKILL.md や .agents/skills/<name>/SKILL.md から自動検出。\n\n" +
			"権限モード: suggest / auto-edit / full-auto / yolo（/mode で確認・切替）",
		LangSpanish: "📖 Comandos disponibles\n\n" +
			"/new [mensaje]\n  Iniciar una sesión y procesar opcionalmente su primer mensaje\n\n" +
			"/list\n  Listar sesiones del agente\n\n" +
			"/switch <número>\n  Reanudar sesión por su número en la lista\n\n" +
			"/delete <número>|1,2,3|3-7|1,3-5,8\n  Eliminar una o varias sesiones por número de lista\n\n" +
			"/name [número] <texto>\n  Nombrar una sesión para fácil identificación\n\n" +
			"/current\n  Mostrar sesión activa actual\n\n" +
			"/history [n]\n  Mostrar últimos n mensajes (por defecto 10)\n\n" +
			"/provider [list|add|remove|switch|clear]\n  Gestionar proveedores API\n\n" +
			"/memory [add|global|global add]\n  Ver/editar archivos de memoria del agente\n\n" +
			"/allow <herramienta>\n  Pre-autorizar herramienta (próxima sesión)\n\n" +
			"/model [<name|alias|number>|reset]\n  Ver/configurar el modelo de este chat; reset vuelve al predeterminado\n\n/model default [<name|alias|number>]\n  Ver el predeterminado global de este bot/proyecto; cambios solo para administradores\n\n" +
			"/reasoning [<nivel>|chat [<nivel>|reset]] (/effort)\n  Ver esfuerzo; ajustar valor predeterminado o de este chat\n\n" +
			"/speed [default|fast|tier]\n  Ver/cambiar velocidad guardada (próximo turno)\n\n" +
			"/mode [nombre]\n  Ver/cambiar modo de permisos\n\n" +
			"/lang [en|zh|zh-TW|ja|es|auto]\n  Ver/cambiar idioma\n\n" +
			"/compress\n  Comprimir contexto de conversación\n\n" +
			"/tts [always|voice_only]\n  Ver/cambiar modo de síntesis de voz\n\n" +
			"/shell [--timeout <seg>] <comando>\n  Ejecutar un comando shell y devolver la salida (atajo: !comando)\n\n" +
			"/dir [ruta|reset]\n  Ver, cambiar o restablecer el directorio de trabajo del agente\n\n" +
			"/stop\n  Detener ejecución actual\n\n" +
			"/cron [add|list|exec|del|enable|disable]\n  Gestionar tareas programadas\n\n" +
			"/timer [add|list|del|mute|unmute]\n  Gestionar temporizadores de uso único\n\n" +
			"/heartbeat [status|pause|resume|run|interval]\n  Gestionar heartbeat\n\n" +
			"/commands [add|del]\n  Gestionar comandos personalizados\n\n" +
			"/alias [add|del]\n  Gestionar alias de comandos (ej. ayuda → /help)\n\n" +
			"/skills\n  Listar skills del agente (desde SKILL.md)\n\n" +
			"/config [get|set|reload] [key] [value]\n  Ver/actualizar configuración en tiempo de ejecución\n\n" +
			"/bind [proyecto|remove]\n  Gestionar retransmisión en chats de grupo\n\n" +
			"/workspace [init]\n  Gestionar workspace\n\n" +
			"/doctor\n  Ejecutar diagnósticos del sistema\n\n" +
			"/usage\n  Mostrar uso de cuota de cuenta/modelo\n\n" +
			"/upgrade\n  Buscar actualizaciones y auto-actualizar\n\n" +
			"/restart\n  Reiniciar el servicio codex-on-lark\n\n" +
			"/status\n  Mostrar estado del sistema\n\n" +
			"/version\n  Mostrar versión de codex-on-lark\n\n" +
			"/whoami\n  Mostrar tu User ID (para allow_from / admin_from)\n\n" +
			"/start\n  Mostrar guía de bienvenida, proyecto y permisos\n\n" +
			"/help\n  Mostrar esta ayuda\n\n" +
			"Consejo: Los comandos admiten coincidencia por prefijo, ej. `/pro l` = `/provider list`, `/sw 2` = `/switch 2`.\n\n" +
			"Comandos personalizados: use `/commands add` o defina `[[commands]]` en config.toml.\n\n" +
			"Alias de comandos: use `/alias add <trigger> <comando>` o `[[aliases]]` en config.toml.\n\n" +
			"Skills del agente: descubiertos de .codex/skills/<name>/SKILL.md y .agents/skills/<name>/SKILL.md.\n\n" +
			"Modos de permisos: suggest / auto-edit / full-auto / yolo (usa /mode para ver o cambiar)",
	},
	MsgHelpTitle: {
		LangEnglish:            "codex-on-lark Help",
		LangChinese:            "codex-on-lark 帮助",
		LangTraditionalChinese: "codex-on-lark 說明",
		LangJapanese:           "codex-on-lark ヘルプ",
		LangSpanish:            "codex-on-lark Ayuda",
	},
	MsgHelpSessionSection: {
		LangEnglish: "**Session Management**\n" +
			"/new [prompt] — Start a session and optionally handle its first prompt\n" +
			"/list — List agent sessions\n" +
			"/search <keyword> — Search sessions\n" +
			"/switch <number> — Resume a session\n" +
			"/delete <number>|1,2,3|3-7|1,3-5,8 — Delete session(s)\n" +
			"/name [number] <text> — Name a session\n" +
			"/current — Show active session\n" +
			"/history [n] — Show last n messages",
		LangChinese: "**会话管理**\n" +
			"/new [问题] — 创建会话并可立即处理首个问题\n" +
			"/list — 列出会话列表\n" +
			"/search <关键词> — 搜索会话\n" +
			"/switch <序号> — 切换会话\n" +
			"/delete <序号>|1,2,3|3-7|1,3-5,8 — 删除会话\n" +
			"/name [序号] <名称> — 命名会话\n" +
			"/current — 查看当前会话\n" +
			"/history [n] — 查看最近 n 条消息",
		LangTraditionalChinese: "**會話管理**\n" +
			"/new [問題] — 建立會話並可立即處理第一個問題\n" +
			"/list — 列出會話列表\n" +
			"/search <關鍵詞> — 搜尋會話\n" +
			"/switch <序號> — 切換會話\n" +
			"/delete <序號>|1,2,3|3-7|1,3-5,8 — 刪除會話\n" +
			"/name [序號] <名稱> — 命名會話\n" +
			"/current — 查看當前會話\n" +
			"/history [n] — 查看最近 n 條訊息",
		LangJapanese: "**セッション管理**\n" +
			"/new [プロンプト] — セッションを開始し最初のプロンプトを任意で処理\n" +
			"/list — セッション一覧\n" +
			"/search <キーワード> — セッション検索\n" +
			"/switch <番号> — セッション切り替え\n" +
			"/delete <番号>|1,2,3|3-7|1,3-5,8 — セッション削除\n" +
			"/name [番号] <名前> — セッションに名前を付ける\n" +
			"/current — 現在のセッションを表示\n" +
			"/history [n] — 直近 n 件のメッセージを表示",
		LangSpanish: "**Gestión de sesiones**\n" +
			"/new [mensaje] — Iniciar sesión y procesar el primer mensaje opcional\n" +
			"/list — Listar sesiones\n" +
			"/search <keyword> — Buscar sesiones\n" +
			"/switch <número> — Reanudar sesión\n" +
			"/delete <número>|1,2,3|3-7|1,3-5,8 — Eliminar sesión(es)\n" +
			"/name [número] <texto> — Nombrar sesión\n" +
			"/current — Mostrar sesión activa\n" +
			"/history [n] — Mostrar últimos n mensajes",
	},
	MsgHelpAgentSection: {
		LangEnglish: "**Agent Configuration**\n" +
			"/model [<name|alias|number>|reset] — View/set this chat's model; reset follows the default\n/model default [<name|alias|number>] — View this bot/project's global default; changes require admin\n" +
			"/mode [name] — View/switch permission mode\n" +
			"/provider [list|add|...] — Manage API providers\n" +
			"/memory [add|global|...] — View/edit memory files\n" +
			"/allow <tool> — Pre-allow a tool\n" +
			"/lang [en|zh|...] — View/switch language",
		LangChinese: "**Agent 配置**\n" +
			"/model [<name|alias|number>|reset] — 查看/设置本聊天模型；reset 恢复跟随默认\n/model default [<name|alias|number>] — 查看当前机器人/项目的全局默认；修改需要管理员权限\n" +
			"/mode [名称] — 查看/切换权限模式\n" +
			"/provider [list|add|...] — 管理 API Provider\n" +
			"/memory [add|global|...] — 查看/编辑记忆文件\n" +
			"/allow <工具名> — 预授权工具\n" +
			"/lang [en|zh|...] — 查看/切换语言",
		LangTraditionalChinese: "**Agent 配置**\n" +
			"/model [<name|alias|number>|reset] — 查看/設定本聊天模型；reset 恢復跟隨預設\n/model default [<name|alias|number>] — 查看目前機器人/專案的全域預設；修改需要管理員權限\n" +
			"/mode [名稱] — 查看/切換權限模式\n" +
			"/provider [list|add|...] — 管理 API Provider\n" +
			"/memory [add|global|...] — 查看/編輯記憶檔案\n" +
			"/allow <工具名> — 預授權工具\n" +
			"/lang [en|zh|...] — 查看/切換語言",
		LangJapanese: "**エージェント設定**\n" +
			"/model [<name|alias|number>|reset] — このチャットのモデルを表示・設定。reset で既定値に戻る\n/model default [<name|alias|number>] — このボット/プロジェクトの全体の既定値を表示。変更は管理者のみ\n" +
			"/mode [名前] — 権限モードの表示/切り替え\n" +
			"/provider [list|add|...] — API プロバイダ管理\n" +
			"/memory [add|global|...] — メモリの表示/編集\n" +
			"/allow <ツール名> — ツールを事前許可\n" +
			"/lang [en|zh|...] — 言語の表示/切り替え",
		LangSpanish: "**Configuración del agente**\n" +
			"/model [<name|alias|number>|reset] — Ver/configurar el modelo de este chat; reset vuelve al predeterminado\n/model default [<name|alias|number>] — Ver el predeterminado global de este bot/proyecto; cambios solo para administradores\n" +
			"/mode [nombre] — Ver/cambiar modo de permisos\n" +
			"/provider [list|add|...] — Gestionar proveedores\n" +
			"/memory [add|global|...] — Ver/editar memoria\n" +
			"/allow <herramienta> — Pre-autorizar herramienta\n" +
			"/lang [en|zh|...] — Ver/cambiar idioma",
	},
	MsgHelpToolsSection: {
		LangEnglish: "**Tools & Automation**\n" +
			"/shell <command> — Run a shell command (! shortcut)\n" +
			"/show <ref> — View file / directory / snippet by reference\n" +
			"/dir [path|reset] — Show, switch, or reset work directory\n" +
			"/cron [add|list|exec|del|...] — Scheduled tasks\n" +
			"/timer [add|list|del|...] — One-shot timers\n" +
			"/commands [add|del] — Custom commands\n" +
			"/alias [add|del] — Command aliases\n" +
			"/skills — List agent skills\n" +
			"/compress — Compress context\n" +
			"/stop — Stop current execution",
		LangChinese: "**工具与自动化**\n" +
			"/shell <命令> — 执行 Shell 命令（!快捷方式）\n" +
			"/show <引用> — 按引用查看文件、目录或代码片段\n" +
			"/dir [路径|reset] — 查看、切换或重置工作目录\n" +
			"/cron [add|list|exec|del|...] — 定时任务\n" +
			"/timer [add|list|del|...] — 一次性定时器\n" +
			"/commands [add|del] — 自定义命令\n" +
			"/alias [add|del] — 命令别名\n" +
			"/skills — 列出 Agent Skills\n" +
			"/compress — 压缩上下文\n" +
			"/stop — 停止当前执行",
		LangTraditionalChinese: "**工具與自動化**\n" +
			"/shell <命令> — 執行 Shell 命令（!快捷方式）\n" +
			"/show <引用> — 按引用查看檔案、目錄或程式碼片段\n" +
			"/dir [路徑|reset] — 查看、切換或重置工作目錄\n" +
			"/cron [add|list|exec|del|...] — 定時任務\n" +
			"/timer [add|list|del|...] — 一次性定時器\n" +
			"/commands [add|del] — 自訂命令\n" +
			"/alias [add|del] — 命令別名\n" +
			"/skills — 列出 Agent Skills\n" +
			"/compress — 壓縮上下文\n" +
			"/stop — 停止當前執行",
		LangJapanese: "**ツール・自動化**\n" +
			"/shell <コマンド> — シェルコマンド実行（!ショートカット）\n" +
			"/show <参照> — ファイル/ディレクトリ/スニペットを参照で表示\n" +
			"/dir [パス|reset] — 作業ディレクトリの表示/切り替え/リセット\n" +
			"/cron [add|list|exec|del|...] — スケジュールタスク\n" +
			"/timer [add|list|del|...] — ワンショットタイマー\n" +
			"/commands [add|del] — カスタムコマンド\n" +
			"/alias [add|del] — コマンドエイリアス\n" +
			"/skills — エージェントスキル一覧\n" +
			"/compress — コンテキスト圧縮\n" +
			"/stop — 現在の実行を停止",
		LangSpanish: "**Herramientas y automatización**\n" +
			"/shell <comando> — Ejecutar comando shell (! atajo)\n" +
			"/show <ref> — Ver archivo/directorio/fragmento por referencia\n" +
			"/dir [ruta|reset] — Ver, cambiar o restablecer directorio de trabajo\n" +
			"/cron [add|list|exec|del|...] — Tareas programadas\n" +
			"/timer [add|list|del|...] — Temporizadores de uso único\n" +
			"/commands [add|del] — Comandos personalizados\n" +
			"/alias [add|del] — Alias de comandos\n" +
			"/skills — Listar skills del agente\n" +
			"/compress — Comprimir contexto\n" +
			"/stop — Detener ejecución actual",
	},
	MsgHelpSystemSection: {
		LangEnglish: "**System**\n" +
			"/config [get|set|reload] — Runtime configuration\n" +
			"/doctor — System diagnostics\n" +
			"/usage — Account/model quota usage\n" +
			"/whoami — Show your User ID\n" +
			"/upgrade — Check for updates\n" +
			"/restart — Restart service\n" +
			"/status — System status\n" +
			"/start — Show welcome guide, project, and permissions\n" +
			"/version — Show version",
		LangChinese: "**系统**\n" +
			"/config [get|set|reload] — 运行时配置\n" +
			"/doctor — 系统诊断\n" +
			"/usage — 账号/模型限额\n" +
			"/whoami — 查看你的 User ID\n" +
			"/upgrade — 检查更新\n" +
			"/restart — 重启服务\n" +
			"/status — 系统状态\n" +
			"/start — 查看欢迎引导、当前项目与执行权限\n" +
			"/version — 查看版本",
		LangTraditionalChinese: "**系統**\n" +
			"/config [get|set|reload] — 執行階段配置\n" +
			"/doctor — 系統診斷\n" +
			"/usage — 帳號/模型限額\n" +
			"/whoami — 查看你的 User ID\n" +
			"/upgrade — 檢查更新\n" +
			"/restart — 重啟服務\n" +
			"/status — 系統狀態\n" +
			"/start — 查看歡迎引導、目前專案與執行權限\n" +
			"/version — 查看版本",
		LangJapanese: "**システム**\n" +
			"/config [get|set|reload] — ランタイム設定\n" +
			"/doctor — システム診断\n" +
			"/usage — アカウント/モデル使用量\n" +
			"/whoami — User ID を表示\n" +
			"/upgrade — アップデート確認\n" +
			"/restart — サービス再起動\n" +
			"/status — システム状態\n" +
			"/start — ウェルカム案内・プロジェクト・実行権限を表示\n" +
			"/version — バージョン表示",
		LangSpanish: "**Sistema**\n" +
			"/config [get|set|reload] — Configuración\n" +
			"/doctor — Diagnósticos del sistema\n" +
			"/usage — Uso de cuota de cuenta/modelo\n" +
			"/whoami — Mostrar tu User ID\n" +
			"/upgrade — Buscar actualizaciones\n" +
			"/restart — Reiniciar servicio\n" +
			"/status — Estado del sistema\n" +
			"/start — Mostrar guía de bienvenida, proyecto y permisos\n" +
			"/version — Mostrar versión",
	},
	MsgHelpTip: {
		LangEnglish:            "Tip: Commands support prefix matching, e.g. /pro l = /provider list",
		LangChinese:            "提示：命令支持前缀匹配，如 /pro l = /provider list",
		LangTraditionalChinese: "提示：命令支持前綴匹配，如 /pro l = /provider list",
		LangJapanese:           "ヒント：コマンドはプレフィックスマッチに対応、例: /pro l = /provider list",
		LangSpanish:            "Consejo: Los comandos admiten coincidencia por prefijo, ej. /pro l = /provider list",
	},
	MsgListTitle: {
		LangEnglish:            "**%s Sessions** (%d)\n\n",
		LangChinese:            "**%s 会话列表** (%d)\n\n",
		LangTraditionalChinese: "**%s 會話列表** (%d)\n\n",
		LangJapanese:           "**%s セッション** (%d)\n\n",
		LangSpanish:            "**Sesiones de %s** (%d)\n\n",
	},
	MsgListTitlePaged: {
		LangEnglish:            "**%s Sessions** (%d) · Page %d/%d\n\n",
		LangChinese:            "**%s 会话列表** (%d) · 第 %d/%d 页\n\n",
		LangTraditionalChinese: "**%s 會話列表** (%d) · 第 %d/%d 頁\n\n",
		LangJapanese:           "**%s セッション** (%d) · %d/%d ページ\n\n",
		LangSpanish:            "**Sesiones de %s** (%d) · Página %d/%d\n\n",
	},
	MsgListEmpty: {
		LangEnglish:            "No sessions found for this project.",
		LangChinese:            "未找到此项目的会话。",
		LangTraditionalChinese: "未找到此項目的會話。",
		LangJapanese:           "このプロジェクトのセッションが見つかりません。",
		LangSpanish:            "No se encontraron sesiones para este proyecto.",
	},
	MsgListMore: {
		LangEnglish:            "\n... and %d more\n",
		LangChinese:            "\n... 还有 %d 条\n",
		LangTraditionalChinese: "\n... 還有 %d 條\n",
		LangJapanese:           "\n... 他 %d 件\n",
		LangSpanish:            "\n... y %d más\n",
	},
	MsgListPageHint: {
		LangEnglish:            "\n\nPage %d/%d \n\n`/list <page>` for more\n",
		LangChinese:            "\n\n第 %d/%d 页 \n\n`/list <页码>` 翻页\n",
		LangTraditionalChinese: "\n\n第 %d/%d 頁 \n\n`/list <頁碼>` 翻頁\n",
		LangJapanese:           "\n\n%d/%d ページ \n\n`/list <ページ>` で移動\n",
		LangSpanish:            "\n\nPágina %d/%d \n\n`/list <página>` para más\n",
	},
	MsgListSwitchHint: {
		LangEnglish:            "\n`/switch <number>` to switch session",
		LangChinese:            "\n`/switch <序号>` 切换会话",
		LangTraditionalChinese: "\n`/switch <序號>` 切換會話",
		LangJapanese:           "\n`/switch <番号>` でセッション切替",
		LangSpanish:            "\n`/switch <número>` para cambiar sesión",
	},
	MsgListError: {
		LangEnglish:            "❌ Failed to list sessions: %v",
		LangChinese:            "❌ 获取会话列表失败: %v",
		LangTraditionalChinese: "❌ 取得會話列表失敗: %v",
		LangJapanese:           "❌ セッション一覧の取得に失敗しました: %v",
		LangSpanish:            "❌ Error al listar sesiones: %v",
	},
	MsgHistoryEmpty: {
		LangEnglish:            "No history in current session.",
		LangChinese:            "当前会话暂无历史消息。",
		LangTraditionalChinese: "當前會話暫無歷史訊息。",
		LangJapanese:           "現在のセッションに履歴がありません。",
		LangSpanish:            "No hay historial en la sesión actual.",
	},
	MsgNameUsage: {
		LangEnglish:            "Usage:\n`/name <text>` — name the current session\n`/name <number> <text>` — name a session by list number",
		LangChinese:            "用法：\n`/name <名称>` — 命名当前会话\n`/name <序号> <名称>` — 按列表序号命名会话",
		LangTraditionalChinese: "用法：\n`/name <名稱>` — 命名當前會話\n`/name <序號> <名稱>` — 按列表序號命名會話",
		LangJapanese:           "使い方：\n`/name <名前>` — 現在のセッションに名前を付ける\n`/name <番号> <名前>` — リスト番号でセッションに名前を付ける",
		LangSpanish:            "Uso:\n`/name <texto>` — nombrar la sesión actual\n`/name <número> <texto>` — nombrar una sesión por número de lista",
	},
	MsgNameSet: {
		LangEnglish:            "✅ Session named: **%s** (%s)",
		LangChinese:            "✅ 会话已命名：**%s** (%s)",
		LangTraditionalChinese: "✅ 會話已命名：**%s** (%s)",
		LangJapanese:           "✅ セッション名設定：**%s** (%s)",
		LangSpanish:            "✅ Sesión nombrada: **%s** (%s)",
	},
	MsgNameNoSession: {
		LangEnglish:            "❌ No active session. Send a message first or switch to a session.",
		LangChinese:            "❌ 没有活跃会话，请先发送消息或切换到一个会话。",
		LangTraditionalChinese: "❌ 沒有活躍會話，請先傳送訊息或切換到一個會話。",
		LangJapanese:           "❌ アクティブなセッションがありません。メッセージを送信するかセッションに切り替えてください。",
		LangSpanish:            "❌ No hay sesión activa. Envía un mensaje primero o cambia a una sesión.",
	},
	MsgProviderNotSupported: {
		LangEnglish:            "This agent does not support provider switching.",
		LangChinese:            "当前 Agent 不支持 Provider 切换。",
		LangTraditionalChinese: "當前 Agent 不支援 Provider 切換。",
		LangJapanese:           "このエージェントはプロバイダの切り替えをサポートしていません。",
		LangSpanish:            "Este agente no soporta el cambio de proveedor.",
	},
	MsgProviderNone: {
		LangEnglish:            "No provider configured. Using agent's default environment.\n\nAdd providers in `config.toml` or via `codex-on-lark provider add`.",
		LangChinese:            "未配置 Provider，使用 Agent 默认环境。\n\n可在 `config.toml` 中添加或使用 `codex-on-lark provider add` 命令。",
		LangTraditionalChinese: "未配置 Provider，使用 Agent 預設環境。\n\n可在 `config.toml` 中新增或使用 `codex-on-lark provider add` 命令。",
		LangJapanese:           "プロバイダが設定されていません。エージェントのデフォルト環境を使用します。\n\n`config.toml` または `codex-on-lark provider add` でプロバイダを追加してください。",
		LangSpanish:            "No hay proveedor configurado. Usando el entorno predeterminado del agente.\n\nAgregue proveedores en `config.toml` o mediante `codex-on-lark provider add`.",
	},
	MsgProviderCurrent: {
		LangEnglish:            "📡 Active provider: **%s**\n\nUse `/provider list` to see all, `/provider switch <name>` to switch.",
		LangChinese:            "📡 当前 Provider: **%s**\n\n使用 `/provider list` 查看全部，`/provider switch <名称>` 切换。",
		LangTraditionalChinese: "📡 當前 Provider: **%s**\n\n使用 `/provider list` 查看全部，`/provider switch <名稱>` 切換。",
		LangJapanese:           "📡 現在のプロバイダ: **%s**\n\n`/provider list` で一覧、`/provider switch <名前>` で切り替え。",
		LangSpanish:            "📡 Proveedor activo: **%s**\n\nUse `/provider list` para ver todos, `/provider switch <nombre>` para cambiar.",
	},
	MsgProviderListTitle: {
		LangEnglish:            "📡 Providers\n\n",
		LangChinese:            "📡 Provider 列表\n\n",
		LangTraditionalChinese: "📡 Provider 列表\n\n",
		LangJapanese:           "📡 プロバイダ一覧\n\n",
		LangSpanish:            "📡 Proveedores\n\n",
	},
	MsgProviderListEmpty: {
		LangEnglish:            "No providers configured.\n\nAdd providers in `config.toml` or via `codex-on-lark provider add`.",
		LangChinese:            "未配置 Provider。\n\n可在 `config.toml` 中添加或使用 `codex-on-lark provider add` 命令。",
		LangTraditionalChinese: "未配置 Provider。\n\n可在 `config.toml` 中新增或使用 `codex-on-lark provider add` 命令。",
		LangJapanese:           "プロバイダが設定されていません。\n\n`config.toml` または `codex-on-lark provider add` で追加してください。",
		LangSpanish:            "No hay proveedores configurados.\n\nAgregue proveedores en `config.toml` o mediante `codex-on-lark provider add`.",
	},
	MsgProviderSwitchHint: {
		LangEnglish:            "`/provider switch <name>` to switch | `/provider clear` to reset",
		LangChinese:            "`/provider switch <名称>` 切换 | `/provider clear` 清除",
		LangTraditionalChinese: "`/provider switch <名稱>` 切換 | `/provider clear` 清除",
		LangJapanese:           "`/provider switch <名前>` で切り替え | `/provider clear` でリセット",
		LangSpanish:            "`/provider switch <nombre>` para cambiar | `/provider clear` para restablecer",
	},
	MsgProviderNotFound: {
		LangEnglish:            "❌ Provider %q not found. Use `/provider list` to see available providers.",
		LangChinese:            "❌ 未找到 Provider %q。使用 `/provider list` 查看可用列表。",
		LangTraditionalChinese: "❌ 未找到 Provider %q。使用 `/provider list` 查看可用列表。",
		LangJapanese:           "❌ プロバイダ %q が見つかりません。`/provider list` で一覧を確認してください。",
		LangSpanish:            "❌ Proveedor %q no encontrado. Use `/provider list` para ver los disponibles.",
	},
	MsgProviderSwitched: {
		LangEnglish:            "✅ Provider switched to **%s**. New sessions will use this provider.",
		LangChinese:            "✅ Provider 已切换为 **%s**，新会话将使用此 Provider。",
		LangTraditionalChinese: "✅ Provider 已切換為 **%s**，新會話將使用此 Provider。",
		LangJapanese:           "✅ プロバイダを **%s** に切り替えました。新しいセッションで使用されます。",
		LangSpanish:            "✅ Proveedor cambiado a **%s**. Las nuevas sesiones usarán este proveedor.",
	},
	MsgProviderCleared: {
		LangEnglish:            "✅ Provider cleared. New sessions will use the default provider.",
		LangChinese:            "✅ Provider 已清除，新会话将使用默认 Provider。",
		LangTraditionalChinese: "✅ Provider 已清除，新會話將使用預設 Provider。",
		LangJapanese:           "✅ プロバイダをクリアしました。新しいセッションではデフォルトのプロバイダが使用されます。",
		LangSpanish:            "✅ Proveedor eliminado. Las nuevas sesiones usarán el proveedor predeterminado.",
	},
	MsgProviderAdded: {
		LangEnglish:            "✅ Provider **%s** added.\n\nUse `/provider switch %s` to activate.",
		LangChinese:            "✅ Provider **%s** 已添加。\n\n使用 `/provider switch %s` 激活。",
		LangTraditionalChinese: "✅ Provider **%s** 已新增。\n\n使用 `/provider switch %s` 啟用。",
		LangJapanese:           "✅ プロバイダ **%s** を追加しました。\n\n`/provider switch %s` で有効化してください。",
		LangSpanish:            "✅ Proveedor **%s** agregado.\n\nUse `/provider switch %s` para activarlo.",
	},
	MsgProviderAddUsage: {
		LangEnglish: "Usage:\n\n" +
			"`/provider add <name> <api_key> [base_url] [model]`\n\n" +
			"Or JSON:\n" +
			"`/provider add {\"name\":\"relay\",\"api_key\":\"sk-xxx\",\"base_url\":\"https://...\",\"model\":\"...\"}`",
		LangChinese: "用法:\n\n" +
			"`/provider add <名称> <api_key> [base_url] [model]`\n\n" +
			"或 JSON:\n" +
			"`/provider add {\"name\":\"relay\",\"api_key\":\"sk-xxx\",\"base_url\":\"https://...\",\"model\":\"...\"}`",
		LangTraditionalChinese: "用法:\n\n" +
			"`/provider add <名稱> <api_key> [base_url] [model]`\n\n" +
			"或 JSON:\n" +
			"`/provider add {\"name\":\"relay\",\"api_key\":\"sk-xxx\",\"base_url\":\"https://...\",\"model\":\"...\"}`",
		LangJapanese: "使い方:\n\n" +
			"`/provider add <名前> <api_key> [base_url] [model]`\n\n" +
			"または JSON:\n" +
			"`/provider add {\"name\":\"relay\",\"api_key\":\"sk-xxx\",\"base_url\":\"https://...\",\"model\":\"...\"}`",
		LangSpanish: "Uso:\n\n" +
			"`/provider add <nombre> <api_key> [base_url] [model]`\n\n" +
			"O JSON:\n" +
			"`/provider add {\"name\":\"relay\",\"api_key\":\"sk-xxx\",\"base_url\":\"https://...\",\"model\":\"...\"}`",
	},
	MsgProviderAddFailed: {
		LangEnglish:            "❌ Failed to add provider: %v",
		LangChinese:            "❌ 添加 Provider 失败: %v",
		LangTraditionalChinese: "❌ 新增 Provider 失敗: %v",
		LangJapanese:           "❌ プロバイダの追加に失敗しました: %v",
		LangSpanish:            "❌ Error al agregar proveedor: %v",
	},
	MsgProviderRemoved: {
		LangEnglish:            "✅ Provider **%s** removed.",
		LangChinese:            "✅ Provider **%s** 已移除。",
		LangTraditionalChinese: "✅ Provider **%s** 已移除。",
		LangJapanese:           "✅ プロバイダ **%s** を削除しました。",
		LangSpanish:            "✅ Proveedor **%s** eliminado.",
	},
	MsgProviderRemoveFailed: {
		LangEnglish:            "❌ Failed to remove provider: %v",
		LangChinese:            "❌ 移除 Provider 失败: %v",
		LangTraditionalChinese: "❌ 移除 Provider 失敗: %v",
		LangJapanese:           "❌ プロバイダの削除に失敗しました: %v",
		LangSpanish:            "❌ Error al eliminar proveedor: %v",
	},
	MsgCardTitleProviderAdd: {
		LangEnglish: "Add Provider", LangChinese: "添加服务商", LangTraditionalChinese: "新增服務商",
		LangJapanese: "プロバイダーを追加", LangSpanish: "Añadir proveedor",
	},
	MsgProviderAddPickHint: {
		LangEnglish:            "Pick a provider below, or choose **Other** to enter manually.\nAfter selecting, send your API key to complete.",
		LangChinese:            "选择一个服务商，或选择 **自定义** 手动填写。\n选择后，请发送你的 API Key 来完成添加。",
		LangTraditionalChinese: "選擇一個服務商，或選擇 **自訂** 手動填寫。\n選擇後，請傳送你的 API Key 來完成新增。",
		LangJapanese:           "プロバイダーを選択するか、**その他** を選んで手動入力してください。\n選択後、API キーを送信して完了します。",
		LangSpanish:            "Elige un proveedor o selecciona **Otro** para ingresar manualmente.\nDespués de seleccionar, envía tu API Key para completar.",
	},
	MsgProviderAddOther: {
		LangEnglish: "Other (manual)", LangChinese: "自定义 (手动)", LangTraditionalChinese: "自訂 (手動)",
		LangJapanese: "その他 (手動)", LangSpanish: "Otro (manual)",
	},
	MsgProviderAddApiKeyPrompt: {
		LangEnglish:            "✅ Selected **%s**.\n\nPlease send your **API Key** for this provider.\nFormat: just the key, e.g. `sk-xxxxxxxx`",
		LangChinese:            "✅ 已选择 **%s**。\n\n请发送你的 **API Key**。\n格式：直接发送密钥即可，如 `sk-xxxxxxxx`",
		LangTraditionalChinese: "✅ 已選擇 **%s**。\n\n請傳送你的 **API Key**。\n格式：直接傳送金鑰即可，如 `sk-xxxxxxxx`",
		LangJapanese:           "✅ **%s** を選択しました。\n\n**API キー** を送信してください。\n形式: キーをそのまま送信（例: `sk-xxxxxxxx`）",
		LangSpanish:            "✅ Seleccionado **%s**.\n\nPor favor envía tu **API Key** para este proveedor.\nFormato: solo la clave, por ejemplo `sk-xxxxxxxx`",
	},
	MsgProviderAddInviteHint: {
		LangEnglish:            "🔑 Don't have a key? Register here: %s",
		LangChinese:            "🔑 还没有 Key？点击注册获取：%s",
		LangTraditionalChinese: "🔑 還沒有 Key？點擊註冊取得：%s",
		LangJapanese:           "🔑 キーをお持ちでない場合はこちらから登録: %s",
		LangSpanish:            "🔑 ¿No tienes una clave? Regístrate aquí: %s",
	},
	MsgProviderLinkGlobal: {
		LangEnglish: "Link existing provider", LangChinese: "关联已有服务商", LangTraditionalChinese: "關聯已有服務商",
		LangJapanese: "既存プロバイダーをリンク", LangSpanish: "Vincular proveedor existente",
	},
	MsgProviderLinked: {
		LangEnglish:            "✅ Provider **%s** linked to this project.",
		LangChinese:            "✅ 已关联服务商 **%s** 到当前项目。",
		LangTraditionalChinese: "✅ 已關聯服務商 **%s** 到目前專案。",
		LangJapanese:           "✅ プロバイダー **%s** をこのプロジェクトにリンクしました。",
		LangSpanish:            "✅ Proveedor **%s** vinculado a este proyecto.",
	},
	MsgVoiceNotEnabled: {
		LangEnglish:            "🎙 Voice messages are not enabled. Please configure `[speech]` in config.toml.",
		LangChinese:            "🎙 语音消息未启用，请在 config.toml 中配置 `[speech]` 部分。",
		LangTraditionalChinese: "🎙 語音訊息未啟用，請在 config.toml 中配置 `[speech]` 部分。",
		LangJapanese:           "🎙 音声メッセージは有効になっていません。config.toml で `[speech]` を設定してください。",
		LangSpanish:            "🎙 Los mensajes de voz no están habilitados. Configure `[speech]` en config.toml.",
	},
	MsgVoiceUsingPlatformRecognition: {
		LangEnglish:            "⚠️ Voice transcription not configured, using %s built-in recognition",
		LangChinese:            "⚠️ 未配置语音转录，使用 %s 内置语音识别",
		LangTraditionalChinese: "⚠️ 未配置語音轉錄，使用 %s 內置語音識別",
		LangJapanese:           "⚠️ 音声転写が設定されていないため、%s の組み込み認識を使用",
		LangSpanish:            "⚠️ Transcripción de voz no configurada, usando reconocimiento integrado de %s",
	},
	MsgVoiceNoFFmpeg: {
		LangEnglish:            "🎙 Voice message requires `ffmpeg` for format conversion. Please install ffmpeg.",
		LangChinese:            "🎙 语音消息需要 `ffmpeg` 进行格式转换，请安装 ffmpeg。",
		LangTraditionalChinese: "🎙 語音訊息需要 `ffmpeg` 進行格式轉換，請安裝 ffmpeg。",
		LangJapanese:           "🎙 音声メッセージのフォーマット変換に `ffmpeg` が必要です。ffmpeg をインストールしてください。",
		LangSpanish:            "🎙 Los mensajes de voz requieren `ffmpeg` para la conversión de formato. Instale ffmpeg.",
	},
	MsgVoiceTranscribing: {
		LangEnglish:            "🎙 Transcribing voice message...",
		LangChinese:            "🎙 正在转录语音消息...",
		LangTraditionalChinese: "🎙 正在轉錄語音訊息...",
		LangJapanese:           "🎙 音声メッセージを文字起こし中...",
		LangSpanish:            "🎙 Transcribiendo mensaje de voz...",
	},
	MsgVoiceTranscribed: {
		LangEnglish:            "🎙 [Voice] %s",
		LangChinese:            "🎙 [语音] %s",
		LangTraditionalChinese: "🎙 [語音] %s",
		LangJapanese:           "🎙 [音声] %s",
		LangSpanish:            "🎙 [Voz] %s",
	},
	MsgVoiceTranscribeFailed: {
		LangEnglish:            "🎙 Voice transcription failed: %v",
		LangChinese:            "🎙 语音转文字失败: %v",
		LangTraditionalChinese: "🎙 語音轉文字失敗: %v",
		LangJapanese:           "🎙 音声の文字起こしに失敗しました: %v",
		LangSpanish:            "🎙 Error en la transcripción de voz: %v",
	},
	MsgVoiceEmpty: {
		LangEnglish:            "🎙 Voice message was empty or could not be recognized.",
		LangChinese:            "🎙 语音消息为空或无法识别。",
		LangTraditionalChinese: "🎙 語音訊息為空或無法識別。",
		LangJapanese:           "🎙 音声メッセージが空か、認識できませんでした。",
		LangSpanish:            "🎙 El mensaje de voz estaba vacío o no se pudo reconocer.",
	},
	MsgTTSNotEnabled: {
		LangEnglish:            "TTS is not enabled. Please configure `[tts]` in config.toml.",
		LangChinese:            "TTS 未启用，请在 config.toml 中配置 `[tts]` 部分。",
		LangTraditionalChinese: "TTS 未啟用，請在 config.toml 中配置 `[tts]` 部分。",
		LangJapanese:           "TTS は有効になっていません。config.toml で `[tts]` を設定してください。",
		LangSpanish:            "TTS no está habilitado. Configure `[tts]` en config.toml.",
	},
	MsgTTSStatus: {
		LangEnglish:            "TTS status: enabled=true, mode=%s, provider=%s",
		LangChinese:            "TTS 状态：enabled=true，mode=%s，provider=%s",
		LangTraditionalChinese: "TTS 狀態：enabled=true，mode=%s，provider=%s",
		LangJapanese:           "TTS 状態: enabled=true, mode=%s, provider=%s",
		LangSpanish:            "Estado TTS: enabled=true, mode=%s, provider=%s",
	},
	MsgTTSSwitched: {
		LangEnglish:            "TTS mode switched to: %s",
		LangChinese:            "TTS 已切换为 %s 模式",
		LangTraditionalChinese: "TTS 已切換為 %s 模式",
		LangJapanese:           "TTS モードを %s に切り替えました",
		LangSpanish:            "Modo TTS cambiado a: %s",
	},
	MsgTTSUsage: {
		LangEnglish:            "Usage: /tts [always|voice_only]",
		LangChinese:            "用法：/tts [always|voice_only]",
		LangTraditionalChinese: "用法：/tts [always|voice_only]",
		LangJapanese:           "使い方: /tts [always|voice_only]",
		LangSpanish:            "Uso: /tts [always|voice_only]",
	},
	MsgHeartbeatNotAvailable: {
		LangEnglish:            "Heartbeat is not configured for this project.",
		LangChinese:            "当前项目未配置心跳。",
		LangTraditionalChinese: "當前項目未配置心跳。",
		LangJapanese:           "このプロジェクトにはハートビートが設定されていません。",
		LangSpanish:            "El heartbeat no está configurado para este proyecto.",
	},
	MsgHeartbeatStatus: {
		LangEnglish: "💓 Heartbeat Status\n\n" +
			"State: %s\n" +
			"Interval: %d min\n" +
			"Only when idle: %s\n" +
			"Silent: %s\n" +
			"Runs: %d\n" +
			"Errors: %d\n" +
			"Skipped (busy): %d\n" +
			"%s",
		LangChinese: "💓 心跳状态\n\n" +
			"状态: %s\n" +
			"间隔: %d 分钟\n" +
			"仅空闲时: %s\n" +
			"静默: %s\n" +
			"执行次数: %d\n" +
			"失败次数: %d\n" +
			"跳过 (忙碌): %d\n" +
			"%s",
		LangTraditionalChinese: "💓 心跳狀態\n\n" +
			"狀態: %s\n" +
			"間隔: %d 分鐘\n" +
			"僅空閒時: %s\n" +
			"靜默: %s\n" +
			"執行次數: %d\n" +
			"失敗次數: %d\n" +
			"跳過 (忙碌): %d\n" +
			"%s",
		LangJapanese: "💓 ハートビート状態\n\n" +
			"状態: %s\n" +
			"間隔: %d 分\n" +
			"アイドル時のみ: %s\n" +
			"サイレント: %s\n" +
			"実行回数: %d\n" +
			"エラー: %d\n" +
			"スキップ (ビジー): %d\n" +
			"%s",
		LangSpanish: "💓 Estado del Heartbeat\n\n" +
			"Estado: %s\n" +
			"Intervalo: %d min\n" +
			"Solo cuando inactivo: %s\n" +
			"Silencioso: %s\n" +
			"Ejecuciones: %d\n" +
			"Errores: %d\n" +
			"Omitidos (ocupado): %d\n" +
			"%s",
	},
	MsgHeartbeatPaused: {
		LangEnglish:            "💓 Heartbeat paused.",
		LangChinese:            "💓 心跳已暂停。",
		LangTraditionalChinese: "💓 心跳已暫停。",
		LangJapanese:           "💓 ハートビートを一時停止しました。",
		LangSpanish:            "💓 Heartbeat pausado.",
	},
	MsgHeartbeatResumed: {
		LangEnglish:            "💓 Heartbeat resumed.",
		LangChinese:            "💓 心跳已恢复。",
		LangTraditionalChinese: "💓 心跳已恢復。",
		LangJapanese:           "💓 ハートビートを再開しました。",
		LangSpanish:            "💓 Heartbeat reanudado.",
	},
	MsgHeartbeatInterval: {
		LangEnglish:            "💓 Heartbeat interval changed to %d minutes.",
		LangChinese:            "💓 心跳间隔已调整为 %d 分钟。",
		LangTraditionalChinese: "💓 心跳間隔已調整為 %d 分鐘。",
		LangJapanese:           "💓 ハートビート間隔を %d 分に変更しました。",
		LangSpanish:            "💓 Intervalo del heartbeat cambiado a %d minutos.",
	},
	MsgHeartbeatTriggered: {
		LangEnglish:            "💓 Heartbeat triggered.",
		LangChinese:            "💓 心跳已触发。",
		LangTraditionalChinese: "💓 心跳已觸發。",
		LangJapanese:           "💓 ハートビートをトリガーしました。",
		LangSpanish:            "💓 Heartbeat activado.",
	},
	MsgHeartbeatUsage: {
		LangEnglish:            "Usage: /heartbeat [status|pause|resume|run|interval <mins>]",
		LangChinese:            "用法: /heartbeat [status|pause|resume|run|interval <分钟>]",
		LangTraditionalChinese: "用法: /heartbeat [status|pause|resume|run|interval <分鐘>]",
		LangJapanese:           "使い方: /heartbeat [status|pause|resume|run|interval <分>]",
		LangSpanish:            "Uso: /heartbeat [status|pause|resume|run|interval <minutos>]",
	},
	MsgHeartbeatInvalidMins: {
		LangEnglish:            "Invalid interval. Please provide a positive number of minutes.",
		LangChinese:            "无效的间隔。请输入正整数的分钟数。",
		LangTraditionalChinese: "無效的間隔。請輸入正整數的分鐘數。",
		LangJapanese:           "無効な間隔です。正の整数を分で指定してください。",
		LangSpanish:            "Intervalo inválido. Proporcione un número positivo de minutos.",
	},
	MsgCronNotAvailable: {
		LangEnglish:            "Cron scheduler is not available.",
		LangChinese:            "定时任务调度器未启用。",
		LangTraditionalChinese: "定時任務調度器未啟用。",
		LangJapanese:           "スケジューラは利用できません。",
		LangSpanish:            "El programador de tareas no está disponible.",
	},
	MsgCronUsage: {
		LangEnglish:            "Usage:\n/cron add <min> <hour> <day> <month> <weekday> <prompt>\n/cron list\n/cron exec <id>\n/cron del <id>\n/cron enable <id> · /cron disable <id>\n/cron mute <id> · /cron unmute <id>\n/cron setup — write codex-on-lark instructions to agent memory file",
		LangChinese:            "用法：\n/cron add <分> <时> <日> <月> <周> <任务描述>\n/cron list\n/cron exec <id> 立即执行\n/cron del <id>\n/cron enable <id> · /cron disable <id>\n/cron mute <id> · /cron unmute <id> 静音/取消静音\n/cron setup — 将 codex-on-lark 指令写入 agent 记忆文件",
		LangTraditionalChinese: "用法：\n/cron add <分> <時> <日> <月> <週> <任務描述>\n/cron list\n/cron exec <id> 立即執行\n/cron del <id>\n/cron enable <id> · /cron disable <id>\n/cron mute <id> · /cron unmute <id> 靜音/取消靜音\n/cron setup — 將 codex-on-lark 指令寫入 agent 記憶檔案",
		LangJapanese:           "使い方:\n/cron add <分> <時> <日> <月> <曜日> <タスク内容>\n/cron list\n/cron exec <id> 今すぐ実行\n/cron del <id>\n/cron enable <id> · /cron disable <id>\n/cron mute <id> · /cron unmute <id> ミュート/解除\n/cron setup — codex-on-lark の指示をエージェントのメモリファイルに書き込む",
		LangSpanish:            "Uso:\n/cron add <min> <hora> <día> <mes> <día_semana> <tarea>\n/cron list\n/cron exec <id>\n/cron del <id>\n/cron enable <id> · /cron disable <id>\n/cron mute <id> · /cron unmute <id>\n/cron setup — escribir las instrucciones de codex-on-lark en el archivo de memoria del agente",
	},
	MsgCronAddUsage: {
		LangEnglish:            "Usage: /cron add <min> <hour> <day> <month> <weekday> <prompt>\nExample: /cron add 0 6 * * * Collect GitHub trending data and send me a summary",
		LangChinese:            "用法：/cron add <分> <时> <日> <月> <周> <任务描述>\n示例：/cron add 0 6 * * * 收集 GitHub Trending 数据整理成简报发给我",
		LangTraditionalChinese: "用法：/cron add <分> <時> <日> <月> <週> <任務描述>\n範例：/cron add 0 6 * * * 收集 GitHub Trending 資料整理成簡報發給我",
		LangJapanese:           "使い方: /cron add <分> <時> <日> <月> <曜日> <タスク内容>\n例: /cron add 0 6 * * * GitHub Trending を収集してまとめを送って",
		LangSpanish:            "Uso: /cron add <min> <hora> <día> <mes> <día_semana> <tarea>\nEjemplo: /cron add 0 6 * * * Recopilar datos de GitHub Trending y enviarme un resumen",
	},
	MsgCronAdded: {
		LangEnglish:            "✅ Cron job created\nID: `%s`\nSchedule: `%s`\nPrompt: %s",
		LangChinese:            "✅ 定时任务已创建\nID: `%s`\n调度: `%s`\n内容: %s",
		LangTraditionalChinese: "✅ 定時任務已建立\nID: `%s`\n調度: `%s`\n內容: %s",
		LangJapanese:           "✅ スケジュールタスクを作成しました\nID: `%s`\nスケジュール: `%s`\n内容: %s",
		LangSpanish:            "✅ Tarea programada creada\nID: `%s`\nProgramación: `%s`\nContenido: %s",
	},
	MsgCronAddedExec: {
		LangEnglish:            "✅ Shell cron job created\nID: `%s`\nSchedule: `%s`\nCommand: `%s`",
		LangChinese:            "✅ Shell 定时任务已创建\nID: `%s`\n调度: `%s`\n命令: `%s`",
		LangTraditionalChinese: "✅ Shell 定時任務已建立\nID: `%s`\n調度: `%s`\n命令: `%s`",
		LangJapanese:           "✅ Shell スケジュールタスクを作成しました\nID: `%s`\nスケジュール: `%s`\nコマンド: `%s`",
		LangSpanish:            "✅ Tarea shell programada creada\nID: `%s`\nProgramación: `%s`\nComando: `%s`",
	},
	MsgCronTargetUnsupported: {
		LangEnglish:            "This session depends on a live connection and cannot receive persistent scheduled delivery. Choose a durable messaging session.",
		LangChinese:            "该会话依赖实时连接，不能接收持久定时投递。请选择可持久主动投递的消息会话。",
		LangTraditionalChinese: "此工作階段依賴即時連線，無法接收持久排程投遞。請選擇可持久主動投遞的訊息工作階段。",
		LangJapanese:           "このセッションはライブ接続に依存するため、永続的なスケジュール配信を受信できません。永続的に配信できるメッセージセッションを選択してください。",
		LangSpanish:            "Esta sesión depende de una conexión activa y no admite entrega programada persistente. Elige una sesión de mensajería con entrega duradera.",
	},
	MsgCronAddExecUsage: {
		LangEnglish:            "Usage: /cron addexec <min> <hour> <day> <month> <weekday> <shell command>\nExample: /cron addexec 0 6 * * * df -h",
		LangChinese:            "用法：/cron addexec <分> <时> <日> <月> <周> <shell 命令>\n示例：/cron addexec 0 6 * * * df -h",
		LangTraditionalChinese: "用法：/cron addexec <分> <時> <日> <月> <週> <shell 命令>\n範例：/cron addexec 0 6 * * * df -h",
		LangJapanese:           "使い方: /cron addexec <分> <時> <日> <月> <曜日> <シェルコマンド>\n例: /cron addexec 0 6 * * * df -h",
		LangSpanish:            "Uso: /cron addexec <min> <hora> <día> <mes> <día_semana> <comando shell>\nEjemplo: /cron addexec 0 6 * * * df -h",
	},
	MsgCronEmpty: {
		LangEnglish:            "No recurring tasks.\n(For one-shot reminders/delays, use /timer)",
		LangChinese:            "暂无周期任务。\n（一次性提醒/延迟任务请用 /timer 查看）",
		LangTraditionalChinese: "暫無週期任務。\n（一次性提醒/延遲任務請用 /timer 查看）",
		LangJapanese:           "繰り返しタスクはありません。\n（ワンショットのリマインダーは /timer をご利用ください）",
		LangSpanish:            "No hay tareas recurrentes.\n(Para recordatorios únicos use /timer)",
	},
	MsgCronListTitle: {
		LangEnglish:            "⏰ Scheduled Tasks (%d)",
		LangChinese:            "⏰ 定时任务 (%d)",
		LangTraditionalChinese: "⏰ 定時任務 (%d)",
		LangJapanese:           "⏰ スケジュールタスク (%d)",
		LangSpanish:            "⏰ Tareas programadas (%d)",
	},
	MsgCronListFooter: {
		LangEnglish:            "`/cron exec <id>` trigger now · `/cron del <id>` remove · `/cron enable/disable <id>` toggle · `/cron mute/unmute <id>` mute",
		LangChinese:            "`/cron exec <id>` 立即触发 · `/cron del <id>` 删除 · `/cron enable/disable <id>` 启停 · `/cron mute/unmute <id>` 静音",
		LangTraditionalChinese: "`/cron exec <id>` 立即觸發 · `/cron del <id>` 刪除 · `/cron enable/disable <id>` 啟停 · `/cron mute/unmute <id>` 靜音",
		LangJapanese:           "`/cron exec <id>` 今すぐ実行 · `/cron del <id>` 削除 · `/cron enable/disable <id>` 切替 · `/cron mute/unmute <id>` ミュート",
		LangSpanish:            "`/cron exec <id>` ejecutar ahora · `/cron del <id>` eliminar · `/cron enable/disable <id>` activar/desactivar · `/cron mute/unmute <id>` silenciar",
	},
	MsgCronExecUsage: {
		LangEnglish:            "Usage: /cron exec <id>",
		LangChinese:            "用法：/cron exec <id>",
		LangTraditionalChinese: "用法：/cron exec <id>",
		LangJapanese:           "使い方: /cron exec <id>",
		LangSpanish:            "Uso: /cron exec <id>",
	},
	MsgCronTriggered: {
		LangEnglish:            "▶️ Cron job `%s` triggered.",
		LangChinese:            "▶️ 定时任务 `%s` 已触发。",
		LangTraditionalChinese: "▶️ 定時任務 `%s` 已觸發。",
		LangJapanese:           "▶️ スケジュールタスク `%s` を実行しました。",
		LangSpanish:            "▶️ Tarea programada `%s` ejecutada.",
	},
	MsgCronProjectUnavailable: {
		LangEnglish:            "❌ This cron job cannot be triggered because its project is no longer available.",
		LangChinese:            "❌ 该定时任务关联的项目已不可用，无法触发。",
		LangTraditionalChinese: "❌ 該定時任務關聯的專案已不可用，無法觸發。",
		LangJapanese:           "❌ このスケジュールタスクは、関連するプロジェクトが利用できないため実行できません。",
		LangSpanish:            "❌ Esta tarea programada no puede ejecutarse porque su proyecto ya no está disponible.",
	},
	MsgCronDelUsage: {
		LangEnglish:            "Usage: /cron del <id>",
		LangChinese:            "用法：/cron del <id>",
		LangTraditionalChinese: "用法：/cron del <id>",
		LangJapanese:           "使い方: /cron del <id>",
		LangSpanish:            "Uso: /cron del <id>",
	},
	MsgCronDeleted: {
		LangEnglish:            "✅ Cron job `%s` deleted.",
		LangChinese:            "✅ 定时任务 `%s` 已删除。",
		LangTraditionalChinese: "✅ 定時任務 `%s` 已刪除。",
		LangJapanese:           "✅ スケジュールタスク `%s` を削除しました。",
		LangSpanish:            "✅ Tarea programada `%s` eliminada.",
	},
	MsgCronNotFound: {
		LangEnglish:            "❌ Cron job `%s` not found.",
		LangChinese:            "❌ 定时任务 `%s` 未找到。",
		LangTraditionalChinese: "❌ 定時任務 `%s` 未找到。",
		LangJapanese:           "❌ スケジュールタスク `%s` が見つかりません。",
		LangSpanish:            "❌ Tarea programada `%s` no encontrada.",
	},
	MsgCronEnabled: {
		LangEnglish:            "✅ Cron job `%s` enabled.",
		LangChinese:            "✅ 定时任务 `%s` 已启用。",
		LangTraditionalChinese: "✅ 定時任務 `%s` 已啟用。",
		LangJapanese:           "✅ スケジュールタスク `%s` を有効にしました。",
		LangSpanish:            "✅ Tarea programada `%s` habilitada.",
	},
	MsgCronDisabled: {
		LangEnglish:            "⏸ Cron job `%s` disabled.",
		LangChinese:            "⏸ 定时任务 `%s` 已暂停。",
		LangTraditionalChinese: "⏸ 定時任務 `%s` 已暫停。",
		LangJapanese:           "⏸ スケジュールタスク `%s` を無効にしました。",
		LangSpanish:            "⏸ Tarea programada `%s` deshabilitada.",
	},
	MsgCronMuted: {
		LangEnglish:            "🔇 Cron job `%s` muted (all messages suppressed).",
		LangChinese:            "🔇 定时任务 `%s` 已静音（所有消息均不发送）。",
		LangTraditionalChinese: "🔇 定時任務 `%s` 已靜音（所有訊息均不發送）。",
		LangJapanese:           "🔇 スケジュールタスク `%s` をミュートしました（全メッセージ抑制）。",
		LangSpanish:            "🔇 Tarea programada `%s` silenciada (todos los mensajes suprimidos).",
	},
	MsgCronUnmuted: {
		LangEnglish:            "🔔 Cron job `%s` unmuted.",
		LangChinese:            "🔔 定时任务 `%s` 已取消静音。",
		LangTraditionalChinese: "🔔 定時任務 `%s` 已取消靜音。",
		LangJapanese:           "🔔 スケジュールタスク `%s` のミュートを解除しました。",
		LangSpanish:            "🔔 Tarea programada `%s` reactivada.",
	},
	MsgCronCardHint: {
		LangEnglish:            "💡 `/cron add` · `/cron exec <id>` · `/cron del <id>` · `/cron enable/disable <id>` · `/cron mute/unmute <id>`",
		LangChinese:            "💡 `/cron add` 添加 · `/cron exec <id>` 触发 · `/cron del <id>` 删除 · `/cron enable/disable <id>` 启停 · `/cron mute/unmute <id>` 静音",
		LangTraditionalChinese: "💡 `/cron add` 新增 · `/cron exec <id>` 觸發 · `/cron del <id>` 刪除 · `/cron enable/disable <id>` 啟停 · `/cron mute/unmute <id>` 靜音",
		LangJapanese:           "💡 `/cron add` 追加 · `/cron exec <id>` 実行 · `/cron del <id>` 削除 · `/cron enable/disable <id>` 切替 · `/cron mute/unmute <id>` ミュート",
		LangSpanish:            "💡 `/cron add` · `/cron exec <id>` · `/cron del <id>` · `/cron enable/disable <id>` · `/cron mute/unmute <id>`",
	},
	MsgCronBtnEnable: {
		LangEnglish:            "Enable",
		LangChinese:            "启用",
		LangTraditionalChinese: "啟用",
		LangJapanese:           "有効",
		LangSpanish:            "Activar",
	},
	MsgCronBtnDisable: {
		LangEnglish:            "Disable",
		LangChinese:            "暂停",
		LangTraditionalChinese: "暫停",
		LangJapanese:           "無効",
		LangSpanish:            "Desactivar",
	},
	MsgCronBtnMute: {
		LangEnglish:            "Mute",
		LangChinese:            "静音",
		LangTraditionalChinese: "靜音",
		LangJapanese:           "ミュート",
		LangSpanish:            "Silenciar",
	},
	MsgCronBtnUnmute: {
		LangEnglish:            "Unmute",
		LangChinese:            "取消静音",
		LangTraditionalChinese: "取消靜音",
		LangJapanese:           "ミュート解除",
		LangSpanish:            "Reactivar",
	},
	MsgCronBtnDelete: {
		LangEnglish:            "Delete",
		LangChinese:            "删除",
		LangTraditionalChinese: "刪除",
		LangJapanese:           "削除",
		LangSpanish:            "Eliminar",
	},
	MsgCronNextShort: {
		LangEnglish:            "Next",
		LangChinese:            "下次",
		LangTraditionalChinese: "下次",
		LangJapanese:           "次回",
		LangSpanish:            "Prox",
	},
	MsgCronLastShort: {
		LangEnglish:            "Last",
		LangChinese:            "上次",
		LangTraditionalChinese: "上次",
		LangJapanese:           "前回",
		LangSpanish:            "Últ",
	},

	// ── Timer (one-shot) ──────────────────────────────────────

	MsgCardTitleTimer: {
		LangEnglish:            "One-Shot Timer",
		LangChinese:            "一次性定时器",
		LangTraditionalChinese: "一次性定時器",
		LangJapanese:           "ワンショットタイマー",
		LangSpanish:            "Temporizador único",
	},
	MsgTimerNotAvailable: {
		LangEnglish:            "Timer scheduler is not available.",
		LangChinese:            "定时器调度器未启用。",
		LangTraditionalChinese: "定時器調度器未啟用。",
		LangJapanese:           "タイマースケジューラは利用できません。",
		LangSpanish:            "El programador de temporizador no está disponible.",
	},
	MsgTimerUsage: {
		LangEnglish:            "Usage:\n/timer add <delay|time> <prompt>\n/timer addexec <delay|time> <command>\n/timer list\n/timer del <id>\n/timer mute <id> · /timer unmute <id>\n\nDelay: 30m, 2h, 1h30m. Or absolute time: 2026-05-16T09:00\nTime without timezone uses system local time.",
		LangChinese:            "用法：\n/timer add <延迟|时间> <任务描述>\n/timer addexec <延迟|时间> <命令>\n/timer list\n/timer del <id>\n/timer mute <id> · /timer unmute <id>\n\n延迟：30m、2h、1h30m。或绝对时间：2026-05-16T09:00\n不带时区的时间按系统本地时区解析。",
		LangTraditionalChinese: "用法：\n/timer add <延遲|時間> <任務描述>\n/timer addexec <延遲|時間> <命令>\n/timer list\n/timer del <id>\n/timer mute <id> · /timer unmute <id>\n\n延遲：30m、2h、1h30m。或絕對時間：2026-05-16T09:00\n不帶時區的時間按系統本地時區解析。",
		LangJapanese:           "使い方:\n/timer add <遅延|時刻> <タスク内容>\n/timer addexec <遅延|時刻> <コマンド>\n/timer list\n/timer del <id>\n/timer mute <id> · /timer unmute <id>\n\n遅延: 30m, 2h, 1h30m。または絶対時刻: 2026-05-16T09:00\nタイムゾーンなしの時刻はシステムのローカルタイムゾーンで解釈されます。",
		LangSpanish:            "Uso:\n/timer add <retraso|hora> <tarea>\n/timer addexec <retraso|hora> <comando>\n/timer list\n/timer del <id>\n/timer mute <id> · /timer unmute <id>\n\nRetraso: 30m, 2h, 1h30m. O hora absoluta: 2026-05-16T09:00\nHora sin zona horaria usa la hora local del sistema.",
	},
	MsgTimerAddUsage: {
		LangEnglish:            "Usage: /timer add <delay|time> <prompt>\nExamples:\n  /timer add 2h Check PR status\n  /timer add 2026-05-16T09:00 Morning standup reminder\nDelay: 30m, 2h, 1h30m. Time: ISO format (2026-05-16T09:00)\nTime without timezone uses system local time.",
		LangChinese:            "用法：/timer add <延迟|时间> <任务描述>\n示例：\n  /timer add 2h 检查PR状态\n  /timer add 2026-05-16T09:00 早会提醒\n延迟：30m、2h、1h30m。时间：ISO格式（2026-05-16T09:00）\n不带时区的时间按系统本地时区解析。",
		LangTraditionalChinese: "用法：/timer add <延遲|時間> <任務描述>\n範例：\n  /timer add 2h 檢查PR狀態\n  /timer add 2026-05-16T09:00 早會提醒\n延遲：30m、2h、1h30m。時間：ISO格式（2026-05-16T09:00）\n不帶時區的時間按系統本地時區解析。",
		LangJapanese:           "使い方: /timer add <遅延|時刻> <タスク内容>\n例:\n  /timer add 2h PRの状態を確認\n  /timer add 2026-05-16T09:00 朝会リマインダー\n遅延: 30m, 2h, 1h30m。時刻: ISO形式（2026-05-16T09:00）\nタイムゾーンなしの時刻はシステムのローカルタイムゾーンで解釈されます。",
		LangSpanish:            "Uso: /timer add <retraso|hora> <tarea>\nEjemplos:\n  /timer add 2h Verificar estado del PR\n  /timer add 2026-05-16T09:00 Recordatorio de reunión\nRetraso: 30m, 2h, 1h30m. Hora: formato ISO (2026-05-16T09:00)\nHora sin zona horaria usa la hora local del sistema.",
	},
	MsgTimerAdded: {
		LangEnglish:            "⏰ Reminder set (one-shot)\nID: `%s`\nFires in: %s\nPrompt: %s\n(use /timer to view, /cron for recurring tasks)",
		LangChinese:            "⏰ 提醒已设定（一次性）\nID: `%s`\n将在 %s 后触发\n内容: %s\n（用 /timer 查看，周期任务请用 /cron）",
		LangTraditionalChinese: "⏰ 提醒已設定（一次性）\nID: `%s`\n將在 %s 後觸發\n內容: %s\n（用 /timer 查看，週期任務請用 /cron）",
		LangJapanese:           "⏰ リマインダーを設定しました（ワンショット）\nID: `%s`\n%s 後に実行\n内容: %s\n（/timer で確認、繰り返しは /cron）",
		LangSpanish:            "⏰ Recordatorio creado (único)\nID: `%s`\nSe ejecuta en: %s\nContenido: %s\n(use /timer para verlos, /cron para tareas recurrentes)",
	},
	MsgTimerAddedExec: {
		LangEnglish:            "⏰ Shell reminder set (one-shot)\nID: `%s`\nFires in: %s\nCommand: `%s`\n(use /timer to view, /cron for recurring tasks)",
		LangChinese:            "⏰ Shell 提醒已设定（一次性）\nID: `%s`\n将在 %s 后触发\n命令: `%s`\n（用 /timer 查看，周期任务请用 /cron）",
		LangTraditionalChinese: "⏰ Shell 提醒已設定（一次性）\nID: `%s`\n將在 %s 後觸發\n命令: `%s`\n（用 /timer 查看，週期任務請用 /cron）",
		LangJapanese:           "⏰ Shell リマインダーを設定しました（ワンショット）\nID: `%s`\n%s 後に実行\nコマンド: `%s`\n（/timer で確認、繰り返しは /cron）",
		LangSpanish:            "⏰ Recordatorio shell creado (único)\nID: `%s`\nSe ejecuta en: %s\nComando: `%s`\n(use /timer para verlos, /cron para tareas recurrentes)",
	},
	MsgTimerAddExecUsage: {
		LangEnglish:            "Usage: /timer addexec <delay> <shell command>\nExample: /timer addexec 30m df -h",
		LangChinese:            "用法：/timer addexec <延迟> <shell 命令>\n示例：/timer addexec 30m df -h",
		LangTraditionalChinese: "用法：/timer addexec <延遲> <shell 命令>\n範例：/timer addexec 30m df -h",
		LangJapanese:           "使い方: /timer addexec <遅延> <シェルコマンド>\n例: /timer addexec 30m df -h",
		LangSpanish:            "Uso: /timer addexec <retraso> <comando shell>\nEjemplo: /timer addexec 30m df -h",
	},
	MsgTimerEmpty: {
		LangEnglish:            "No pending reminders.\n(For recurring tasks, use /cron)",
		LangChinese:            "暂无待执行的提醒。\n（周期任务请用 /cron 查看）",
		LangTraditionalChinese: "暫無待執行的提醒。\n（週期任務請用 /cron 查看）",
		LangJapanese:           "保留中のリマインダーはありません。\n（繰り返しタスクは /cron をご利用ください）",
		LangSpanish:            "No hay recordatorios pendientes.\n(Para tareas recurrentes use /cron)",
	},
	MsgTimerListTitle: {
		LangEnglish:            "⏰ Pending Timers (%d)",
		LangChinese:            "⏰ 待执行定时器 (%d)",
		LangTraditionalChinese: "⏰ 待執行定時器 (%d)",
		LangJapanese:           "⏰ 保留中のタイマー (%d)",
		LangSpanish:            "⏰ Temporizadores pendientes (%d)",
	},
	MsgTimerListFooter: {
		LangEnglish:            "`/timer del <id>` remove · `/timer mute/unmute <id>` mute",
		LangChinese:            "`/timer del <id>` 删除 · `/timer mute/unmute <id>` 静音",
		LangTraditionalChinese: "`/timer del <id>` 刪除 · `/timer mute/unmute <id>` 靜音",
		LangJapanese:           "`/timer del <id>` 削除 · `/timer mute/unmute <id>` ミュート",
		LangSpanish:            "`/timer del <id>` eliminar · `/timer mute/unmute <id>` silenciar",
	},
	MsgTimerDelUsage: {
		LangEnglish:            "Usage: /timer del <id>",
		LangChinese:            "用法：/timer del <id>",
		LangTraditionalChinese: "用法：/timer del <id>",
		LangJapanese:           "使い方: /timer del <id>",
		LangSpanish:            "Uso: /timer del <id>",
	},
	MsgTimerMuteUsage: {
		LangEnglish:            "Usage: /timer mute <id> · /timer unmute <id>",
		LangChinese:            "用法：/timer mute <id> · /timer unmute <id>",
		LangTraditionalChinese: "用法：/timer mute <id> · /timer unmute <id>",
		LangJapanese:           "使い方: /timer mute <id> · /timer unmute <id>",
		LangSpanish:            "Uso: /timer mute <id> · /timer unmute <id>",
	},
	MsgTimerDeleted: {
		LangEnglish:            "✅ Timer `%s` cancelled.",
		LangChinese:            "✅ 定时器 `%s` 已取消。",
		LangTraditionalChinese: "✅ 定時器 `%s` 已取消。",
		LangJapanese:           "✅ タイマー `%s` をキャンセルしました。",
		LangSpanish:            "✅ Temporizador `%s` cancelado.",
	},
	MsgTimerNotFound: {
		LangEnglish:            "❌ Timer `%s` not found.",
		LangChinese:            "❌ 定时器 `%s` 未找到。",
		LangTraditionalChinese: "❌ 定時器 `%s` 未找到。",
		LangJapanese:           "❌ タイマー `%s` が見つかりません。",
		LangSpanish:            "❌ Temporizador `%s` no encontrado.",
	},
	MsgTimerMuted: {
		LangEnglish:            "🔇 Timer `%s` muted.",
		LangChinese:            "🔇 定时器 `%s` 已静音。",
		LangTraditionalChinese: "🔇 定時器 `%s` 已靜音。",
		LangJapanese:           "🔇 タイマー `%s` をミュートしました。",
		LangSpanish:            "🔇 Temporizador `%s` silenciado.",
	},
	MsgTimerUnmuted: {
		LangEnglish:            "🔔 Timer `%s` unmuted.",
		LangChinese:            "🔔 定时器 `%s` 已取消静音。",
		LangTraditionalChinese: "🔔 定時器 `%s` 已取消靜音。",
		LangJapanese:           "🔔 タイマー `%s` のミュートを解除しました。",
		LangSpanish:            "🔔 Temporizador `%s` reactivado.",
	},
	MsgTimerCardHint: {
		LangEnglish:            "💡 `/timer add <delay> <prompt>` · `/timer del <id>` · `/timer mute/unmute <id>`",
		LangChinese:            "💡 `/timer add <延迟> <内容>` 添加 · `/timer del <id>` 删除 · `/timer mute/unmute <id>` 静音",
		LangTraditionalChinese: "💡 `/timer add <延遲> <內容>` 新增 · `/timer del <id>` 刪除 · `/timer mute/unmute <id>` 靜音",
		LangJapanese:           "💡 `/timer add <遅延> <内容>` 追加 · `/timer del <id>` 削除 · `/timer mute/unmute <id>` ミュート",
		LangSpanish:            "💡 `/timer add <retraso> <tarea>` · `/timer del <id>` · `/timer mute/unmute <id>`",
	},
	MsgTimerBtnMute: {
		LangEnglish:            "Mute",
		LangChinese:            "静音",
		LangTraditionalChinese: "靜音",
		LangJapanese:           "ミュート",
		LangSpanish:            "Silenciar",
	},
	MsgTimerBtnUnmute: {
		LangEnglish:            "Unmute",
		LangChinese:            "取消静音",
		LangTraditionalChinese: "取消靜音",
		LangJapanese:           "ミュート解除",
		LangSpanish:            "Reactivar",
	},
	MsgTimerBtnDelete: {
		LangEnglish:            "Cancel Timer",
		LangChinese:            "取消定时器",
		LangTraditionalChinese: "取消定時器",
		LangJapanese:           "タイマーをキャンセル",
		LangSpanish:            "Cancelar temporizador",
	},
	MsgTimerIDLabel: {
		LangEnglish: "ID: %s\n", LangChinese: "ID：%s\n", LangTraditionalChinese: "ID：%s\n",
		LangJapanese: "ID: %s\n", LangSpanish: "ID: %s\n",
	},
	MsgTimerScheduledLabel: {
		LangEnglish:            "Scheduled: %s (%s remaining)\n",
		LangChinese:            "计划: %s（剩余 %s）\n",
		LangTraditionalChinese: "計劃: %s（剩餘 %s）\n",
		LangJapanese:           "予定: %s（残り %s）\n",
		LangSpanish:            "Programado: %s (%s restante)\n",
	},
	MsgTimerFailedSuffix: {
		LangEnglish: " (failed: %s)", LangChinese: "（失败：%s）", LangTraditionalChinese: "（失敗：%s）",
		LangJapanese: "（失敗: %s）", LangSpanish: " (falló: %s)",
	},

	MsgStatusTitle: {
		LangEnglish: "codex-on-lark Status\n\n" +
			"Project: %s\n" +
			"Agent: %s\n" +
			"Work Dir: %s\n" +
			"Platforms: %s\n" +
			"Uptime: %s\n" +
			"Language: %s\n" +
			"%s" + "%s" + "%s" + "%s" + "%s" + "%s",
		LangChinese: "codex-on-lark 状态\n\n" +
			"项目: %s\n" +
			"Agent: %s\n" +
			"工作目录: %s\n" +
			"平台: %s\n" +
			"运行时间: %s\n" +
			"语言: %s\n" +
			"%s" + "%s" + "%s" + "%s" + "%s" + "%s",
		LangTraditionalChinese: "codex-on-lark 狀態\n\n" +
			"項目: %s\n" +
			"Agent: %s\n" +
			"工作目錄: %s\n" +
			"平台: %s\n" +
			"運行時間: %s\n" +
			"語言: %s\n" +
			"%s" + "%s" + "%s" + "%s" + "%s" + "%s",
		LangJapanese: "codex-on-lark ステータス\n\n" +
			"プロジェクト: %s\n" +
			"エージェント: %s\n" +
			"作業ディレクトリ: %s\n" +
			"プラットフォーム: %s\n" +
			"稼働時間: %s\n" +
			"言語: %s\n" +
			"%s" + "%s" + "%s" + "%s" + "%s" + "%s",
		LangSpanish: "Estado de codex-on-lark\n\n" +
			"Proyecto: %s\n" +
			"Agente: %s\n" +
			"Directorio: %s\n" +
			"Plataformas: %s\n" +
			"Tiempo activo: %s\n" +
			"Idioma: %s\n" +
			"%s" + "%s" + "%s" + "%s" + "%s" + "%s",
	},
	MsgReplyFooterRemaining: {
		LangEnglish:            "%d%% left",
		LangChinese:            "剩余 %d%%",
		LangTraditionalChinese: "剩餘 %d%%",
		LangJapanese:           "残り %d%%",
		LangSpanish:            "%d%% restante",
	},
	MsgReplyFooterElapsedLessThanSecond: {
		LangEnglish:            "<1s",
		LangChinese:            "<1秒",
		LangTraditionalChinese: "<1秒",
		LangJapanese:           "<1秒",
		LangSpanish:            "<1 s",
	},
	MsgReplyFooterElapsedSeconds: {
		LangEnglish:            "%.1fs",
		LangChinese:            "%.1f秒",
		LangTraditionalChinese: "%.1f秒",
		LangJapanese:           "%.1f秒",
		LangSpanish:            "%.1f s",
	},
	MsgReplyFooterElapsedMinutes: {
		LangEnglish:            "%dm %02ds",
		LangChinese:            "%d分 %02d秒",
		LangTraditionalChinese: "%d分 %02d秒",
		LangJapanese:           "%d分 %02d秒",
		LangSpanish:            "%d min %02d s",
	},
	MsgReplyFooterElapsedHours: {
		LangEnglish:            "%dh %02dm",
		LangChinese:            "%d小时 %02d分",
		LangTraditionalChinese: "%d小時 %02d分",
		LangJapanese:           "%d時間 %02d分",
		LangSpanish:            "%d h %02d min",
	},
	MsgModelCurrent: {
		LangEnglish:            "Current model: %s",
		LangChinese:            "当前模型: %s",
		LangTraditionalChinese: "當前模型: %s",
		LangJapanese:           "現在のモデル: %s",
		LangSpanish:            "Modelo actual: %s",
	},
	MsgModelChangeFailed: {
		LangEnglish:            "❌ Failed to change model: %v",
		LangChinese:            "❌ 切换模型失败: %v",
		LangTraditionalChinese: "❌ 切換模型失敗: %v",
		LangJapanese:           "❌ モデルの切り替えに失敗しました: %v",
		LangSpanish:            "❌ Error al cambiar el modelo: %v",
	},
	MsgModelNotSupported: {
		LangEnglish:            "This agent does not support model switching.",
		LangChinese:            "当前 Agent 不支持模型切换。",
		LangTraditionalChinese: "當前 Agent 不支援模型切換。",
		LangJapanese:           "このエージェントはモデルの切り替えをサポートしていません。",
		LangSpanish:            "Este agente no soporta el cambio de modelo.",
	},
	MsgModelChatOnly: {
		LangEnglish:            "Setting a model for this chat requires verified private or group chat identity. Send `/model` in this chat first.",
		LangChinese:            "设置本聊天模型需要已验证的私聊或群聊身份。请先在本聊天发送 `/model`。",
		LangTraditionalChinese: "設定本聊天模型需要已驗證的私人聊天或群組身分。請先在本聊天傳送 `/model`。",
		LangJapanese:           "このチャットのモデル設定には、個別チャットまたはグループチャットの確認済み識別情報が必要です。まずこのチャットで `/model` を送信してください。",
		LangSpanish:            "Para fijar el modelo de este chat se necesita la identidad verificada del chat privado o de grupo. Envía primero `/model` en este chat.",
	},
	MsgModelChatStorageUnavailable: {
		LangEnglish:            "Persistent storage for this chat's model is unavailable. The setting was not changed.",
		LangChinese:            "本聊天模型的持久化存储不可用，设置未改变。",
		LangTraditionalChinese: "本聊天模型的持久化儲存無法使用，設定未變更。",
		LangJapanese:           "このチャットのモデルの永続ストレージを利用できないため、設定は変更されませんでした。",
		LangSpanish:            "El almacenamiento persistente del modelo de este chat no está disponible. No se cambió el ajuste.",
	},
	MsgChatModelBindingsDisabled: {
		LangEnglish:            "Chat model and reasoning bindings are disabled for this project. This chat follows the project defaults.",
		LangChinese:            "本项目已关闭聊天模型和推理强度绑定。当前聊天跟随项目默认设置。",
		LangTraditionalChinese: "本專案已關閉聊天模型和推理強度綁定。目前聊天跟隨專案預設設定。",
		LangJapanese:           "このプロジェクトではチャットごとのモデルと推論強度の設定が無効です。このチャットはプロジェクトの既定値を使います。",
		LangSpanish:            "Las asignaciones de modelo y razonamiento por chat están desactivadas en este proyecto. Este chat usa los valores predeterminados del proyecto.",
	},
	MsgModelChatUnsupported: {
		LangEnglish:            "A fixed model for this chat requires per-turn model support from the current backend. This backend does not support it; no fallback model will be used.",
		LangChinese:            "固定本聊天模型需要当前后端支持逐回合指定模型（per-turn model）。当前后端不支持，不会回退到其他模型。",
		LangTraditionalChinese: "固定本聊天模型需要目前後端支援逐回合指定模型（per-turn model）。目前後端不支援，不會退回其他模型。",
		LangJapanese:           "このチャットのモデル固定には現在のバックエンドのターンごとのモデル指定機能が必要です。このバックエンドは非対応のため、別のモデルへのフォールバックは行いません。",
		LangSpanish:            "Fijar el modelo de este chat requiere que el backend actual admita modelos por turno. Este backend no los admite; no se usará otro modelo como alternativa.",
	},
	MsgModelChatProviderChanged: {
		LangEnglish:            "The current backend/provider does not match this chat's saved binding. Set `/model <name>` again or run `/model reset`; no automatic fallback will be used.",
		LangChinese:            "当前后端/Provider 与本聊天保存的绑定不符。请重新执行 `/model <name>` 设置，或执行 `/model reset`；不会静默回退。",
		LangTraditionalChinese: "目前後端/Provider 與本聊天儲存的綁定不符。請重新執行 `/model <name>` 設定，或執行 `/model reset`；不會默默退回預設模型。",
		LangJapanese:           "現在のバックエンド/Provider はこのチャットの保存済み設定と一致しません。`/model <name>` で設定し直すか、`/model reset` を実行してください。自動フォールバックは行いません。",
		LangSpanish:            "El backend/Provider actual no coincide con la selección guardada de este chat. Configura de nuevo `/model <name>` o ejecuta `/model reset`; no habrá una sustitución automática.",
	},
	MsgModelChatSessionProviderChanged: {
		LangEnglish:            "This conversation is still connected to a different Provider. Reconnect it with `/provider switch <name>` or start `/new`, then retry. This chat's binding was not changed.",
		LangChinese:            "本对话仍连接着另一个 Provider。请在本对话通过 `/provider switch <name>` 重新连接，或使用 `/new`，然后重试。本聊天绑定未改变。",
		LangTraditionalChinese: "本對話仍連接另一個 Provider。請在本對話透過 `/provider switch <name>` 重新連接，或使用 `/new`，然後重試。本聊天綁定未變更。",
		LangJapanese:           "この会話は別の Provider に接続したままです。`/provider switch <name>` で再接続するか `/new` を開始して再試行してください。このチャットの設定は変更されていません。",
		LangSpanish:            "Esta conversación sigue conectada a otro Provider. Reconéctala con `/provider switch <name>` o inicia `/new` y vuelve a intentarlo. La selección de este chat no cambió.",
	},
	MsgModelChatUnknown: {
		LangEnglish:            "`%s` is not selectable from the current model list. Send `/model` to view the available model choices for this chat.",
		LangChinese:            "`%s` 不在当前模型列表的可选项中。请发送 `/model` 查看本聊天可选模型。",
		LangTraditionalChinese: "`%s` 不在目前模型清單的可選項目中。請傳送 `/model` 查看本聊天可選模型。",
		LangJapanese:           "`%s` は現在のモデル一覧から選択できません。`/model` でこのチャットに設定できるモデルを確認してください。",
		LangSpanish:            "`%s` no se puede seleccionar en la lista actual de modelos. Envía `/model` para ver los modelos disponibles para este chat.",
	},
	MsgModelChatUsage: {
		LangEnglish:            "Usage: `/model [<name|alias|number>|reset]` for this chat.",
		LangChinese:            "用法：`/model [<name|alias|number>|reset]` 查看或设置本聊天模型。",
		LangTraditionalChinese: "用法：`/model [<name|alias|number>|reset]` 查看或設定本聊天模型。",
		LangJapanese:           "使い方: `/model [<name|alias|number>|reset]` でこのチャットのモデルを表示・設定します。",
		LangSpanish:            "Uso: `/model [<name|alias|number>|reset]` para consultar o configurar el modelo de este chat.",
	},
	MsgModelChatReset: {
		LangEnglish:            "This chat now follows the default model. Applies from the next request; this chat's reasoning effort is unchanged.",
		LangChinese:            "本聊天已恢复跟随默认模型，从下次请求生效；本聊天推理强度保持原设置。",
		LangTraditionalChinese: "本聊天已恢復跟隨預設模型，從下次請求生效；本聊天推理強度保持原設定。",
		LangJapanese:           "このチャットは既定モデルに従う設定に戻りました。次のリクエストから適用され、推論強度は変更されません。",
		LangSpanish:            "Este chat vuelve al modelo predeterminado desde la próxima solicitud. Su esfuerzo de razonamiento no cambia.",
	},
	MsgModelChatChanged: {
		LangEnglish:            "Model for this chat set to `%s`. Applies to the next new request without interrupting the current reply.",
		LangChinese:            "本聊天模型已固定为 `%s`。从下次新请求生效，不打断当前回复。",
		LangTraditionalChinese: "本聊天模型已固定為 `%s`。從下次新請求生效，不中斷目前回覆。",
		LangJapanese:           "このチャットのモデルを `%s` に固定しました。現在の応答を中断せず、次の新しいリクエストから適用されます。",
		LangSpanish:            "Modelo de este chat fijado en `%s`. Se aplicará a la próxima solicitud nueva sin interrumpir la respuesta actual.",
	},
	MsgModelChatCurrent: {
		LangEnglish:            "Current model: `%s` · fixed for this chat.",
		LangChinese:            "当前使用：`%s` · 本聊天固定。",
		LangTraditionalChinese: "目前使用：`%s` · 本聊天固定。",
		LangJapanese:           "現在のモデル: `%s` · このチャットに固定。",
		LangSpanish:            "Modelo actual: `%s` · fijo para este chat.",
	},
	MsgModelChatDefault: {
		LangEnglish:            "Current model: `%s` · following the default.",
		LangChinese:            "当前使用：`%s` · 跟随默认。",
		LangTraditionalChinese: "目前使用：`%s` · 跟隨預設。",
		LangJapanese:           "現在のモデル: `%s` · 既定値に従っています。",
		LangSpanish:            "Modelo actual: `%s` · sigue el predeterminado.",
	},
	MsgModelChatResetButton: {
		LangEnglish:            "Follow default",
		LangChinese:            "跟随默认",
		LangTraditionalChinese: "跟隨預設",
		LangJapanese:           "既定値に従う",
		LangSpanish:            "Usar predeterminado",
	},
	MsgModelChatSelect: {
		LangEnglish:            "Set this chat's model",
		LangChinese:            "设置本聊天模型",
		LangTraditionalChinese: "設定本聊天模型",
		LangJapanese:           "このチャットのモデルを設定",
		LangSpanish:            "Configurar modelo de este chat",
	},
	MsgModelScopeProject: {
		LangEnglish:            "Global default: applies to chats without a fixed model in this bot/project only; other bots are unaffected.",
		LangChinese:            "全局默认：仅影响当前机器人/项目中未固定模型的聊天，不影响其他机器人。",
		LangTraditionalChinese: "全域預設：僅影響目前機器人/專案中未固定模型的聊天，不影響其他機器人。",
		LangJapanese:           "全体の既定値: このボット/プロジェクトでモデルを固定していないチャットだけに適用されます。他のボットには影響しません。",
		LangSpanish:            "Predeterminado global: solo se aplica a los chats sin modelo fijo de este bot/proyecto; no afecta a otros bots.",
	},
	MsgModelDefaultUsage: {
		LangEnglish:            "Usage: `/model default [<name|alias|number>]`. Members can view; changes require admin. Applies only to chats without a fixed model in this bot/project.",
		LangChinese:            "用法：`/model default [<name|alias|number>]`。成员可查看，修改需要管理员权限；仅影响当前机器人/项目中未固定模型的聊天。",
		LangTraditionalChinese: "用法：`/model default [<name|alias|number>]`。成員可查看，修改需要管理員權限；僅影響目前機器人/專案中未固定模型的聊天。",
		LangJapanese:           "使い方: `/model default [<name|alias|number>]`。メンバーは表示でき、変更には管理者権限が必要です。このボット/プロジェクトでモデルを固定していないチャットだけに適用されます。",
		LangSpanish:            "Uso: `/model default [<name|alias|number>]`. Los miembros pueden consultar; cambiarlo requiere permisos de administrador. Solo afecta a los chats sin modelo fijo de este bot/proyecto.",
	},
	MsgModelDefaultButton: {
		LangEnglish:            "Global default",
		LangChinese:            "全局默认",
		LangTraditionalChinese: "全域預設",
		LangJapanese:           "全体の既定モデル",
		LangSpanish:            "Predeterminado global",
	},
	MsgModelDefaultTitle: {
		LangEnglish:            "Global default · this bot/project",
		LangChinese:            "全局默认 · 当前机器人/项目",
		LangTraditionalChinese: "全域預設 · 目前機器人/專案",
		LangJapanese:           "全体の既定モデル · このボット/プロジェクト",
		LangSpanish:            "Predeterminado global · este bot/proyecto",
	},
	MsgModelDefaultChanged: {
		LangEnglish:            "Global default for this bot/project set to `%s`. Chats with a fixed model keep their selection; other bots are unaffected.",
		LangChinese:            "当前机器人/项目的全局默认模型已设为 `%s`。已固定模型的聊天保持原选择，其他机器人不受影响。",
		LangTraditionalChinese: "目前機器人/專案的全域預設模型已設為 `%s`。已固定模型的聊天保留原選擇，其他機器人不受影響。",
		LangJapanese:           "このボット/プロジェクトの全体の既定モデルを `%s` に設定しました。モデルを固定したチャットや他のボットには影響しません。",
		LangSpanish:            "Modelo predeterminado global de este bot/proyecto establecido en `%s`. Los chats con modelo fijo conservan su selección; no afecta a otros bots.",
	},
	MsgSpeedNotSupported: {
		LangEnglish:            "This agent/session does not support speed switching.",
		LangChinese:            "当前 Agent/会话不支持速度切换。",
		LangTraditionalChinese: "當前 Agent/會話不支援速度切換。",
		LangJapanese:           "このエージェント/セッションは速度の切り替えに対応していません。",
		LangSpanish:            "Este agente/sesión no admite cambios de velocidad.",
	},
	MsgSpeedUnavailable: {
		LangEnglish:            "Cannot verify speed options: %s",
		LangChinese:            "无法确认支持的速度档位：%s",
		LangTraditionalChinese: "無法確認支援的速度檔位：%s",
		LangJapanese:           "対応する速度を確認できません: %s",
		LangSpanish:            "No se pueden verificar las velocidades: %s",
	},
	MsgSpeedInvalid: {
		LangEnglish:            "Unsupported speed. Usage: /speed <%s>",
		LangChinese:            "不支持该档位。用法：/speed <%s>",
		LangTraditionalChinese: "不支援該檔位。用法：/speed <%s>",
		LangJapanese:           "非対応の速度です。使い方: /speed <%s>",
		LangSpanish:            "Velocidad no admitida. Uso: /speed <%s>",
	},
	MsgSpeedSaveFailed: {
		LangEnglish:            "Speed was not changed: %s",
		LangChinese:            "速度未更改：%s",
		LangTraditionalChinese: "速度未變更：%s",
		LangJapanese:           "速度は変更されませんでした: %s",
		LangSpanish:            "La velocidad no se cambió: %s",
	},
	MsgSpeedChanged: {
		LangEnglish:            "Session speed set to `%s` for subsequent turns. The running turn continues unchanged. Model and reasoning effort are unchanged.",
		LangChinese:            "当前会话后续回合的速度已设为 `%s`。正在执行的回合继续，模型和推理强度不变。",
		LangTraditionalChinese: "當前會話後續回合的速度已設為 `%s`。正在執行的回合繼續，模型和推理強度不變。",
		LangJapanese:           "このセッションの次のターンから速度を `%s` に設定しました。実行中のターン、モデル、推論強度は変わりません。",
		LangSpanish:            "Velocidad de esta sesión configurada a `%s` para los próximos turnos. El turno en curso, el modelo y el esfuerzo de razonamiento no cambian.",
	},
	MsgSpeedCurrent: {
		LangEnglish:            "Next-turn speed: `%s`\nModel: `%s`\nSupported: %s\nUsage: /speed <tier>",
		LangChinese:            "后续回合速度：`%s`\n模型：`%s`\n支持的档位：%s\n用法：/speed <档位>",
		LangTraditionalChinese: "後續回合速度：`%s`\n模型：`%s`\n支援的檔位：%s\n用法：/speed <檔位>",
		LangJapanese:           "次のターンの速度: `%s`\nモデル: `%s`\n対応する速度: %s\n使い方: /speed <速度>",
		LangSpanish:            "Velocidad del próximo turno: `%s`\nModelo: `%s`\nOpciones: %s\nUso: /speed <velocidad>",
	},
	MsgSpeedActive: {
		LangEnglish:            "Running-turn speed: `%s` (continues unchanged).",
		LangChinese:            "当前回合速度：`%s`（继续执行，不受切换影响）。",
		LangTraditionalChinese: "當前回合速度：`%s`（繼續執行，不受切換影響）。",
		LangJapanese:           "実行中のターンの速度: `%s`（変更されません）。",
		LangSpanish:            "Velocidad del turno en curso: `%s` (sin cambios).",
	},
	MsgSpeedInherited: {
		LangEnglish:            "inherited from agent",
		LangChinese:            "继承 Agent 设置",
		LangTraditionalChinese: "繼承 Agent 設定",
		LangJapanese:           "エージェント設定を継承",
		LangSpanish:            "heredada del agente",
	},
	MsgSpeedScopeSaved: {
		LangEnglish:            "Scope: current conversation. Saved across bridge restarts; /new inherits project defaults. One-shot /fast and /quality still override only their own turn.",
		LangChinese:            "作用域：当前会话。设置会保存，桥接重启后保留；/new 继承项目默认值。/fast、/quality 仍只覆盖单次回合。",
		LangTraditionalChinese: "作用域：當前會話。設定會儲存，橋接重啟後保留；/new 繼承專案預設值。/fast、/quality 仍只覆蓋單次回合。",
		LangJapanese:           "対象: 現在の会話。再起動後も保存され、/new はプロジェクトの既定値を継承します。/fast と /quality はそのターンだけに適用されます。",
		LangSpanish:            "Ámbito: conversación actual. Se guarda tras reiniciar; /new hereda los valores del proyecto. /fast y /quality siguen afectando solo a su turno.",
	},
	MsgSpeedScopeMemory: {
		LangEnglish:            "Scope: current conversation, this process only (session storage is disabled). /new inherits project defaults; /fast and /quality remain one-shot overrides.",
		LangChinese:            "作用域：当前会话，仅本次进程有效（未启用会话存储）。/new 继承项目默认值；/fast、/quality 仍只覆盖单次回合。",
		LangTraditionalChinese: "作用域：當前會話，僅本次程序有效（未啟用會話儲存）。/new 繼承專案預設值；/fast、/quality 仍只覆蓋單次回合。",
		LangJapanese:           "対象: 現在の会話、このプロセスのみ（保存は無効）。/new はプロジェクトの既定値を継承し、/fast と /quality は単発のままです。",
		LangSpanish:            "Ámbito: conversación actual, solo este proceso (sin almacenamiento). /new hereda los valores del proyecto; /fast y /quality siguen siendo ajustes de un turno.",
	},
	MsgBuiltinCmdSpeed: {
		LangEnglish:            "View/switch saved conversation speed, arg: [default|fast|catalog tier]; applies to subsequent turns",
		LangChinese:            "查看/切换会话速度并保存，参数：[default|fast|目录档位]；后续回合生效",
		LangTraditionalChinese: "查看/切換會話速度並儲存，參數：[default|fast|目錄檔位]；後續回合生效",
		LangJapanese:           "会話の速度を表示/保存、引数: [default|fast|対応速度]。次のターンから適用",
		LangSpanish:            "Ver/cambiar la velocidad guardada, arg: [default|fast|opción del catálogo]; se aplica a los próximos turnos",
	},
	MsgReasoningGroupOnly: {
		LangEnglish:            "Setting reasoning effort for this chat requires verified private or group chat identity. Send `/reasoning` in this chat first.",
		LangChinese:            "设置本聊天推理强度需要已验证的私聊或群聊身份。请先在本聊天发送 `/reasoning`。",
		LangTraditionalChinese: "設定本聊天推理強度需要已驗證的私人聊天或群組身分。請先在本聊天傳送 `/reasoning`。",
		LangJapanese:           "このチャットの推論強度設定には、個別チャットまたはグループチャットの確認済み識別情報が必要です。まずこのチャットで `/reasoning` を送信してください。",
		LangSpanish:            "Para fijar el esfuerzo de este chat se necesita la identidad verificada del chat privado o de grupo. Envía primero `/reasoning` en este chat.",
	},
	MsgReasoningGroupStorageUnavailable: {
		LangEnglish:            "Persistent storage for this chat's reasoning effort is unavailable; the setting was not changed.",
		LangChinese:            "本聊天推理强度的持久化存储不可用，设置未改变。",
		LangTraditionalChinese: "本聊天推理強度的持久化儲存無法使用，設定未變更。",
		LangJapanese:           "このチャットの推論強度の永続ストレージを利用できず、設定は変更されませんでした。",
		LangSpanish:            "El almacenamiento persistente del esfuerzo de este chat no está disponible; no se cambió el ajuste.",
	},
	MsgReasoningGroupUnsupported: {
		LangEnglish:            "This backend or effort does not support a fixed reasoning effort for this chat. Reselect `/reasoning chat <level>` or use `/reasoning chat reset`; no fallback will be used.",
		LangChinese:            "当前后端或强度不支持本聊天固定推理设置。请重新设置 `/reasoning chat <等级>` 或执行 `/reasoning chat reset`；不会静默回退。",
		LangTraditionalChinese: "目前後端或強度不支援本聊天固定推理設定。請重新設定 `/reasoning chat <等級>` 或執行 `/reasoning chat reset`；不會默默退回預設值。",
		LangJapanese:           "現在のバックエンドまたは強度はこのチャットの固定設定に非対応です。`/reasoning chat <level>` で再選択するか `/reasoning chat reset` を実行してください。自動フォールバックは行いません。",
		LangSpanish:            "El backend o nivel no permite fijar el esfuerzo de este chat. Usa `/reasoning chat <level>` o `/reasoning chat reset`; no habrá sustitución automática.",
	},
	MsgReasoningGroupProviderChanged: {
		LangEnglish:            "The backend/Provider or conversation connection differs from this chat's saved effort. Reselect `/reasoning chat <level>` and start `/new` if needed, or use `/reasoning chat reset`; no fallback will be used.",
		LangChinese:            "当前后端/Provider 或对话连接与本聊天 effort 绑定不符。请重新执行 `/reasoning chat <等级>`，必要时 `/new`；或 `/reasoning chat reset`。不会静默回退。",
		LangTraditionalChinese: "目前後端/Provider 或對話連線與本聊天 effort 綁定不符。請重新執行 `/reasoning chat <等級>`，必要時 `/new`；或 `/reasoning chat reset`。不會默默退回預設值。",
		LangJapanese:           "バックエンド/Provider または会話の接続がこのチャットの保存済み強度と異なります。`/reasoning chat <level>` で再設定し、必要なら `/new`、または `/reasoning chat reset` を実行してください。自動フォールバックは行いません。",
		LangSpanish:            "El backend/Provider o conexión difiere del esfuerzo guardado de este chat. Configura `/reasoning chat <level>` y `/new` si es necesario, o `/reasoning chat reset`; no habrá sustitución automática.",
	},
	MsgReasoningGroupUsage: {
		LangEnglish:            "Usage: `/reasoning chat [<level>|reset]`; choose a level from `/reasoning`. `/effort` and the `group` subcommand remain aliases.",
		LangChinese:            "用法：`/reasoning chat [<等级>|reset]`；可选等级见 `/reasoning`。`/effort` 和 `group` 子命令仍可作为别名。",
		LangTraditionalChinese: "用法：`/reasoning chat [<等級>|reset]`；可選等級見 `/reasoning`。`/effort` 和 `group` 子命令仍可作為別名。",
		LangJapanese:           "使い方: `/reasoning chat [<level>|reset]`。選択可能な強度は `/reasoning` で確認できます。`/effort` とサブコマンド `group` も別名として使用可能です。",
		LangSpanish:            "Uso: `/reasoning chat [<level>|reset]`; consulta los niveles en `/reasoning`. `/effort` y el subcomando `group` siguen siendo alias.",
	},
	MsgReasoningGroupFailed: {
		LangEnglish:            "Setting reasoning effort for this chat failed: %v",
		LangChinese:            "本聊天推理强度设置失败：%v",
		LangTraditionalChinese: "本聊天推理強度設定失敗：%v",
		LangJapanese:           "このチャットの推論強度の設定に失敗しました: %v",
		LangSpanish:            "Error al configurar el esfuerzo de este chat: %v",
	},
	MsgReasoningGroupReset: {
		LangEnglish:            "This chat follows the default reasoning effort again. This chat's model is unchanged.",
		LangChinese:            "本聊天已恢复跟随默认推理强度，本聊天模型保持原设置。",
		LangTraditionalChinese: "本聊天已恢復跟隨預設推理強度，本聊天模型保持原設定。",
		LangJapanese:           "このチャットは既定の推論強度に戻りました。このチャットのモデルは変更されません。",
		LangSpanish:            "Este chat vuelve al esfuerzo predeterminado. Su modelo no cambia.",
	},
	MsgReasoningGroupChanged: {
		LangEnglish:            "Reasoning effort for this chat set to `%s` for subsequent new turns; other chats and history are unchanged.",
		LangChinese:            "本聊天推理强度已设为 `%s`，从后续新请求生效；其他聊天和历史不受影响。",
		LangTraditionalChinese: "本聊天推理強度已設為 `%s`，從後續新請求生效；其他聊天和歷史不受影響。",
		LangJapanese:           "このチャットの推論強度を `%s` に設定しました。以後の新規ターンから適用され、他のチャットと履歴は変更されません。",
		LangSpanish:            "Esfuerzo de este chat: `%s` para los siguientes turnos; otros chats y el historial no cambian.",
	},
	MsgReasoningGroupCurrent: {
		LangEnglish:            "Fixed reasoning effort for this chat: `%s`",
		LangChinese:            "本聊天固定推理强度：`%s`",
		LangTraditionalChinese: "本聊天固定推理強度：`%s`",
		LangJapanese:           "このチャットの固定推論強度: `%s`",
		LangSpanish:            "Esfuerzo fijo de este chat: `%s`",
	},
	MsgReasoningGroupDefault: {
		LangEnglish:            "Reasoning effort for this chat: following the workspace/project default",
		LangChinese:            "本聊天推理强度：跟随工作区/项目默认值",
		LangTraditionalChinese: "本聊天推理強度：跟隨工作區/專案預設值",
		LangJapanese:           "このチャットの推論強度: ワークスペース/プロジェクトの既定値を使用",
		LangSpanish:            "Esfuerzo de este chat: valor predeterminado del espacio/proyecto",
	},
	MsgReasoningGroupSelect: {
		LangEnglish:            "Reasoning effort for this chat",
		LangChinese:            "选择本聊天推理强度",
		LangTraditionalChinese: "選擇本聊天推理強度",
		LangJapanese:           "このチャットの推論強度",
		LangSpanish:            "Esfuerzo de este chat",
	},
	MsgReasoningCurrent: {
		LangEnglish:            "Project/workspace default reasoning effort: %s",
		LangChinese:            "项目/工作区默认推理强度: %s",
		LangTraditionalChinese: "專案/工作區預設推理強度: %s",
		LangJapanese:           "プロジェクト/ワークスペースの既定推論強度: %s",
		LangSpanish:            "Esfuerzo predeterminado del proyecto/espacio: %s",
	},
	MsgReasoningChanged: {
		LangEnglish:            "Project/workspace default reasoning effort set to `%s`. Chats without a fixed effort use this setting for new sessions.",
		LangChinese:            "项目/工作区默认推理强度已设为 `%s`。未固定强度的聊天在新会话中使用此设置。",
		LangTraditionalChinese: "專案/工作區預設推理強度已設為 `%s`。未固定強度的聊天在新會話中使用此設定。",
		LangJapanese:           "プロジェクト/ワークスペースの既定推論強度を `%s` に設定しました。強度を固定していないチャットの新しいセッションで使用されます。",
		LangSpanish:            "Esfuerzo predeterminado del proyecto/espacio: `%s`. Los chats sin esfuerzo fijo lo usarán en las nuevas sesiones.",
	},
	MsgReasoningNotSupported: {
		LangEnglish:            "This agent does not support reasoning effort switching.",
		LangChinese:            "当前 Agent 不支持推理强度切换。",
		LangTraditionalChinese: "當前 Agent 不支援推理強度切換。",
		LangJapanese:           "このエージェントは推論強度の切り替えをサポートしていません。",
		LangSpanish:            "Este agente no soporta el cambio de esfuerzo de razonamiento.",
	},
	MsgMemoryNotSupported: {
		LangEnglish:            "This agent does not support memory files.",
		LangChinese:            "当前 Agent 不支持记忆文件。",
		LangTraditionalChinese: "當前 Agent 不支援記憶檔案。",
		LangJapanese:           "このエージェントはメモリファイルをサポートしていません。",
		LangSpanish:            "Este agente no soporta archivos de memoria.",
	},
	MsgMemoryShowProject: {
		LangEnglish:            "📝 **Project Memory** (`%s`)\n\n%s",
		LangChinese:            "📝 **项目记忆** (`%s`)\n\n%s",
		LangTraditionalChinese: "📝 **項目記憶** (`%s`)\n\n%s",
		LangJapanese:           "📝 **プロジェクトメモリ** (`%s`)\n\n%s",
		LangSpanish:            "📝 **Memoria del proyecto** (`%s`)\n\n%s",
	},
	MsgMemoryShowGlobal: {
		LangEnglish:            "📝 **Global Memory** (`%s`)\n\n%s",
		LangChinese:            "📝 **全局记忆** (`%s`)\n\n%s",
		LangTraditionalChinese: "📝 **全域記憶** (`%s`)\n\n%s",
		LangJapanese:           "📝 **グローバルメモリ** (`%s`)\n\n%s",
		LangSpanish:            "📝 **Memoria global** (`%s`)\n\n%s",
	},
	MsgMemoryEmpty: {
		LangEnglish:            "📝 `%s`\n\n(empty — no content yet)",
		LangChinese:            "📝 `%s`\n\n（空 — 尚无内容）",
		LangTraditionalChinese: "📝 `%s`\n\n（空 — 尚無內容）",
		LangJapanese:           "📝 `%s`\n\n（空 — まだ内容がありません）",
		LangSpanish:            "📝 `%s`\n\n(vacío — aún sin contenido)",
	},
	MsgMemoryAdded: {
		LangEnglish:            "✅ Added to `%s`",
		LangChinese:            "✅ 已追加到 `%s`",
		LangTraditionalChinese: "✅ 已追加到 `%s`",
		LangJapanese:           "✅ `%s` に追加しました",
		LangSpanish:            "✅ Agregado a `%s`",
	},
	MsgMemoryAddFailed: {
		LangEnglish:            "❌ Failed to write memory file: %v",
		LangChinese:            "❌ 写入记忆文件失败: %v",
		LangTraditionalChinese: "❌ 寫入記憶檔案失敗: %v",
		LangJapanese:           "❌ メモリファイルの書き込みに失敗しました: %v",
		LangSpanish:            "❌ Error al escribir archivo de memoria: %v",
	},
	MsgUsageNotSupported: {
		LangEnglish:            "Current agent does not support `/usage`.",
		LangChinese:            "当前 Agent 不支持 `/usage`。",
		LangTraditionalChinese: "目前 Agent 不支援 `/usage`。",
		LangJapanese:           "現在のエージェントは `/usage` をサポートしていません。",
		LangSpanish:            "El agente actual no admite `/usage`.",
	},
	MsgUsageFetchFailed: {
		LangEnglish:            "Failed to fetch usage: %v",
		LangChinese:            "获取 usage 失败：%v",
		LangTraditionalChinese: "取得 usage 失敗：%v",
		LangJapanese:           "usage の取得に失敗しました: %v",
		LangSpanish:            "No se pudo obtener usage: %v",
	},
	MsgMemoryAddUsage: {
		LangEnglish: "Usage:\n" +
			"`/memory` — show project memory\n" +
			"`/memory add <text>` — add to project memory\n" +
			"`/memory global` — show global memory\n" +
			"`/memory global add <text>` — add to global memory",
		LangChinese: "用法：\n" +
			"`/memory` — 查看项目记忆\n" +
			"`/memory add <文本>` — 追加到项目记忆\n" +
			"`/memory global` — 查看全局记忆\n" +
			"`/memory global add <文本>` — 追加到全局记忆",
		LangTraditionalChinese: "用法：\n" +
			"`/memory` — 查看項目記憶\n" +
			"`/memory add <文字>` — 追加到項目記憶\n" +
			"`/memory global` — 查看全域記憶\n" +
			"`/memory global add <文字>` — 追加到全域記憶",
		LangJapanese: "使い方:\n" +
			"`/memory` — プロジェクトメモリを表示\n" +
			"`/memory add <テキスト>` — プロジェクトメモリに追加\n" +
			"`/memory global` — グローバルメモリを表示\n" +
			"`/memory global add <テキスト>` — グローバルメモリに追加",
		LangSpanish: "Uso:\n" +
			"`/memory` — ver memoria del proyecto\n" +
			"`/memory add <texto>` — agregar a memoria del proyecto\n" +
			"`/memory global` — ver memoria global\n" +
			"`/memory global add <texto>` — agregar a memoria global",
	},
	MsgCompressNotSupported: {
		LangEnglish:            "This agent does not support context compression.",
		LangChinese:            "当前 Agent 不支持上下文压缩。可以使用 `/new` 开始新会话。",
		LangTraditionalChinese: "當前 Agent 不支援上下文壓縮。可以使用 `/new` 開始新會話。",
		LangJapanese:           "このエージェントはコンテキスト圧縮をサポートしていません。`/new` で新しいセッションを開始できます。",
		LangSpanish:            "Este agente no soporta la compresión de contexto. Puede usar `/new` para iniciar una nueva sesión.",
	},
	MsgCompressing: {
		LangEnglish:            "🗜 Compressing context...",
		LangChinese:            "🗜 正在压缩上下文...",
		LangTraditionalChinese: "🗜 正在壓縮上下文...",
		LangJapanese:           "🗜 コンテキストを圧縮中...",
		LangSpanish:            "🗜 Comprimiendo contexto...",
	},
	MsgCompressNoSession: {
		LangEnglish:            "No active session to compress. Send a message first.",
		LangChinese:            "没有活跃的会话可以压缩。请先发送一条消息。",
		LangTraditionalChinese: "沒有活躍的會話可以壓縮。請先發送一條訊息。",
		LangJapanese:           "圧縮するアクティブなセッションがありません。まずメッセージを送信してください。",
		LangSpanish:            "No hay sesión activa para comprimir. Envíe un mensaje primero.",
	},
	MsgCompressDone: {
		LangEnglish:            "✅ Context compressed.",
		LangChinese:            "✅ 上下文压缩完成。",
		LangTraditionalChinese: "✅ 上下文壓縮完成。",
		LangJapanese:           "✅ コンテキスト圧縮完了。",
		LangSpanish:            "✅ Contexto comprimido.",
	},

	// Inline strings for engine.go commands
	MsgStatusMode: {
		LangEnglish:            "Mode: %s\n",
		LangChinese:            "权限模式: %s\n",
		LangTraditionalChinese: "權限模式: %s\n",
		LangJapanese:           "権限モード: %s\n",
		LangSpanish:            "Modo: %s\n",
	},
	MsgStatusSession: {
		LangEnglish:            "Session: %s (messages: %d)\n",
		LangChinese:            "当前会话: %s (消息: %d)\n",
		LangTraditionalChinese: "當前會話: %s (訊息: %d)\n",
		LangJapanese:           "セッション: %s (メッセージ: %d)\n",
		LangSpanish:            "Sesión: %s (mensajes: %d)\n",
	},
	MsgStatusCron: {
		LangEnglish:            "Cron jobs: %d (enabled: %d)\n",
		LangChinese:            "定时任务: %d (启用: %d)\n",
		LangTraditionalChinese: "定時任務: %d (啟用: %d)\n",
		LangJapanese:           "スケジュールタスク: %d (有効: %d)\n",
		LangSpanish:            "Tareas programadas: %d (habilitadas: %d)\n",
	},
	MsgStatusThinkingMessages: {
		LangEnglish:            "Thinking messages: %s\n",
		LangChinese:            "思考消息: %s\n",
		LangTraditionalChinese: "思考訊息: %s\n",
		LangJapanese:           "思考メッセージ: %s\n",
		LangSpanish:            "Mensajes de razonamiento: %s\n",
	},
	MsgStatusToolMessages: {
		LangEnglish:            "Tool progress: %s\n",
		LangChinese:            "工具进度: %s\n",
		LangTraditionalChinese: "工具進度: %s\n",
		LangJapanese:           "ツール進捗: %s\n",
		LangSpanish:            "Progreso de herramientas: %s\n",
	},
	MsgStatusSessionKey: {
		LangEnglish:            "Session Key: `%s`\n",
		LangChinese:            "会话 Key: `%s`\n",
		LangTraditionalChinese: "會話 Key: `%s`\n",
		LangJapanese:           "セッションキー: `%s`\n",
		LangSpanish:            "Clave de sesión: `%s`\n",
	},
	MsgStatusAgentSID: {
		LangEnglish:            "Agent SID: `%s`\n",
		LangChinese:            "Agent SID: `%s`\n",
		LangTraditionalChinese: "Agent SID: `%s`\n",
		LangJapanese:           "Agent SID: `%s`\n",
		LangSpanish:            "Agent SID: `%s`\n",
	},
	MsgStatusUserID: {
		LangEnglish:            "User ID: `%s`\n",
		LangChinese:            "User ID: `%s`\n",
		LangTraditionalChinese: "User ID: `%s`\n",
		LangJapanese:           "ユーザーID: `%s`\n",
		LangSpanish:            "ID de usuario: `%s`\n",
	},
	MsgEnabledShort: {
		LangEnglish:            "ON",
		LangChinese:            "开启",
		LangTraditionalChinese: "開啟",
		LangJapanese:           "ON",
		LangSpanish:            "Activado",
	},
	MsgDisabledShort: {
		LangEnglish:            "OFF",
		LangChinese:            "关闭",
		LangTraditionalChinese: "關閉",
		LangJapanese:           "OFF",
		LangSpanish:            "Desactivado",
	},
	MsgModelDefault: {
		LangEnglish:            "Current model: (not set, using agent default)\n",
		LangChinese:            "当前模型: (未设置，使用 Agent 默认值)\n",
		LangTraditionalChinese: "當前模型: (未設置，使用 Agent 預設值)\n",
		LangJapanese:           "現在のモデル: (未設定、エージェントのデフォルトを使用)\n",
		LangSpanish:            "Modelo actual: (no configurado, usando predeterminado del agente)\n",
	},
	MsgModelListTitle: {
		LangEnglish:            "Available models:\n",
		LangChinese:            "可用模型:\n",
		LangTraditionalChinese: "可用模型:\n",
		LangJapanese:           "利用可能なモデル:\n",
		LangSpanish:            "Modelos disponibles:\n",
	},
	MsgModelUsage: {
		LangEnglish:            "Use `/model [<name|alias|number>|reset]` for this chat. `/model reset` follows the default. View the global default with `/model default`.",
		LangChinese:            "使用 `/model [<name|alias|number>|reset]` 查看或设置本聊天模型；`/model reset` 恢复跟随默认。查看全局默认使用 `/model default`。",
		LangTraditionalChinese: "使用 `/model [<name|alias|number>|reset]` 查看或設定本聊天模型；`/model reset` 恢復跟隨預設。查看全域預設使用 `/model default`。",
		LangJapanese:           "このチャットには `/model [<name|alias|number>|reset]` を使用します。`/model reset` で既定値に戻ります。全体の既定値は `/model default` で確認できます。",
		LangSpanish:            "Usa `/model [<name|alias|number>|reset]` para este chat. `/model reset` vuelve al predeterminado. Consulta el predeterminado global con `/model default`.",
	},
	MsgReasoningDefault: {
		LangEnglish:            "Project/workspace default reasoning effort: inherited\n",
		LangChinese:            "项目/工作区默认推理强度: 继承\n",
		LangTraditionalChinese: "專案/工作區預設推理強度: 繼承\n",
		LangJapanese:           "プロジェクト/ワークスペースの既定推論強度: 継承\n",
		LangSpanish:            "Esfuerzo predeterminado del proyecto/espacio: heredado\n",
	},
	MsgReasoningListTitle: {
		LangEnglish:            "Available reasoning levels:\n",
		LangChinese:            "可用推理强度:\n",
		LangTraditionalChinese: "可用推理強度:\n",
		LangJapanese:           "利用可能な推論強度:\n",
		LangSpanish:            "Niveles de razonamiento disponibles:\n",
	},
	MsgReasoningUsage: {
		LangEnglish:            "`/reasoning <number>` or `/reasoning <level>` changes the project/workspace default and resets this conversation; chats with fixed effort keep it. Use `/reasoning chat [<level>|reset]` for this chat. `/effort` and the `group` subcommand remain aliases.",
		LangChinese:            "`/reasoning <等级>` 修改项目/工作区默认值并重置本对话，固定强度的聊天不跟随。设置本聊天使用 `/reasoning chat [<等级>|reset]`；`/effort` 和 `group` 子命令仍可作为别名。",
		LangTraditionalChinese: "`/reasoning <等級>` 修改專案/工作區預設值並重置本對話，固定強度的聊天不跟隨。設定本聊天使用 `/reasoning chat [<等級>|reset]`；`/effort` 和 `group` 子命令仍可作為別名。",
		LangJapanese:           "`/reasoning <level>` はプロジェクト/ワークスペースの既定値を変更し、この会話をリセットします。強度を固定したチャットには反映されません。このチャットには `/reasoning chat [<level>|reset]` を使用してください。`/effort` とサブコマンド `group` も別名として使用可能です。",
		LangSpanish:            "`/reasoning <level>` cambia el valor del proyecto/espacio y reinicia esta conversación; los chats con esfuerzo fijo lo mantienen. Usa `/reasoning chat [<level>|reset]` para este chat. `/effort` y el subcomando `group` siguen siendo alias.",
	},
	MsgModeUsage: {
		LangEnglish:            "\nUse `/mode <name>` to switch.\nAvailable: %s",
		LangChinese:            "\n使用 `/mode <名称>` 切换模式\n可用值: %s",
		LangTraditionalChinese: "\n使用 `/mode <名稱>` 切換模式\n可用值: %s",
		LangJapanese:           "\n`/mode <名前>` で切り替え\n選択肢: %s",
		LangSpanish:            "\nUse `/mode <nombre>` para cambiar.\nDisponibles: %s",
	},
	MsgLangSelectPlaceholder: {
		LangEnglish: "Select language", LangChinese: "选择语言", LangTraditionalChinese: "選擇語言",
		LangJapanese: "言語を選択", LangSpanish: "Seleccionar idioma",
	},
	MsgModelSelectPlaceholder: {
		LangEnglish:            "Global default for this bot/project",
		LangChinese:            "当前机器人/项目的全局默认模型",
		LangTraditionalChinese: "目前機器人/專案的全域預設模型",
		LangJapanese:           "このボット/プロジェクトの全体の既定モデル",
		LangSpanish:            "Predeterminado global de este bot/proyecto",
	},
	MsgReasoningSelectPlaceholder: {
		LangEnglish:            "Project/workspace default (chats without fixed effort)",
		LangChinese:            "项目/工作区默认强度（未固定强度的聊天）",
		LangTraditionalChinese: "專案/工作區預設強度（未固定強度的聊天）",
		LangJapanese:           "プロジェクト/ワークスペースの既定値（強度未固定のチャット）",
		LangSpanish:            "Predeterminado del proyecto/espacio (chats sin esfuerzo fijo)",
	},
	MsgModeSelectPlaceholder: {
		LangEnglish: "Select mode", LangChinese: "选择模式", LangTraditionalChinese: "選擇模式",
		LangJapanese: "モードを選択", LangSpanish: "Seleccionar modo",
	},
	MsgProviderSelectPlaceholder: {
		LangEnglish: "Select provider", LangChinese: "选择 Provider", LangTraditionalChinese: "選擇 Provider",
		LangJapanese: "プロバイダーを選択", LangSpanish: "Seleccionar proveedor",
	},
	MsgProviderClearOption: {
		LangEnglish: "Do not use provider", LangChinese: "不使用服务商", LangTraditionalChinese: "不使用服務商",
		LangJapanese: "プロバイダーを使用しない", LangSpanish: "No usar proveedor",
	},
	MsgCardBack: {
		LangEnglish: "← Back", LangChinese: "← 返回", LangTraditionalChinese: "← 返回",
		LangJapanese: "← 戻る", LangSpanish: "← Volver",
	},
	MsgCardPrev: {
		LangEnglish: "← Prev", LangChinese: "← 上一页", LangTraditionalChinese: "← 上一頁",
		LangJapanese: "← 前へ", LangSpanish: "← Anterior",
	},
	MsgCardNext: {
		LangEnglish: "Next →", LangChinese: "下一页 →", LangTraditionalChinese: "下一頁 →",
		LangJapanese: "次へ →", LangSpanish: "Siguiente →",
	},
	MsgCardTitleStatus: {
		LangEnglish: "codex-on-lark Status", LangChinese: "codex-on-lark 状态", LangTraditionalChinese: "codex-on-lark 狀態",
		LangJapanese: "codex-on-lark ステータス", LangSpanish: "Estado de codex-on-lark",
	},
	MsgCardTitleLanguage: {
		LangEnglish: "Language", LangChinese: "语言", LangTraditionalChinese: "語言",
		LangJapanese: "言語", LangSpanish: "Idioma",
	},
	MsgRichCardThinking: {
		LangEnglish: "Thinking…", LangChinese: "正在思考…", LangTraditionalChinese: "正在思考…",
		LangJapanese: "考えています…", LangSpanish: "Pensando…",
	},
	MsgRichCardCallingTools: {
		LangEnglish: "Calling tools…", LangChinese: "正在调用工具…", LangTraditionalChinese: "正在呼叫工具…",
		LangJapanese: "ツールを呼び出しています…", LangSpanish: "Usando herramientas…",
	},
	MsgRichCardAnswering: {
		LangEnglish: "Answering", LangChinese: "正在回答", LangTraditionalChinese: "正在回答",
		LangJapanese: "回答中", LangSpanish: "Respondiendo",
	},
	MsgRichCardDone: {
		LangEnglish: "Done", LangChinese: "已完成", LangTraditionalChinese: "已完成",
		LangJapanese: "完了", LangSpanish: "Completado",
	},
	MsgRichCardError: {
		LangEnglish: "Not completed", LangChinese: "未完成", LangTraditionalChinese: "未完成",
		LangJapanese: "未完了", LangSpanish: "No completado",
	},
	MsgRichCardCompletedBody: {
		LangEnglish: "Completed.", LangChinese: "已完成。", LangTraditionalChinese: "已完成。",
		LangJapanese: "完了しました。", LangSpanish: "Completado.",
	},
	MsgRichCardErrorBody: {
		LangEnglish: "This request could not be completed. Please try again.", LangChinese: "本次处理未能完成，请稍后重试。", LangTraditionalChinese: "本次處理未能完成，請稍後再試。",
		LangJapanese: "今回の処理を完了できませんでした。しばらくしてからもう一度お試しください。", LangSpanish: "No se pudo completar esta solicitud. Inténtalo de nuevo.",
	},
	MsgRichCardPrivacyNotice: {
		LangEnglish: "Reasoning and tool details are private and cannot be expanded.", LangChinese: "推理与工具详情不会展示，也无法展开。", LangTraditionalChinese: "推理與工具詳情不會顯示，也無法展開。",
		LangJapanese: "推論とツールの詳細は非公開で、展開できません。", LangSpanish: "Los detalles del razonamiento y las herramientas son privados y no se pueden desplegar.",
	},
	MsgRichCardProgressFormat: {
		LangEnglish: "**Progress**: Reasoning %d · Tools %d", LangChinese: "**进度**：推理 %d 次 · 工具 %d 次", LangTraditionalChinese: "**進度**：推理 %d 次 · 工具 %d 次",
		LangJapanese: "**進捗**：推論 %d 回 · ツール %d 回", LangSpanish: "**Progreso**: razonamientos %d · herramientas %d",
	},
	MsgRichCardThinkingSummary: {
		LangEnglish: "Thinking", LangChinese: "正在思考", LangTraditionalChinese: "正在思考",
		LangJapanese: "考えています", LangSpanish: "Pensando",
	},
	MsgRichCardToolSummary: {
		LangEnglish: "Calling tools", LangChinese: "正在调用工具", LangTraditionalChinese: "正在呼叫工具",
		LangJapanese: "ツールを呼び出しています", LangSpanish: "Usando herramientas",
	},
	MsgRichCardAnswerSummary: {
		LangEnglish: "Generating answer", LangChinese: "正在生成回答", LangTraditionalChinese: "正在產生回答",
		LangJapanese: "回答を生成しています", LangSpanish: "Generando respuesta",
	},
	MsgRichCardUpstreamError: {
		LangEnglish: "Upstream returned an error", LangChinese: "上游返回错误", LangTraditionalChinese: "上游傳回錯誤",
		LangJapanese: "上流からエラーが返されました", LangSpanish: "El servicio ascendente devolvió un error",
	},
	MsgRichCardErrorSummary: {
		LangEnglish: "Processing failed", LangChinese: "处理失败", LangTraditionalChinese: "處理失敗",
		LangJapanese: "処理に失敗しました", LangSpanish: "Error de procesamiento",
	},
	MsgRichCardUsageLimit: {
		LangEnglish: "Usage limit reached", LangChinese: "额度已用完", LangTraditionalChinese: "額度已用完",
		LangJapanese: "利用上限に達しました", LangSpanish: "Límite de uso alcanzado",
	},
	MsgRichCardUsageLimitBody: {
		LangEnglish:            "The token usage limit has been reached, so this request cannot continue.\n\nPlease try again after your allowance resets, or switch to another available provider.",
		LangChinese:            "当前 token 使用额度已用完，暂时无法继续处理。\n\n请等待额度恢复后再试，或切换到其他可用的服务商。",
		LangTraditionalChinese: "目前 token 使用額度已用完，暫時無法繼續處理。\n\n請等待額度恢復後再試，或切換到其他可用的服務商。",
		LangJapanese:           "トークンの利用上限に達したため、この処理を続行できません。\n\n利用枠が回復してから再試行するか、別の利用可能なプロバイダーに切り替えてください。",
		LangSpanish:            "Se alcanzó el límite de uso de tokens, por lo que esta solicitud no puede continuar.\n\nInténtalo de nuevo cuando se restablezca tu cuota o cambia a otro proveedor disponible.",
	},
	MsgRichCardUsageLimitSummary: {
		LangEnglish: "Token usage limit reached", LangChinese: "Token 使用额度已用完", LangTraditionalChinese: "Token 使用額度已用完",
		LangJapanese: "トークン利用上限に達しました", LangSpanish: "Límite de uso de tokens alcanzado",
	},
	MsgRichCardModelCapacity: {
		LangEnglish: "Model at capacity", LangChinese: "模型容量已满", LangTraditionalChinese: "模型容量已滿",
		LangJapanese: "モデルの容量が上限に達しています", LangSpanish: "Modelo sin capacidad disponible",
	},
	MsgRichCardModelCapacityBody: {
		LangEnglish:            "The selected model is currently at capacity, so this request could not be processed.\n\nPlease try again later or switch to another available model.",
		LangChinese:            "所选模型当前容量已满，暂时无法处理本次请求。\n\n请稍后重试，或切换到其他可用模型。",
		LangTraditionalChinese: "所選模型目前容量已滿，暫時無法處理本次請求。\n\n請稍後再試，或切換到其他可用模型。",
		LangJapanese:           "選択したモデルは現在容量の上限に達しているため、このリクエストを処理できませんでした。\n\nしばらくしてから再試行するか、別の利用可能なモデルに切り替えてください。",
		LangSpanish:            "El modelo seleccionado no tiene capacidad disponible en este momento, por lo que no se pudo procesar la solicitud.\n\nInténtalo de nuevo más tarde o cambia a otro modelo disponible.",
	},
	MsgRichCardModelCapacitySummary: {
		LangEnglish: "Selected model is at capacity", LangChinese: "所选模型当前容量已满", LangTraditionalChinese: "所選模型目前容量已滿",
		LangJapanese: "選択したモデルは現在容量の上限に達しています", LangSpanish: "El modelo seleccionado no tiene capacidad disponible",
	},
	MsgRecentContextIncomplete: {
		LangEnglish:            "The group history request failed.",
		LangChinese:            "群聊历史查询失败。",
		LangTraditionalChinese: "群聊歷史查詢失敗。",
		LangJapanese:           "グループの履歴を取得できませんでした。",
		LangSpanish:            "No se pudo consultar el historial del grupo.",
	},
	MsgRecentContextHistoryTimeout: {
		LangEnglish:            "The group history request timed out.",
		LangChinese:            "群聊历史查询超时。",
		LangTraditionalChinese: "群聊歷史查詢逾時。",
		LangJapanese:           "グループの履歴の取得がタイムアウトしました。",
		LangSpanish:            "Se agotó el tiempo de espera al consultar el historial del grupo.",
	},
	MsgRecentContextLimited: {
		LangEnglish:            "The group history was shortened to fit the page, message or text limit.",
		LangChinese:            "群聊历史已按页数、消息条数或文字长度限制截取。",
		LangTraditionalChinese: "群聊歷史已依頁數、訊息數或文字長度限制截取。",
		LangJapanese:           "ページ数、メッセージ数または文字数の上限により履歴の一部が省略されています。",
		LangSpanish:            "El historial se ha acortado por los límites de páginas, mensajes o texto.",
	},
	MsgRecentContextMediaUnavailable: {
		LangEnglish:            "Some message content or attachments were unavailable.",
		LangChinese:            "部分历史消息内容或附件未能读取。",
		LangTraditionalChinese: "部分歷史訊息內容或附件未能讀取。",
		LangJapanese:           "一部の過去のメッセージ内容または添付ファイルを取得できませんでした。",
		LangSpanish:            "Parte del contenido o de los adjuntos del historial no está disponible.",
	},
	MsgRecentContextMediaTimeout: {
		LangEnglish:            "Reading attachments from the group history timed out.",
		LangChinese:            "读取群聊历史附件超时。",
		LangTraditionalChinese: "讀取群聊歷史附件逾時。",
		LangJapanese:           "グループの履歴から添付ファイルを読み込む際にタイムアウトしました。",
		LangSpanish:            "Se agotó el tiempo de espera al leer los adjuntos del historial del grupo.",
	},
	MsgRichCardAuthRequired: {
		LangEnglish: "Sign-in required", LangChinese: "需要重新登录", LangTraditionalChinese: "需要重新登入",
		LangJapanese: "再ログインが必要です", LangSpanish: "Es necesario iniciar sesión",
	},
	MsgRichCardAuthRequiredBody: {
		LangEnglish:            "The Agent login is no longer valid, so this request could not continue.\n\nSign in again in the desktop app or CLI using the same system user and configuration directory as this service, then retry your message. You do not need to start a new conversation.",
		LangChinese:            "Agent 的登录状态已失效，本次请求无法继续。\n\n请使用运行当前服务的同一系统用户和配置目录，在桌面客户端或 CLI 中重新登录，然后重试这条消息。无需新建会话。",
		LangTraditionalChinese: "Agent 的登入狀態已失效，本次請求無法繼續。\n\n請使用執行目前服務的同一系統使用者與設定目錄，在桌面版或 CLI 中重新登入，然後重試這則訊息。無須建立新對話。",
		LangJapanese:           "Agent のログイン状態が無効になったため、このリクエストを続行できません。\n\nこのサービスと同じシステムユーザーと設定ディレクトリを使用してデスクトップアプリまたは CLI に再ログインし、メッセージを再送してください。新しい会話を作成する必要はありません。",
		LangSpanish:            "La sesión del Agent ya no es válida y no se pudo continuar con esta solicitud.\n\nVuelve a iniciar sesión en la aplicación de escritorio o la CLI usando el mismo usuario del sistema y directorio de configuración que este servicio. Después, vuelve a enviar el mensaje. No necesitas crear una conversación nueva.",
	},
	MsgRichCardAuthRequiredSummary: {
		LangEnglish: "Agent sign-in required", LangChinese: "Agent 需要重新登录", LangTraditionalChinese: "Agent 需要重新登入",
		LangJapanese: "Agent への再ログインが必要です", LangSpanish: "Es necesario volver a iniciar sesión en el Agent",
	},
	MsgRichCardSteering: {
		LangEnglish: "Adding this message to the current task...", LangChinese: "正在将此消息并入当前任务…", LangTraditionalChinese: "正在將此訊息併入目前任務…",
		LangJapanese: "このメッセージを現在のタスクに追加しています…", LangSpanish: "Añadiendo este mensaje a la tarea en curso...",
	},
	MsgRichCardStopped: {
		LangEnglish: "Stopped", LangChinese: "已停止", LangTraditionalChinese: "已停止",
		LangJapanese: "停止済み", LangSpanish: "Detenido",
	},
	MsgRichCardStoppedBody: {
		LangEnglish: "Stopped by the user.", LangChinese: "用户已停止本次执行。", LangTraditionalChinese: "使用者已停止本次執行。",
		LangJapanese: "ユーザーが実行を停止しました。", LangSpanish: "El usuario detuvo la ejecución.",
	},
	MsgRichCardRedirected: {
		LangEnglish: "Continued in a newer message", LangChinese: "已转到更新的消息", LangTraditionalChinese: "已轉到較新的訊息",
		LangJapanese: "新しいメッセージに引き継がれました", LangSpanish: "Continúa en un mensaje más reciente",
	},
	MsgRichCardRedirectedBody: {
		LangEnglish: "This task continues in the card replying to the newer message.", LangChinese: "该任务将在回复更新消息的卡片中继续。", LangTraditionalChinese: "該任務將在回覆較新訊息的卡片中繼續。",
		LangJapanese: "このタスクは、より新しいメッセージへの返信カードで続行されます。", LangSpanish: "Esta tarea continúa en la tarjeta que responde al mensaje más reciente.",
	},
	MsgRichCardRedirectedSummary: {
		LangEnglish: "Continued in a newer message", LangChinese: "已转到更新的消息", LangTraditionalChinese: "已轉到較新的訊息",
		LangJapanese: "新しいメッセージに引き継がれました", LangSpanish: "Continúa en un mensaje más reciente",
	},
	MsgCardTitleModel: {
		LangEnglish: "Model", LangChinese: "模型", LangTraditionalChinese: "模型",
		LangJapanese: "モデル", LangSpanish: "Modelo",
	},
	MsgCardTitleReasoning: {
		LangEnglish: "Reasoning", LangChinese: "推理强度", LangTraditionalChinese: "推理強度",
		LangJapanese: "推論強度", LangSpanish: "Razonamiento",
	},
	MsgCardTitleMode: {
		LangEnglish: "Permission Mode", LangChinese: "权限模式", LangTraditionalChinese: "權限模式",
		LangJapanese: "権限モード", LangSpanish: "Modo de permisos",
	},
	MsgCardTitleSessions: {
		LangEnglish: "%s Sessions (%d)", LangChinese: "%s 会话列表 (%d)", LangTraditionalChinese: "%s 會話列表 (%d)",
		LangJapanese: "%s セッション (%d)", LangSpanish: "Sesiones de %s (%d)",
	},
	MsgCardTitleSessionsPaged: {
		LangEnglish: "%s Sessions (%d) — %d/%d", LangChinese: "%s 会话列表 (%d) · 第 %d/%d 页", LangTraditionalChinese: "%s 會話列表 (%d) · 第 %d/%d 頁",
		LangJapanese: "%s セッション (%d) · %d/%d ページ", LangSpanish: "Sesiones de %s (%d) · Página %d/%d",
	},
	MsgCardTitleCurrentSession: {
		LangEnglish: "Current Session", LangChinese: "当前会话", LangTraditionalChinese: "當前會話",
		LangJapanese: "現在のセッション", LangSpanish: "Sesión actual",
	},
	MsgCardTitleHistory: {
		LangEnglish: "History", LangChinese: "历史记录", LangTraditionalChinese: "歷史記錄",
		LangJapanese: "履歴", LangSpanish: "Historial",
	},
	MsgCardTitleHistoryLast: {
		LangEnglish: "History (last %d)", LangChinese: "历史记录（最近 %d 条）", LangTraditionalChinese: "歷史記錄（最近 %d 條）",
		LangJapanese: "履歴（直近 %d 件）", LangSpanish: "Historial (últimos %d)",
	},
	MsgCardTitleProvider: {
		LangEnglish: "Provider", LangChinese: "Provider", LangTraditionalChinese: "Provider",
		LangJapanese: "プロバイダー", LangSpanish: "Proveedor",
	},
	MsgCardTitleCron: {
		LangEnglish: "Cron", LangChinese: "定时任务", LangTraditionalChinese: "定時任務",
		LangJapanese: "スケジュールタスク", LangSpanish: "Tareas programadas",
	},
	MsgCardTitleHeartbeat: {
		LangEnglish: "Heartbeat", LangChinese: "心跳", LangTraditionalChinese: "心跳",
		LangJapanese: "ハートビート", LangSpanish: "Heartbeat",
	},
	MsgCardTitleCommands: {
		LangEnglish: "Commands", LangChinese: "命令", LangTraditionalChinese: "命令",
		LangJapanese: "コマンド", LangSpanish: "Comandos",
	},
	MsgCardTitleAlias: {
		LangEnglish: "Alias", LangChinese: "别名", LangTraditionalChinese: "別名",
		LangJapanese: "エイリアス", LangSpanish: "Alias",
	},
	MsgCardTitleConfig: {
		LangEnglish: "Config", LangChinese: "配置", LangTraditionalChinese: "配置",
		LangJapanese: "設定", LangSpanish: "Configuración",
	},
	MsgCardTitleSkills: {
		LangEnglish: "Skills", LangChinese: "Skills", LangTraditionalChinese: "Skills",
		LangJapanese: "スキル", LangSpanish: "Skills",
	},
	MsgCardTitleDoctor: {
		LangEnglish: "Doctor", LangChinese: "系统诊断", LangTraditionalChinese: "系統診斷",
		LangJapanese: "診断", LangSpanish: "Diagnóstico",
	},
	MsgCardTitleVersion: {
		LangEnglish: "Version", LangChinese: "版本", LangTraditionalChinese: "版本",
		LangJapanese: "バージョン", LangSpanish: "Versión",
	},
	MsgCardTitleUpgrade: {
		LangEnglish: "Upgrade", LangChinese: "升级", LangTraditionalChinese: "升級",
		LangJapanese: "アップグレード", LangSpanish: "Actualización",
	},
	MsgListItem: {
		LangEnglish:            "%s **%d.** %s · **%d** msgs · %s",
		LangChinese:            "%s **%d.** %s · **%d** 条消息 · %s",
		LangTraditionalChinese: "%s **%d.** %s · **%d** 則訊息 · %s",
		LangJapanese:           "%s **%d.** %s · **%d** 件のメッセージ · %s",
		LangSpanish:            "%s **%d.** %s · **%d** mensajes · %s",
	},
	MsgListEmptySummary: {
		LangEnglish: "(empty)", LangChinese: "（空）", LangTraditionalChinese: "（空）",
		LangJapanese: "（空）", LangSpanish: "(vacío)",
	},
	MsgCronIDLabel: {
		LangEnglish: "ID: %s\n", LangChinese: "ID：%s\n", LangTraditionalChinese: "ID：%s\n",
		LangJapanese: "ID: %s\n", LangSpanish: "ID: %s\n",
	},
	MsgCronFailedSuffix: {
		LangEnglish: " (failed: %s)", LangChinese: "（失败：%s）", LangTraditionalChinese: "（失敗：%s）",
		LangJapanese: "（失敗: %s）", LangSpanish: " (falló: %s)",
	},
	MsgCommandsTagAgent: {
		LangEnglish: " [agent]", LangChinese: " [代理]", LangTraditionalChinese: " [代理]",
		LangJapanese: " [エージェント]", LangSpanish: " [agente]",
	},
	MsgCommandsTagShell: {
		LangEnglish: " [shell]", LangChinese: " [终端]", LangTraditionalChinese: " [終端]",
		LangJapanese: " [シェル]", LangSpanish: " [shell]",
	},
	MsgUpgradeTimeoutSuffix: {
		LangEnglish: " (timeout)", LangChinese: "（超时）", LangTraditionalChinese: "（逾時）",
		LangJapanese: "（タイムアウト）", LangSpanish: " (tiempo de espera agotado)",
	},
	MsgCronScheduleLabel: {
		LangEnglish:            "Schedule: %s `%s`\n",
		LangChinese:            "调度: %s `%s`\n",
		LangTraditionalChinese: "調度: %s `%s`\n",
		LangJapanese:           "スケジュール: %s `%s`\n",
		LangSpanish:            "Programación: %s `%s`\n",
	},
	MsgCronNextRunLabel: {
		LangEnglish:            "Next run: %s\n",
		LangChinese:            "下次执行: %s\n",
		LangTraditionalChinese: "下次執行: %s\n",
		LangJapanese:           "次回実行: %s\n",
		LangSpanish:            "Próxima ejecución: %s\n",
	},
	MsgCronLastRunLabel: {
		LangEnglish:            "Last run: %s",
		LangChinese:            "上次执行: %s",
		LangTraditionalChinese: "上次執行: %s",
		LangJapanese:           "前回実行: %s",
		LangSpanish:            "Última ejecución: %s",
	},
	MsgPermBtnAllow: {
		LangEnglish:            "Allow",
		LangChinese:            "允许",
		LangTraditionalChinese: "允許",
		LangJapanese:           "許可",
		LangSpanish:            "Permitir",
	},
	MsgPermBtnDeny: {
		LangEnglish:            "Deny",
		LangChinese:            "拒绝",
		LangTraditionalChinese: "拒絕",
		LangJapanese:           "拒否",
		LangSpanish:            "Denegar",
	},
	MsgPermBtnAllowAll: {
		LangEnglish:            "Allow All (this session)",
		LangChinese:            "允许所有 (本次会话)",
		LangTraditionalChinese: "允許所有 (本次會話)",
		LangJapanese:           "すべて許可 (このセッション)",
		LangSpanish:            "Permitir todo (esta sesión)",
	},
	MsgPermCardTitle: {
		LangEnglish:            "Permission Request",
		LangChinese:            "权限请求",
		LangTraditionalChinese: "權限請求",
		LangJapanese:           "権限リクエスト",
		LangSpanish:            "Solicitud de permiso",
	},
	MsgPermCardBody: {
		LangEnglish:            "Agent wants to use **%s**:\n\n```\n%s\n```",
		LangChinese:            "Agent 想要使用 **%s**:\n\n```\n%s\n```",
		LangTraditionalChinese: "Agent 想要使用 **%s**:\n\n```\n%s\n```",
		LangJapanese:           "エージェントが **%s** を使用しようとしています:\n\n```\n%s\n```",
		LangSpanish:            "El agente quiere usar **%s**:\n\n```\n%s\n```",
	},
	MsgPermCardNote: {
		LangEnglish:            "If buttons are unresponsive, reply: allow / deny / allow all",
		LangChinese:            "如果按钮无响应，请直接回复：允许 / 拒绝 / 允许所有",
		LangTraditionalChinese: "若按鈕無回應，請直接回覆：允許 / 拒絕 / 允許所有",
		LangJapanese:           "ボタンが反応しない場合は直接返信: allow / deny / allow all",
		LangSpanish:            "Si los botones no responden, responda: allow / deny / allow all",
	},
	MsgAskQuestionTitle: {
		LangEnglish:            "Agent Question",
		LangChinese:            "Agent 提问",
		LangTraditionalChinese: "Agent 提問",
		LangJapanese:           "エージェントの質問",
		LangSpanish:            "Pregunta del agente",
	},
	MsgAskQuestionNote: {
		LangEnglish:            "If buttons are unresponsive, reply with the option number (e.g. 1) or type your answer",
		LangChinese:            "如果按钮无响应，请回复选项编号（如 1）或直接输入你的回答",
		LangTraditionalChinese: "若按鈕無回應，請回覆選項編號（如 1）或直接輸入你的回答",
		LangJapanese:           "ボタンが反応しない場合は、番号（例: 1）で返信するか、直接回答を入力してください",
		LangSpanish:            "Si los botones no responden, responda con el número de opción (ej. 1) o escriba su respuesta",
	},
	MsgAskQuestionNoteMulti: {
		LangEnglish:            "Reply with comma-separated option numbers (e.g. 1,3) or type your answer",
		LangChinese:            "请回复逗号分隔的选项编号（如 1,3）或直接输入你的回答",
		LangTraditionalChinese: "請回覆逗號分隔的選項編號（如 1,3）或直接輸入你的回答",
		LangJapanese:           "カンマ区切りの番号（例: 1,3）で返信するか、直接回答を入力してください",
		LangSpanish:            "Responda con los números de opción separados por comas (ej. 1,3) o escriba su respuesta",
	},
	MsgAskQuestionMulti: {
		LangEnglish:            " (multiple selections allowed, separate with commas)",
		LangChinese:            "（可多选，用逗号分隔）",
		LangTraditionalChinese: "（可多選，用逗號分隔）",
		LangJapanese:           "（複数選択可、カンマで区切る）",
		LangSpanish:            " (selección múltiple permitida, separe con comas)",
	},
	MsgAskQuestionPrompt: {
		LangEnglish:            "❓ **%s**\n\n%s\n\nReply with the option number or type your answer.",
		LangChinese:            "❓ **%s**\n\n%s\n\n请回复选项编号或直接输入你的回答。",
		LangTraditionalChinese: "❓ **%s**\n\n%s\n\n請回覆選項編號或直接輸入你的回答。",
		LangJapanese:           "❓ **%s**\n\n%s\n\n番号で返信するか、回答を直接入力してください。",
		LangSpanish:            "❓ **%s**\n\n%s\n\nResponda con el número de opción o escriba su respuesta.",
	},
	MsgAskQuestionAnswered: {
		LangEnglish:            "Answer",
		LangChinese:            "已回答",
		LangTraditionalChinese: "已回答",
		LangJapanese:           "回答済み",
		LangSpanish:            "Respondido",
	},
	MsgCommandsTitle: {
		LangEnglish:            "🔧 **Custom Commands** (%d)\n\n",
		LangChinese:            "🔧 **自定义命令** (%d)\n\n",
		LangTraditionalChinese: "🔧 **自訂命令** (%d)\n\n",
		LangJapanese:           "🔧 **カスタムコマンド** (%d)\n\n",
		LangSpanish:            "🔧 **Comandos personalizados** (%d)\n\n",
	},
	MsgCommandsEmpty: {
		LangEnglish:            "No custom commands configured.\n\nUse `/commands add <name> <prompt>` or add `[[commands]]` in config.toml.",
		LangChinese:            "未配置自定义命令。\n\n使用 `/commands add <名称> <prompt>` 添加，或在 config.toml 中配置 `[[commands]]`。",
		LangTraditionalChinese: "未配置自訂命令。\n\n使用 `/commands add <名稱> <prompt>` 新增，或在 config.toml 中配置 `[[commands]]`。",
		LangJapanese:           "カスタムコマンドが設定されていません。\n\n`/commands add <名前> <プロンプト>` で追加するか、config.toml に `[[commands]]` を追加してください。",
		LangSpanish:            "No hay comandos personalizados configurados.\n\nUse `/commands add <nombre> <prompt>` o agregue `[[commands]]` en config.toml.",
	},
	MsgCommandsHint: {
		LangEnglish:            "Type `/<name> [args]` to use.\n`/commands add <name> <prompt>` to add prompt command\n`/commands addexec <name> <shell>` to add exec command\n`/commands del <name>` to remove",
		LangChinese:            "输入 `/<名称> [参数]` 使用。\n`/commands add <名称> <prompt>` 添加 prompt 命令\n`/commands addexec <名称> <shell命令>` 添加 exec 命令\n`/commands del <名称>` 删除",
		LangTraditionalChinese: "輸入 `/<名稱> [參數]` 使用。\n`/commands add <名稱> <prompt>` 新增 prompt 命令\n`/commands addexec <名稱> <shell命令>` 新增 exec 命令\n`/commands del <名稱>` 刪除",
		LangJapanese:           "`/<名前> [引数]` で使用。\n`/commands add <名前> <プロンプト>` プロンプトコマンド追加\n`/commands addexec <名前> <シェルコマンド>` execコマンド追加\n`/commands del <名前>` 削除",
		LangSpanish:            "Escriba `/<nombre> [args]` para usar.\n`/commands add <nombre> <prompt>` agregar comando prompt\n`/commands addexec <nombre> <shell>` agregar comando exec\n`/commands del <nombre>` eliminar",
	},
	MsgCommandsUsage: {
		LangEnglish:            "Usage:\n`/commands` — list all custom commands\n`/commands add <name> <prompt>` — add prompt command\n`/commands addexec <name> <shell>` — add exec command\n`/commands del <name>` — remove a command",
		LangChinese:            "用法：\n`/commands` — 列出所有自定义命令\n`/commands add <名称> <prompt>` — 添加 prompt 命令\n`/commands addexec <名称> <shell命令>` — 添加 exec 命令\n`/commands del <名称>` — 删除命令",
		LangTraditionalChinese: "用法：\n`/commands` — 列出所有自訂命令\n`/commands add <名稱> <prompt>` — 新增 prompt 命令\n`/commands addexec <名稱> <shell命令>` — 新增 exec 命令\n`/commands del <名稱>` — 刪除命令",
		LangJapanese:           "使い方:\n`/commands` — カスタムコマンド一覧\n`/commands add <名前> <プロンプト>` — プロンプトコマンド追加\n`/commands addexec <名前> <シェルコマンド>` — execコマンド追加\n`/commands del <名前>` — コマンド削除",
		LangSpanish:            "Uso:\n`/commands` — listar comandos personalizados\n`/commands add <nombre> <prompt>` — agregar comando prompt\n`/commands addexec <nombre> <shell>` — agregar comando exec\n`/commands del <nombre>` — eliminar comando",
	},
	MsgCommandsAddUsage: {
		LangEnglish:            "Usage: `/commands add <name> <prompt template>`\n\nExample: `/commands add finduser Search the database for user「{{1}}」`",
		LangChinese:            "用法：`/commands add <名称> <prompt 模板>`\n\n示例：`/commands add finduser 在数据库中查找用户「{{1}}」`",
		LangTraditionalChinese: "用法：`/commands add <名稱> <prompt 模板>`\n\n範例：`/commands add finduser 在資料庫中查找用戶「{{1}}」`",
		LangJapanese:           "使い方: `/commands add <名前> <プロンプトテンプレート>`\n\n例: `/commands add finduser データベースでユーザー「{{1}}」を検索`",
		LangSpanish:            "Uso: `/commands add <nombre> <plantilla prompt>`\n\nEjemplo: `/commands add finduser Buscar en la base de datos al usuario「{{1}}」`",
	},
	MsgCommandsAddExecUsage: {
		LangEnglish:            "Usage: `/commands addexec <name> <shell command>`\n         `/commands addexec --work-dir <dir> <name> <shell command>`\n\nExamples:\n`/commands addexec push git push`\n`/commands addexec status git status {{args}}`",
		LangChinese:            "用法：`/commands addexec <名称> <shell 命令>`\n      `/commands addexec --work-dir <目录> <名称> <shell 命令>`\n\n示例：\n`/commands addexec push git push`\n`/commands addexec status git status {{args}}`",
		LangTraditionalChinese: "用法：`/commands addexec <名稱> <shell 命令>`\n      `/commands addexec --work-dir <目錄> <名稱> <shell 命令>`\n\n範例：\n`/commands addexec push git push`\n`/commands addexec status git status {{args}}`",
		LangJapanese:           "使い方: `/commands addexec <名前> <シェルコマンド>`\n         `/commands addexec --work-dir <ディレクトリ> <名前> <シェルコマンド>`\n\n例:\n`/commands addexec push git push`\n`/commands addexec status git status {{args}}`",
		LangSpanish:            "Uso: `/commands addexec <nombre> <comando shell>`\n      `/commands addexec --work-dir <dir> <nombre> <comando shell>`\n\nEjemplos:\n`/commands addexec push git push`\n`/commands addexec status git status {{args}}`",
	},
	MsgCommandsAdded: {
		LangEnglish:            "✅ Command `/%s` added.\nPrompt: %s",
		LangChinese:            "✅ 命令 `/%s` 已添加。\nPrompt: %s",
		LangTraditionalChinese: "✅ 命令 `/%s` 已新增。\nPrompt: %s",
		LangJapanese:           "✅ コマンド `/%s` を追加しました。\nプロンプト: %s",
		LangSpanish:            "✅ Comando `/%s` agregado.\nPrompt: %s",
	},
	MsgCommandsAddExists: {
		LangEnglish:            "❌ Command `/%s` already exists. Remove it first with `/commands del %s`.",
		LangChinese:            "❌ 命令 `/%s` 已存在。请先使用 `/commands del %s` 删除。",
		LangTraditionalChinese: "❌ 命令 `/%s` 已存在。請先使用 `/commands del %s` 刪除。",
		LangJapanese:           "❌ コマンド `/%s` は既に存在します。`/commands del %s` で削除してから追加してください。",
		LangSpanish:            "❌ El comando `/%s` ya existe. Elimínelo primero con `/commands del %s`.",
	},
	MsgCommandsDelUsage: {
		LangEnglish:            "Usage: `/commands del <name>`",
		LangChinese:            "用法：`/commands del <名称>`",
		LangTraditionalChinese: "用法：`/commands del <名稱>`",
		LangJapanese:           "使い方: `/commands del <名前>`",
		LangSpanish:            "Uso: `/commands del <nombre>`",
	},
	MsgCommandsDeleted: {
		LangEnglish:            "✅ Command `/%s` removed.",
		LangChinese:            "✅ 命令 `/%s` 已删除。",
		LangTraditionalChinese: "✅ 命令 `/%s` 已刪除。",
		LangJapanese:           "✅ コマンド `/%s` を削除しました。",
		LangSpanish:            "✅ Comando `/%s` eliminado.",
	},
	MsgCommandsNotFound: {
		LangEnglish:            "❌ Command `/%s` not found. Use `/commands` to see available commands.",
		LangChinese:            "❌ 命令 `/%s` 未找到。使用 `/commands` 查看可用命令。",
		LangTraditionalChinese: "❌ 命令 `/%s` 未找到。使用 `/commands` 查看可用命令。",
		LangJapanese:           "❌ コマンド `/%s` が見つかりません。`/commands` で一覧を確認してください。",
		LangSpanish:            "❌ Comando `/%s` no encontrado. Use `/commands` para ver los comandos disponibles.",
	},
	MsgCommandsExecAdded: {
		LangEnglish:            "✅ Exec command `/%s` added.\nCommand: %s",
		LangChinese:            "✅ Exec 命令 `/%s` 已添加。\n命令: %s",
		LangTraditionalChinese: "✅ Exec 命令 `/%s` 已新增。\n命令: %s",
		LangJapanese:           "✅ Exec コマンド `/%s` を追加しました。\nコマンド: %s",
		LangSpanish:            "✅ Comando exec `/%s` agregado.\nComando: %s",
	},
	MsgScheduledShellCanceled: {
		LangEnglish:            "canceled",
		LangChinese:            "已取消",
		LangTraditionalChinese: "已取消",
		LangJapanese:           "キャンセル済み",
		LangSpanish:            "cancelado",
	},
	MsgScheduledShellTimeout: {
		LangEnglish:            "timeout",
		LangChinese:            "超时",
		LangTraditionalChinese: "逾時",
		LangJapanese:           "タイムアウト",
		LangSpanish:            "tiempo agotado",
	},
	MsgCommandExecTimeout: {
		LangEnglish:            "⏱️ Command `/%s` timed out (60s limit).",
		LangChinese:            "⏱️ 命令 `/%s` 超时（60秒限制）。",
		LangTraditionalChinese: "⏱️ 命令 `/%s` 超時（60秒限制）。",
		LangJapanese:           "⏱️ コマンド `/%s` がタイムアウトしました（60秒制限）。",
		LangSpanish:            "⏱️ Comando `/%s` agotó el tiempo (límite 60s).",
	},
	MsgCommandExecError: {
		LangEnglish:            "❌ Command `/%s` failed:\n%s",
		LangChinese:            "❌ 命令 `/%s` 执行失败：\n%s",
		LangTraditionalChinese: "❌ 命令 `/%s` 執行失敗：\n%s",
		LangJapanese:           "❌ コマンド `/%s` が失敗しました：\n%s",
		LangSpanish:            "❌ Comando `/%s` falló:\n%s",
	},
	MsgCommandExecSuccess: {
		LangEnglish:            "✅ Command executed successfully (no output).",
		LangChinese:            "✅ 命令执行成功（无输出）。",
		LangTraditionalChinese: "✅ 命令執行成功（無輸出）。",
		LangJapanese:           "✅ コマンドが正常に実行されました（出力なし）。",
		LangSpanish:            "✅ Comando ejecutado exitosamente (sin salida).",
	},
	MsgSkillsTitle: {
		LangEnglish:            "📋 Available Skills (%s) — %d skill(s)\n\n",
		LangChinese:            "📋 可用 Skills (%s) — %d 个\n\n",
		LangTraditionalChinese: "📋 可用 Skills (%s) — %d 個\n\n",
		LangJapanese:           "📋 利用可能なスキル (%s) — %d 個\n\n",
		LangSpanish:            "📋 Skills disponibles (%s) — %d skill(s)\n\n",
	},
	MsgSkillsEmpty: {
		LangEnglish:            "No skills found.\nSkills are discovered from Codex directories (e.g. .codex/skills/<name>/SKILL.md and .agents/skills/<name>/SKILL.md).",
		LangChinese:            "未发现任何 Skill。\nSkill 从 Codex 目录自动发现（如 .codex/skills/<name>/SKILL.md 和 .agents/skills/<name>/SKILL.md）。",
		LangTraditionalChinese: "未發現任何 Skill。\nSkill 從 Codex 目錄自動發現（如 .codex/skills/<name>/SKILL.md 和 .agents/skills/<name>/SKILL.md）。",
		LangJapanese:           "スキルが見つかりません。\nスキルは Codex のディレクトリから自動検出されます（例: .codex/skills/<name>/SKILL.md、.agents/skills/<name>/SKILL.md）。",
		LangSpanish:            "No se encontraron skills.\nLos skills se descubren de los directorios de Codex (ej. .codex/skills/<name>/SKILL.md y .agents/skills/<name>/SKILL.md).",
	},
	MsgSkillsHint: {
		LangEnglish:            "Usage: /<skill-name> [args...] to invoke a skill.",
		LangChinese:            "用法：/<skill名称> [参数...] 来调用 Skill。",
		LangTraditionalChinese: "用法：/<skill名稱> [參數...] 來調用 Skill。",
		LangJapanese:           "使い方：/<スキル名> [引数...] でスキルを実行します。",
		LangSpanish:            "Uso: /<nombre-skill> [args...] para invocar un skill.",
	},

	MsgConfigTitle: {
		LangEnglish:            "⚙️ **Runtime Configuration**\n\n",
		LangChinese:            "⚙️ **运行时配置**\n\n",
		LangTraditionalChinese: "⚙️ **執行階段配置**\n\n",
		LangJapanese:           "⚙️ **ランタイム設定**\n\n",
		LangSpanish:            "⚙️ **Configuración en tiempo de ejecución**\n\n",
	},
	MsgConfigHint: {
		LangEnglish: "Usage:\n" +
			"`/config` — show all\n" +
			"`/config thinking_max_len 200` — update\n" +
			"`/config get thinking_max_len` — view single\n\n" +
			"Set to `0` to disable truncation.",
		LangChinese: "用法：\n" +
			"`/config` — 查看所有配置\n" +
			"`/config thinking_max_len 200` — 修改配置\n" +
			"`/config get thinking_max_len` — 查看单项\n\n" +
			"设为 `0` 表示不截断。",
		LangTraditionalChinese: "用法：\n" +
			"`/config` — 查看所有配置\n" +
			"`/config thinking_max_len 200` — 修改配置\n" +
			"`/config get thinking_max_len` — 查看單項\n\n" +
			"設為 `0` 表示不截斷。",
		LangJapanese: "使い方:\n" +
			"`/config` — 全設定を表示\n" +
			"`/config thinking_max_len 200` — 変更\n" +
			"`/config get thinking_max_len` — 単一確認\n\n" +
			"`0` = 切り捨てなし",
		LangSpanish: "Uso:\n" +
			"`/config` — ver todo\n" +
			"`/config thinking_max_len 200` — actualizar\n" +
			"`/config get thinking_max_len` — ver uno\n\n" +
			"Establecer `0` para no truncar.",
	},
	MsgConfigGetUsage: {
		LangEnglish:            "Usage: `/config get thinking_max_len`",
		LangChinese:            "用法：`/config get thinking_max_len`",
		LangTraditionalChinese: "用法：`/config get thinking_max_len`",
		LangJapanese:           "使い方: `/config get thinking_max_len`",
		LangSpanish:            "Uso: `/config get thinking_max_len`",
	},
	MsgConfigSetUsage: {
		LangEnglish:            "Usage: `/config set thinking_max_len 200`",
		LangChinese:            "用法：`/config set thinking_max_len 200`",
		LangTraditionalChinese: "用法：`/config set thinking_max_len 200`",
		LangJapanese:           "使い方: `/config set thinking_max_len 200`",
		LangSpanish:            "Uso: `/config set thinking_max_len 200`",
	},
	MsgConfigUpdated: {
		LangEnglish:            "✅ `%s` → `%s`",
		LangChinese:            "✅ `%s` → `%s`",
		LangTraditionalChinese: "✅ `%s` → `%s`",
		LangJapanese:           "✅ `%s` → `%s`",
		LangSpanish:            "✅ `%s` → `%s`",
	},
	MsgConfigKeyNotFound: {
		LangEnglish:            "❌ Unknown config key `%s`. Use `/config` to see available keys.",
		LangChinese:            "❌ 未知配置项 `%s`。使用 `/config` 查看可用配置。",
		LangTraditionalChinese: "❌ 未知配置項 `%s`。使用 `/config` 查看可用配置。",
		LangJapanese:           "❌ 不明な設定キー `%s`。`/config` で一覧を確認してください。",
		LangSpanish:            "❌ Clave de configuración desconocida `%s`. Use `/config` para ver las disponibles.",
	},
	MsgConfigReloaded: {
		LangEnglish:            "✅ Config reloaded\n\nDisplay updated: %v\nProviders synced: %d\nCommands synced: %d\nChat model bindings loaded: %d",
		LangChinese:            "✅ 配置已重新加载\n\n显示设置已更新：%v\nProvider 已同步：%d 个\n自定义命令已同步：%d 个\n聊天模型绑定已加载：%d 个",
		LangTraditionalChinese: "✅ 配置已重新載入\n\n顯示設定已更新：%v\nProvider 已同步：%d 個\n自訂命令已同步：%d 個\n聊天模型綁定已載入：%d 個",
		LangJapanese:           "✅ 設定をリロードしました\n\n表示設定更新: %v\nプロバイダ同期: %d 件\nコマンド同期: %d 件\nチャットモデル設定: %d 件",
		LangSpanish:            "✅ Configuración recargada\n\nPantalla actualizada: %v\nProveedores sincronizados: %d\nComandos sincronizados: %d\nModelos de chat cargados: %d",
	},
	MsgChatRecoveryIdentityChanged: {
		LangEnglish:            "Restart recovery stopped because the conversation identity changed. The interrupted request and its queued requests were not replayed. Check their current results and confirm which unfinished work should continue.",
		LangChinese:            "会话身份已变化，重启恢复已停止。中断请求及其排队请求未被重放。请先检查当前结果，再确认哪些未完成工作需要继续。",
		LangTraditionalChinese: "會話身分已變更，重啟恢復已停止。中斷請求及其排隊請求未被重放。請先檢查目前結果，再確認哪些未完成工作需要繼續。",
		LangJapanese:           "会話の識別情報が変わったため、再起動後の復元を停止しました。中断したリクエストと待機中のリクエストは再実行していません。現在の結果を確認してから、続行する未完了の作業を確認してください。",
		LangSpanish:            "La recuperación tras el reinicio se detuvo porque cambió la identidad de la conversación. No se repitieron la solicitud interrumpida ni las solicitudes en cola. Revisa sus resultados actuales y confirma qué trabajo pendiente debe continuar.",
	},
	MsgSessionRecovering: {
		LangEnglish:            "Restoring the conversation after an encrypted-context error…",
		LangChinese:            "会话加密上下文校验失败，正在恢复会话…",
		LangTraditionalChinese: "會話加密上下文驗證失敗，正在恢復會話…",
		LangJapanese:           "暗号化されたコンテキストのエラーから会話を復元しています…",
		LangSpanish:            "Restaurando la conversación tras un error de contexto cifrado…",
	},
	MsgSessionRecovered: {
		LangEnglish:            "Conversation restored. Continuing with the recorded results…",
		LangChinese:            "会话已恢复，正在沿用已记录的结果继续处理…",
		LangTraditionalChinese: "會話已恢復，正在沿用已記錄的結果繼續處理…",
		LangJapanese:           "会話を復元しました。記録済みの結果を使って続行します…",
		LangSpanish:            "Conversación restaurada. Continuando con los resultados registrados…",
	},
	MsgDoctorRunning: {
		LangEnglish:            "🏥 Running diagnostics...",
		LangChinese:            "🏥 正在运行系统诊断...",
		LangTraditionalChinese: "🏥 正在執行系統診斷...",
		LangJapanese:           "🏥 診断を実行中...",
		LangSpanish:            "🏥 Ejecutando diagnósticos...",
	},
	MsgDoctorProcessName: {
		LangEnglish:            "macOS process identity (diagnostic process first)",
		LangChinese:            "macOS 进程身份（首项为诊断进程）",
		LangTraditionalChinese: "macOS 程序身分（首項為診斷程序）",
		LangJapanese:           "macOS プロセス識別情報（診断プロセスが先頭）",
		LangSpanish:            "Identidad de procesos macOS (primero el proceso de diagnóstico)",
	},
	MsgDoctorPrivacyName: {
		LangEnglish:            "macOS privacy permissions",
		LangChinese:            "macOS 隐私权限",
		LangTraditionalChinese: "macOS 隱私權限",
		LangJapanese:           "macOS プライバシー権限",
		LangSpanish:            "Permisos de privacidad de macOS",
	},
	MsgDoctorProcessIncomplete: {
		LangEnglish:            "unknown: process ancestry is incomplete (unavailable, exited, timed out, or depth limit). No permission conclusion can be drawn.",
		LangChinese:            "未知：进程祖先信息不完整（不可读取、已退出、超时或达到深度限制）。不能据此判断权限。",
		LangTraditionalChinese: "未知：程序祖先資訊不完整（無法讀取、已退出、逾時或達到深度限制）。不能據此判斷權限。",
		LangJapanese:           "不明：祖先プロセス情報が不完全です（取得不可、終了、タイムアウト、深さ制限）。権限は判定できません。",
		LangSpanish:            "Desconocido: la ascendencia está incompleta (no disponible, finalizada, tiempo agotado o límite de profundidad). No permite determinar permisos.",
	},
	MsgDoctorPrivacyUnknown: {
		LangEnglish:            "Screen Recording: unknown (not probed). Accessibility: unknown (not probed). Apple Events: unknown (not probed; target application matters). Process ancestry identifies this diagnostic invocation, not the TCC-responsible application or all Agent/tool processes. A terminal result does not establish daemon or Agent permissions. No permission request, TCC database read, or reset was performed; do not repeat authorization or restart solely from this report.",
		LangChinese:            "屏幕录制：未知（未探测）。辅助功能：未知（未探测）。Apple Events：未知（未探测，且取决于目标应用）。祖先进程只说明本次诊断的执行链，不代表 TCC 权限归属应用或所有 Agent/工具进程。终端结果不能证明 daemon 或 Agent 权限。未请求权限、读取 TCC 数据库或重置权限；请勿仅凭此报告重复授权或重启。",
		LangTraditionalChinese: "螢幕錄製：未知（未探測）。輔助使用：未知（未探測）。Apple Events：未知（未探測，且取決於目標應用程式）。祖先程序僅說明本次診斷的執行鏈，不代表 TCC 權限歸屬應用程式或所有 Agent/工具程序。終端結果不能證明 daemon 或 Agent 權限。未請求權限、讀取 TCC 資料庫或重設權限；請勿僅憑此報告重複授權或重新啟動。",
		LangJapanese:           "画面収録：不明（未検査）。アクセシビリティ：不明（未検査）。Apple Events：不明（未検査、対象アプリにも依存）。祖先プロセスは今回の診断の実行経路であり、TCC の責任アプリや全 Agent・ツールの一覧ではありません。端末の結果から daemon や Agent の権限は判断できません。権限要求、TCC データベース読み取り、リセットは行っていません。この報告だけを理由に再認証や再起動を繰り返さないでください。",
		LangSpanish:            "Grabación de pantalla: desconocido (sin sondeo). Accesibilidad: desconocido (sin sondeo). Apple Events: desconocido (sin sondeo; depende de la aplicación destino). Los ancestros identifican esta ejecución, no la aplicación responsable ante TCC ni todos los procesos Agent/herramientas. Un resultado de terminal no demuestra permisos del daemon o Agent. No se solicitaron ni restablecieron permisos ni se leyó la base TCC; no repita autorizaciones o reinicios solo por este informe.",
	},

	MsgDoctorTitle: {
		LangEnglish:            "🏥 **System Diagnostic Report**\n\n",
		LangChinese:            "🏥 **系统诊断报告**\n\n",
		LangTraditionalChinese: "🏥 **系統診斷報告**\n\n",
		LangJapanese:           "🏥 **システム診断レポート**\n\n",
		LangSpanish:            "🏥 **Informe de diagnóstico del sistema**\n\n",
	},
	MsgDoctorSummary: {
		LangEnglish:            "\n✅ %d passed  ⚠️ %d warnings  ❌ %d failed",
		LangChinese:            "\n✅ %d 项通过  ⚠️ %d 项警告  ❌ %d 项失败",
		LangTraditionalChinese: "\n✅ %d 項通過  ⚠️ %d 項警告  ❌ %d 項失敗",
		LangJapanese:           "\n✅ %d 合格  ⚠️ %d 警告  ❌ %d 失敗",
		LangSpanish:            "\n✅ %d aprobados  ⚠️ %d advertencias  ❌ %d fallidos",
	},
	MsgRestarting: {
		LangEnglish:            "🔄 Restarting codex-on-lark...",
		LangChinese:            "🔄 正在重启 codex-on-lark...",
		LangTraditionalChinese: "🔄 正在重啟 codex-on-lark...",
		LangJapanese:           "🔄 codex-on-lark を再起動中...",
		LangSpanish:            "🔄 Reiniciando codex-on-lark...",
	},
	MsgRestartSuccess: {
		LangEnglish:            "✅ codex-on-lark restarted successfully.",
		LangChinese:            "✅ codex-on-lark 重启成功。",
		LangTraditionalChinese: "✅ codex-on-lark 重啟成功。",
		LangJapanese:           "✅ codex-on-lark の再起動が完了しました。",
		LangSpanish:            "✅ codex-on-lark se reinició correctamente.",
	},
	MsgMigrationComplete: {
		LangEnglish:            "Migration complete. codex-on-lark is running",
		LangChinese:            "迁移完成，codex-on-lark 已运行",
		LangTraditionalChinese: "遷移完成，codex-on-lark 已運行",
		LangJapanese:           "移行が完了し、codex-on-lark が稼働しています",
		LangSpanish:            "La migración terminó y codex-on-lark está en ejecución",
	},
	MsgUpgradeChecking: {
		LangEnglish:            "🔍 Checking for updates...",
		LangChinese:            "🔍 正在检查更新...",
		LangTraditionalChinese: "🔍 正在檢查更新...",
		LangJapanese:           "🔍 アップデートを確認中...",
		LangSpanish:            "🔍 Buscando actualizaciones...",
	},
	MsgUpgradeCheckingChannel: {
		LangEnglish:            "🔍 Checking the %s update channel...",
		LangChinese:            "🔍 正在检查 %s 更新通道...",
		LangTraditionalChinese: "🔍 正在檢查 %s 更新通道...",
		LangJapanese:           "🔍 %s 更新チャンネルを確認中...",
		LangSpanish:            "🔍 Buscando actualizaciones en el canal %s...",
	},
	MsgUpgradeUpToDate: {
		LangEnglish:            "✅ Already up to date (%s)",
		LangChinese:            "✅ 已是最新版本 (%s)",
		LangTraditionalChinese: "✅ 已是最新版本 (%s)",
		LangJapanese:           "✅ 最新バージョンです (%s)",
		LangSpanish:            "✅ Ya está actualizado (%s)",
	},
	MsgUpgradeUpToDateChannel: {
		LangEnglish:            "✅ Already up to date on the %s channel (%s)",
		LangChinese:            "✅ %s 通道已是最新版本 (%s)",
		LangTraditionalChinese: "✅ %s 通道已是最新版本 (%s)",
		LangJapanese:           "✅ %s チャンネルは最新です (%s)",
		LangSpanish:            "✅ Ya está actualizado en el canal %s (%s)",
	},
	MsgUpgradeChannelUsage: {
		LangEnglish:            "Choose `stable` or `beta`: `/upgrade [stable|beta]`.",
		LangChinese:            "请选择 `stable` 或 `beta`：`/upgrade [stable|beta]`。",
		LangTraditionalChinese: "請選擇 `stable` 或 `beta`：`/upgrade [stable|beta]`。",
		LangJapanese:           "`stable` または `beta` を選択してください：`/upgrade [stable|beta]`。",
		LangSpanish:            "Elige `stable` o `beta`: `/upgrade [stable|beta]`.",
	},
	MsgUpgradeChannelSummary: {
		LangEnglish:            "Channel: `%s`\nRelease type: `%s`",
		LangChinese:            "更新通道：`%s`\nRelease 类型：`%s`",
		LangTraditionalChinese: "更新通道：`%s`\nRelease 類型：`%s`",
		LangJapanese:           "更新チャンネル: `%s`\nリリース種別: `%s`",
		LangSpanish:            "Canal: `%s`\nTipo de versión: `%s`",
	},
	MsgUpgradeAvailable: {
		LangEnglish: "🆕 New version available!\n\n\n" +
			"Current: **%s**\n" +
			"Latest:  **%s**\n\n\n" +
			"%s\n\n\n" +
			"Reply “confirm” to install.",
		LangChinese: "🆕 发现新版本！\n\n\n" +
			"当前版本：**%s**\n" +
			"最新版本：**%s**\n\n\n" +
			"%s\n\n\n" +
			"回复「确认」即可安装。",
		LangTraditionalChinese: "🆕 發現新版本！\n\n\n" +
			"當前版本：**%s**\n" +
			"最新版本：**%s**\n\n\n" +
			"%s\n\n\n" +
			"回覆「確認」即可安裝。",
		LangJapanese: "🆕 新しいバージョンがあります！\n\n\n" +
			"現在: **%s**\n" +
			"最新: **%s**\n\n\n" +
			"%s\n\n" +
			"「confirm」と返信するとインストールします。",
		LangSpanish: "🆕 ¡Nueva versión disponible!\n\n\n" +
			"Actual: **%s**\n" +
			"Última: **%s**\n\n\n" +
			"%s\n\n\n" +
			"Responde “confirm” para instalar.",
	},
	MsgUpgradeAvailableAction: {
		LangEnglish: "🆕 New version available!\n\n\n" +
			"Current: **%s**\n" +
			"Latest:  **%s**\n\n\n" +
			"%s",
		LangChinese: "🆕 发现新版本！\n\n\n" +
			"当前版本：**%s**\n" +
			"最新版本：**%s**\n\n\n" +
			"%s",
		LangTraditionalChinese: "🆕 發現新版本！\n\n\n" +
			"當前版本：**%s**\n" +
			"最新版本：**%s**\n\n\n" +
			"%s",
		LangJapanese: "🆕 新しいバージョンがあります！\n\n\n" +
			"現在: **%s**\n" +
			"最新: **%s**\n\n\n" +
			"%s",
		LangSpanish: "🆕 ¡Nueva versión disponible!\n\n\n" +
			"Actual: **%s**\n" +
			"Última: **%s**\n\n\n" +
			"%s",
	},
	MsgUpgradePlanDetails: {
		LangEnglish:            "Channel: `%s`\nRelease type: `%s`\nSelected artifact: `%s`\n\n%s",
		LangChinese:            "更新通道：`%s`\nRelease 类型：`%s`\n已选定产物：`%s`\n\n%s",
		LangTraditionalChinese: "更新通道：`%s`\nRelease 類型：`%s`\n已選定產物：`%s`\n\n%s",
		LangJapanese:           "更新チャンネル: `%s`\nリリース種別: `%s`\n選択された成果物: `%s`\n\n%s",
		LangSpanish:            "Canal: `%s`\nTipo de versión: `%s`\nArtefacto seleccionado: `%s`\n\n%s",
	},
	MsgUpgradePlanMissing: {
		LangEnglish:            "The reviewed update plan is missing or expired. Run `/upgrade` again to review the current exact release before installing.",
		LangChinese:            "已审阅的更新计划不存在或已过期。请重新发送 `/upgrade`，查看当前精确 Release 后再安装。",
		LangTraditionalChinese: "已審閱的更新計畫不存在或已過期。請重新傳送 `/upgrade`，查看目前精確 Release 後再安裝。",
		LangJapanese:           "確認済みの更新プランがないか期限切れです。`/upgrade` を再実行し、現在の正確なリリースを確認してからインストールしてください。",
		LangSpanish:            "El plan de actualización revisado no existe o caducó. Ejecuta `/upgrade` de nuevo para revisar la versión exacta antes de instalar.",
	},
	MsgUpgradePlanChannelMismatch: {
		LangEnglish:            "The reviewed update plan is for the `%s` channel, not the explicitly requested `%s` channel. Run `/upgrade %s` to review a matching exact release before installing.",
		LangChinese:            "已审阅的更新计划属于 `%s` 通道，与明确请求的 `%s` 通道不一致。请发送 `/upgrade %s`，查看匹配的精确 Release 后再安装。",
		LangTraditionalChinese: "已審閱的更新計畫屬於 `%s` 通道，與明確要求的 `%s` 通道不一致。請傳送 `/upgrade %s`，查看相符的精確 Release 後再安裝。",
		LangJapanese:           "確認済みの更新プランは `%s` チャンネル用で、明示的に指定された `%s` チャンネルとは一致しません。`/upgrade %s` を実行し、一致する正確なリリースを確認してからインストールしてください。",
		LangSpanish:            "El plan revisado pertenece al canal `%s`, no al canal `%s` solicitado explícitamente. Ejecuta `/upgrade %s` para revisar una versión exacta coincidente antes de instalar.",
	},
	MsgUpgradeDownloading: {
		LangEnglish:            "⬇️ Downloading %s ...",
		LangChinese:            "⬇️ 正在下载 %s ...",
		LangTraditionalChinese: "⬇️ 正在下載 %s ...",
		LangJapanese:           "⬇️ ダウンロード中 %s ...",
		LangSpanish:            "⬇️ Descargando %s ...",
	},
	MsgUpgradeSuccess: {
		LangEnglish:            "✅ Updated to **%s** successfully! Restarting...",
		LangChinese:            "✅ 已成功更新到 **%s**！正在重启...",
		LangTraditionalChinese: "✅ 已成功更新到 **%s**！正在重啟...",
		LangJapanese:           "✅ **%s** に更新しました！再起動中...",
		LangSpanish:            "✅ ¡Actualizado a **%s** con éxito! Reiniciando...",
	},
	MsgUpgradeInstalledUnverified: {
		LangEnglish:            "⚠️ The npm install command completed, but version verification failed. Installed files may have changed; the running service has not been restarted. Check the installed version before restarting.\n\n%s",
		LangChinese:            "⚠️ npm 安装命令已完成，但版本校验失败。磁盘上的文件可能已更新，当前服务尚未重启。请先检查已安装版本，再决定是否重启。\n\n%s",
		LangTraditionalChinese: "⚠️ npm 安裝命令已完成，但版本驗證失敗。磁碟上的檔案可能已更新，目前服務尚未重新啟動。請先檢查已安裝版本，再決定是否重新啟動。\n\n%s",
		LangJapanese:           "⚠️ npm のインストールコマンドは完了しましたが、バージョン検証に失敗しました。インストール済みのファイルは変更されている可能性があります。実行中のサービスは再起動されていません。再起動前にインストール済みのバージョンを確認してください。\n\n%s",
		LangSpanish:            "⚠️ El comando npm de instalación terminó, pero falló la verificación de versión. Los archivos instalados pueden haber cambiado; el servicio en ejecución no se ha reiniciado. Comprueba la versión instalada antes de reiniciar.\n\n%s",
	},
	MsgUpgradeDevBuild: {
		LangEnglish:            "⚠️ Running a dev build — version check is not available. Please build from source or install a release version.",
		LangChinese:            "⚠️ 当前为开发版本，无法检查更新。请从源码构建或安装正式发布版本。",
		LangTraditionalChinese: "⚠️ 當前為開發版本，無法檢查更新。請從源碼構建或安裝正式發佈版本。",
		LangJapanese:           "⚠️ 開発ビルドのため、バージョン確認ができません。ソースからビルドするか、リリース版をインストールしてください。",
		LangSpanish:            "⚠️ Compilación de desarrollo — la verificación de versión no está disponible. Compile desde el código fuente o instale una versión publicada.",
	},
	MsgSetupOtherDirectory: {
		LangEnglish:            "Project %q uses %q. You are in %q. Run setup in the project directory or select a project with --project.",
		LangChinese:            "项目 %q 的目录是 %q，当前目录是 %q。请回到项目目录重试，或用 --project 明确指定项目。",
		LangTraditionalChinese: "專案 %q 的目錄是 %q，目前目錄是 %q。請回到專案目錄重試，或用 --project 明確指定專案。",
		LangJapanese:           "プロジェクト %q のディレクトリは %q です。現在のディレクトリは %q です。プロジェクトのディレクトリで再試行するか、--project で指定してください。",
		LangSpanish:            "El proyecto %q usa el directorio %q. Estás en %q. Vuelve al directorio del proyecto o elige uno con --project.",
	},
	MsgSetupDesktopCodex: {
		LangEnglish:            "On this Mac, open the Codex app or Codex in ChatGPT and sign in. No separate Codex CLI is required. Then retry `%s feishu setup` in this project.",
		LangChinese:            "请在这台 Mac 上打开 Codex 客户端或 ChatGPT 中的 Codex 并登录，无需另装 Codex CLI。然后回到项目目录重试 `%s feishu setup`。",
		LangTraditionalChinese: "請在這台 Mac 上開啟 Codex 桌面版或 ChatGPT 中的 Codex 並登入，無須另裝 Codex CLI。然後回到專案目錄重試 `%s feishu setup`。",
		LangJapanese:           "この Mac の Codex アプリまたは ChatGPT 内の Codex でログインしてください。Codex CLI を別途インストールする必要はありません。プロジェクトで `%s feishu setup` を再実行してください。",
		LangSpanish:            "En este Mac, abre la app de Codex o Codex en ChatGPT e inicia sesión. No necesitas instalar Codex CLI por separado. Vuelve a ejecutar `%s feishu setup` en el proyecto.",
	},
	MsgSetupCheckCodex: {
		LangEnglish:            "Check that Codex is installed and signed in, then retry setup.",
		LangChinese:            "请确认本机 Codex 已安装并登录，再重试安装。",
		LangTraditionalChinese: "請確認本機 Codex 已安裝並登入，再重試安裝。",
		LangJapanese:           "ローカルの Codex のインストールとログインを確認し、セットアップを再試行してください。",
		LangSpanish:            "Comprueba que Codex esté instalado y que hayas iniciado sesión. Luego, vuelve a intentar la configuración.",
	},
	MsgSetupScanProject: {
		LangEnglish:            "Connecting %s with Codex Full Access. Setup will start the background service.",
		LangChinese:            "即将以 Codex Full Access 连接项目 %s，扫码后自动启动后台服务。",
		LangTraditionalChinese: "即將以 Codex Full Access 連接專案 %s，掃碼後自動啟動背景服務。",
		LangJapanese:           "Codex Full Access で %s を接続します。スキャン後、バックグラウンドサービスを起動します。",
		LangSpanish:            "Se conectará %s con Codex Full Access. Al escanear se iniciará el servicio en segundo plano.",
	},
	MsgSetupRetryOwner: {
		LangEnglish:            "Bot saved. Could not verify the scanner yet. Retry setup in this project without scanning again.",
		LangChinese:            "机器人已保存，暂未核实扫码人。请在原项目里重试安装，无需重新扫码。",
		LangTraditionalChinese: "機器人已儲存，尚未核實掃碼者。請在原專案中重試安裝，無須重新掃碼。",
		LangJapanese:           "ボットを保存しました。本人確認が完了していません。再スキャンせず、同じプロジェクトでセットアップを再試行してください。",
		LangSpanish:            "Bot guardado. Aún no se pudo verificar quién escaneó el código. Reintenta la configuración en el mismo proyecto sin volver a escanear.",
	},
	MsgSetupMissingOwner: {
		LangEnglish:            "Bot saved in %s. The scanner’s identity could not be verified. Access remains closed and the service has not started.",
		LangChinese:            "机器人已保存到 %s。无法确认扫码人身份，使用权限保持关闭，后台服务尚未启动。",
		LangTraditionalChinese: "機器人已儲存到 %s。無法確認掃碼者身分，使用權限保持關閉，背景服務尚未啟動。",
		LangJapanese:           "ボットを %s に保存しました。本人確認ができなかったため、アクセスは無効でサービスは未起動です。",
		LangSpanish:            "Bot guardado en %s. No se pudo verificar quién escaneó el código. El acceso sigue cerrado y el servicio no se ha iniciado.",
	},
	MsgSetupServiceFailed: {
		LangEnglish:            "Bot saved in %s. Could not confirm the background connection. Keep this bot and check the service before retrying.",
		LangChinese:            "机器人已保存到 %s，暂时无法确认后台连接。请保留当前机器人，检查服务状态，无需重新扫码。",
		LangTraditionalChinese: "機器人已儲存到 %s，暫時無法確認背景連線。請保留目前的機器人，檢查服務狀態，無需重新掃碼。",
		LangJapanese:           "ボットを %s に保存しました。接続は未確認です。再スキャンせずにサービスの状態を確認してください。",
		LangSpanish:            "Bot guardado en %s. No se pudo confirmar la conexión. Comprueba el servicio sin volver a escanear.",
	},
	MsgSetupChatReady: {
		LangEnglish:            "Connected in the background. Open %s and send your first task.\n%s",
		LangChinese:            "后台已连接。打开「%s」私聊，直接交代第一件事。\n%s",
		LangTraditionalChinese: "背景服務已連接。開啟「%s」私訊，直接交辦第一個任務。\n%s",
		LangJapanese:           "接続しました。%s を開いて最初の依頼を送ってください。\n%s",
		LangSpanish:            "Conexión lista. Abre %s y envía tu primera tarea.\n%s",
	},
	MsgSetupGroupAccess: {
		LangEnglish:            "Only add the bot to trusted groups. Anyone there can mention it to run a task with recent context. Private access follows the app’s availability.",
		LangChinese:            "只加入可信的群。群成员 @ 机器人即可发起任务，近期讨论会发送给模型。私聊范围由飞书应用的可用范围决定。",
		LangTraditionalChinese: "只加入可信群組。成員 @ 機器人即可發起任務，近期討論會傳送給模型。私訊範圍依應用程式可用範圍而定。",
		LangJapanese:           "信頼できるグループにのみ追加してください。全員がメンションで依頼でき、直近の会話がモデルに送られます。個別チャットはアプリの公開範囲に従います。",
		LangSpanish:            "Añade el bot solo a grupos de confianza. Todos sus miembros pueden mencionarlo para enviar tareas con contexto reciente. Los mensajes privados dependen de la disponibilidad de la aplicación.",
	},
	MsgWebNotSupported: {
		LangEnglish:            "⚠️ Web admin is not available in this build. Rebuild without the `no_web` tag to enable it.",
		LangChinese:            "⚠️ 当前版本未包含 Web 管理后台。请去掉 `no_web` 标签重新编译以启用。",
		LangTraditionalChinese: "⚠️ 目前版本未包含 Web 管理後台。請移除 `no_web` 標籤重新編譯以啟用。",
		LangJapanese:           "⚠️ このビルドにはWeb管理画面が含まれていません。`no_web` タグなしで再ビルドしてください。",
		LangSpanish:            "⚠️ La administración web no está incluida en esta compilación. Recompile sin la etiqueta `no_web`.",
	},
	MsgWebNotEnabled: {
		LangEnglish:            "ℹ️ Web admin is not enabled.\n\nUse `/web setup` to configure and enable it.",
		LangChinese:            "ℹ️ Web 管理后台未启用。\n\n使用 `/web setup` 配置并启用。",
		LangTraditionalChinese: "ℹ️ Web 管理後台未啟用。\n\n使用 `/web setup` 設定並啟用。",
		LangJapanese:           "ℹ️ Web管理画面は有効になっていません。\n\n`/web setup` で設定して有効にしてください。",
		LangSpanish:            "ℹ️ La administración web no está habilitada.\n\nUsa `/web setup` para configurarla.",
	},
	MsgWebSetupSuccess: {
		LangEnglish: "✅ Web admin configured!\n\n" +
			"🌐 URL: %s\n🔑 Token: `%s`\n\n" +
			"Open the URL in your browser and use the token to log in.",
		LangChinese: "✅ Web 管理后台配置完成！\n\n" +
			"🌐 地址：%s\n🔑 令牌：`%s`\n\n" +
			"在浏览器打开地址，使用令牌登录。",
		LangTraditionalChinese: "✅ Web 管理後台設定完成！\n\n" +
			"🌐 網址：%s\n🔑 權杖：`%s`\n\n" +
			"在瀏覽器開啟網址，使用權杖登入。",
		LangJapanese: "✅ Web管理画面の設定が完了しました！\n\n" +
			"🌐 URL: %s\n🔑 トークン: `%s`\n\n" +
			"ブラウザでURLを開き、トークンでログインしてください。",
		LangSpanish: "✅ Administración web configurada!\n\n" +
			"🌐 URL: %s\n🔑 Token: `%s`\n\n" +
			"Abre la URL en tu navegador y usa el token para iniciar sesión.",
	},
	MsgWebNeedRestart: {
		LangEnglish:            "🔄 Restart the service with `/restart` to activate the web admin.",
		LangChinese:            "🔄 请使用 `/restart` 重启服务以激活 Web 管理后台。",
		LangTraditionalChinese: "🔄 請使用 `/restart` 重新啟動服務以啟動 Web 管理後台。",
		LangJapanese:           "🔄 `/restart` でサービスを再起動して、Web管理画面を有効にしてください。",
		LangSpanish:            "🔄 Reinicia el servicio con `/restart` para activar la administración web.",
	},
	MsgWebStatus: {
		LangEnglish:            "🌐 **Web Admin**\n\nURL: %s",
		LangChinese:            "🌐 **Web 管理后台**\n\n地址：%s",
		LangTraditionalChinese: "🌐 **Web 管理後台**\n\n網址：%s",
		LangJapanese:           "🌐 **Web管理画面**\n\nURL: %s",
		LangSpanish:            "🌐 **Administración Web**\n\nURL: %s",
	},
	MsgSetupToolsUnavailable: {
		LangEnglish:            "Official lark-cli is required for Codex on Lark, but setup could not verify it yet. Your bot config was saved (no need to scan again).",
		LangChinese:            "Codex on Lark 依赖官方 lark-cli，但当前尚未完成核验。机器人配置已保存（无需重新扫码）。",
		LangTraditionalChinese: "Codex on Lark 依賴官方 lark-cli，但目前尚未完成核驗。機器人設定已儲存（無須重新掃碼）。",
		LangJapanese:           "Codex on Lark には公式 lark-cli が必要ですが、まだ検証が完了していません。ボット設定は保存済みです（再スキャン不要）。",
		LangSpanish:            "Codex on Lark requiere lark-cli oficial, pero aún no se ha verificado. La configuración del bot se guardó (no hace falta volver a escanear).",
	},
	MsgAliasEmpty: {
		LangEnglish:            "No aliases configured. Use `/alias add <trigger> <command>` to create one.",
		LangChinese:            "暂无别名配置。使用 `/alias add <触发词> <命令>` 创建别名。",
		LangTraditionalChinese: "尚無別名配置。使用 `/alias add <觸發詞> <命令>` 建立別名。",
		LangJapanese:           "エイリアスは設定されていません。`/alias add <トリガー> <コマンド>` で作成してください。",
		LangSpanish:            "No hay alias configurados. Use `/alias add <trigger> <comando>` para crear uno.",
	},
	MsgAliasListHeader: {
		LangEnglish:            "📎 Aliases (%d)",
		LangChinese:            "📎 命令别名 (%d)",
		LangTraditionalChinese: "📎 命令別名 (%d)",
		LangJapanese:           "📎 エイリアス (%d)",
		LangSpanish:            "📎 Alias (%d)",
	},
	MsgAliasAdded: {
		LangEnglish:            "✅ Alias added: %s → %s",
		LangChinese:            "✅ 别名已添加：%s → %s",
		LangTraditionalChinese: "✅ 別名已新增：%s → %s",
		LangJapanese:           "✅ エイリアス追加：%s → %s",
		LangSpanish:            "✅ Alias añadido: %s → %s",
	},
	MsgAliasDeleted: {
		LangEnglish:            "✅ Alias removed: %s",
		LangChinese:            "✅ 别名已删除：%s",
		LangTraditionalChinese: "✅ 別名已刪除：%s",
		LangJapanese:           "✅ エイリアス削除：%s",
		LangSpanish:            "✅ Alias eliminado: %s",
	},
	MsgAliasNotFound: {
		LangEnglish:            "❌ Alias `%s` not found.",
		LangChinese:            "❌ 别名 `%s` 不存在。",
		LangTraditionalChinese: "❌ 別名 `%s` 不存在。",
		LangJapanese:           "❌ エイリアス `%s` が見つかりません。",
		LangSpanish:            "❌ Alias `%s` no encontrado.",
	},
	MsgAliasUsage: {
		LangEnglish:            "Usage:\n  `/alias` — list all aliases\n  `/alias add <trigger> <command>` — add alias\n  `/alias del <trigger>` — remove alias\n\nExample: `/alias add 帮助 /help`",
		LangChinese:            "用法：\n  `/alias` — 列出所有别名\n  `/alias add <触发词> <命令>` — 添加别名\n  `/alias del <触发词>` — 删除别名\n\n示例：`/alias add 帮助 /help`",
		LangTraditionalChinese: "用法：\n  `/alias` — 列出所有別名\n  `/alias add <觸發詞> <命令>` — 新增別名\n  `/alias del <觸發詞>` — 刪除別名\n\n範例：`/alias add 幫助 /help`",
		LangJapanese:           "使い方：\n  `/alias` — エイリアス一覧\n  `/alias add <トリガー> <コマンド>` — 追加\n  `/alias del <トリガー>` — 削除\n\n例: `/alias add ヘルプ /help`",
		LangSpanish:            "Uso:\n  `/alias` — listar aliases\n  `/alias add <trigger> <comando>` — añadir alias\n  `/alias del <trigger>` — eliminar alias\n\nEjemplo: `/alias add ayuda /help`",
	},
	MsgNewSessionCreated: {
		LangEnglish:            "✅ New session created",
		LangChinese:            "✅ 新会话已创建",
		LangTraditionalChinese: "✅ 新會話已建立",
		LangJapanese:           "✅ 新しいセッションを作成しました",
		LangSpanish:            "✅ Nueva sesión creada",
	},
	MsgSessionAutoResetIdle: {
		LangEnglish:            "⏰ Session auto-reset after %d minute(s) of inactivity.",
		LangChinese:            "⏰ 因空闲超过 %d 分钟，已自动切换到新会话。",
		LangTraditionalChinese: "⏰ 因閒置超過 %d 分鐘，已自動切換到新會話。",
		LangJapanese:           "⏰ %d 分以上操作がなかったため、新しいセッションに自動切り替えました。",
		LangSpanish:            "⏰ La sesión se reinició automáticamente tras %d minuto(s) de inactividad.",
	},
	MsgSessionClosingGraceful: {
		LangEnglish:            "⏳ Wrapping up your previous session (usually a few seconds, up to 2 minutes). Your new session will start automatically.",
		LangChinese:            "⏳ 正在结束上一个会话（通常几秒钟，最多2分钟）。新会话将自动启动。",
		LangTraditionalChinese: "⏳ 正在結束上一個會話（通常幾秒鐘，最多2分鐘）。新會話將自動啟動。",
		LangJapanese:           "⏳ 前のセッションを終了中です（通常は数秒、最大2分）。新しいセッションは自動的に開始されます。",
		LangSpanish:            "⏳ Cerrando la sesión anterior (normalmente unos segundos, hasta 2 minutos). La nueva sesión se iniciará automáticamente.",
	},
	MsgSessionCloseFailed: {
		LangEnglish:            "The previous agent process could not be confirmed stopped. Its conversation will not be resumed automatically.",
		LangChinese:            "未能确认上一个 Agent 进程已停止，将避免自动续接它的会话。",
		LangTraditionalChinese: "未能確認上一個 Agent 進程已停止，將避免自動續接它的會話。",
		LangJapanese:           "前の Agent プロセスの停止を確認できませんでした。その会話は自動で再開しません。",
		LangSpanish:            "No se pudo confirmar que el proceso anterior se detuvo. Su conversación no se reanudará automáticamente.",
	},
	MsgSessionResumeUnsafe: {
		LangEnglish:            "Starting a fresh agent conversation because the previous process could not be confirmed stopped.",
		LangChinese:            "由于未能确认旧进程已停止，本次将使用新的 Agent 会话。",
		LangTraditionalChinese: "由於未能確認舊進程已停止，本次將使用新的 Agent 會話。",
		LangJapanese:           "前のプロセスの停止を確認できないため、新しい Agent 会話を開始します。",
		LangSpanish:            "Se iniciará una conversación nueva porque no se pudo confirmar la detención del proceso anterior.",
	},
	MsgDeleteUsage: {
		LangEnglish:            "Usage: `/delete <number>` or `/delete 1,2,3` or `/delete 3-7` or `/delete 1,3-5,8`.\nUse `/list` to see session numbers.",
		LangChinese:            "用法：`/delete <序号>`，或 `/delete 1,2,3`，或 `/delete 3-7`，或 `/delete 1,3-5,8`。\n使用 `/list` 查看会话序号。",
		LangTraditionalChinese: "用法：`/delete <序號>`，或 `/delete 1,2,3`，或 `/delete 3-7`，或 `/delete 1,3-5,8`。\n使用 `/list` 查看會話序號。",
		LangJapanese:           "使い方：`/delete <番号>`、または `/delete 1,2,3`、または `/delete 3-7`、または `/delete 1,3-5,8`。\n`/list` で番号を確認できます。",
		LangSpanish:            "Uso: `/delete <número>` o `/delete 1,2,3` o `/delete 3-7` o `/delete 1,3-5,8`.\nUse `/list` para ver los números.",
	},
	MsgDeleteSuccess: {
		LangEnglish:            "🗑️ Session deleted: %s",
		LangChinese:            "🗑️ 会话已删除：%s",
		LangTraditionalChinese: "🗑️ 會話已刪除：%s",
		LangJapanese:           "🗑️ セッション削除：%s",
		LangSpanish:            "🗑️ Sesión eliminada: %s",
	},
	MsgSwitchSuccess: {
		LangEnglish:            "✅ Switched to: %s (%s, %d msgs)",
		LangChinese:            "✅ 已切换到：%s（%s，%d 条消息）",
		LangTraditionalChinese: "✅ 已切換到：%s（%s，%d 則訊息）",
		LangJapanese:           "✅ 切り替え：%s（%s、%d件）",
		LangSpanish:            "✅ Cambiado a: %s (%s, %d mensajes)",
	},
	MsgSwitchNoMatch: {
		LangEnglish:            "❌ No session matching %q",
		LangChinese:            "❌ 没有找到匹配 %q 的会话",
		LangTraditionalChinese: "❌ 沒有找到匹配 %q 的會話",
		LangJapanese:           "❌ %q に一致するセッションが見つかりません",
		LangSpanish:            "❌ No hay sesión que coincida con %q",
	},
	MsgSwitchNoSession: {
		LangEnglish:            "❌ No session #%d",
		LangChinese:            "❌ 没有第 %d 个会话",
		LangTraditionalChinese: "❌ 沒有第 %d 個會話",
		LangJapanese:           "❌ セッション #%d が見つかりません",
		LangSpanish:            "❌ No hay sesión #%d",
	},
	MsgCommandTimeout: {
		LangEnglish:            "⏰ Command timed out (60s): `%s`",
		LangChinese:            "⏰ 命令超时 (60秒): `%s`",
		LangTraditionalChinese: "⏰ 命令逾時 (60秒): `%s`",
		LangJapanese:           "⏰ コマンドがタイムアウトしました (60秒): `%s`",
		LangSpanish:            "⏰ Comando agotado (60s): `%s`",
	},
	MsgDeleteActiveDenied: {
		LangEnglish:            "❌ Cannot delete the currently active session. Switch to another session first.",
		LangChinese:            "❌ 不能删除当前活跃会话，请先切换到其他会话。",
		LangTraditionalChinese: "❌ 不能刪除當前活躍會話，請先切換到其他會話。",
		LangJapanese:           "❌ 現在アクティブなセッションは削除できません。先に別のセッションに切り替えてください。",
		LangSpanish:            "❌ No se puede eliminar la sesión activa. Cambie a otra sesión primero.",
	},
	MsgDeleteNotSupported: {
		LangEnglish:            "❌ This agent does not support session deletion.",
		LangChinese:            "❌ 当前 Agent 不支持删除会话。",
		LangTraditionalChinese: "❌ 當前 Agent 不支持刪除會話。",
		LangJapanese:           "❌ このエージェントはセッション削除をサポートしていません。",
		LangSpanish:            "❌ Este agente no admite la eliminación de sesiones.",
	},
	MsgDeleteModeTitle: {
		LangEnglish:            "Delete Sessions",
		LangChinese:            "删除会话",
		LangTraditionalChinese: "刪除會話",
		LangJapanese:           "セッション削除",
		LangSpanish:            "Eliminar sesiones",
	},
	MsgDeleteModeSelect: {
		LangEnglish:            "Select",
		LangChinese:            "选择",
		LangTraditionalChinese: "選擇",
		LangJapanese:           "選択",
		LangSpanish:            "Seleccionar",
	},
	MsgDeleteModeSelected: {
		LangEnglish:            "Selected",
		LangChinese:            "已选",
		LangTraditionalChinese: "已選",
		LangJapanese:           "選択済み",
		LangSpanish:            "Seleccionado",
	},
	MsgDeleteModeSelectedCount: {
		LangEnglish:            "%d selected",
		LangChinese:            "已选 %d 项",
		LangTraditionalChinese: "已選 %d 項",
		LangJapanese:           "%d 件を選択中",
		LangSpanish:            "%d seleccionadas",
	},
	MsgDeleteModeDeleteSelected: {
		LangEnglish:            "Delete Selected",
		LangChinese:            "删除已选",
		LangTraditionalChinese: "刪除已選",
		LangJapanese:           "選択項目を削除",
		LangSpanish:            "Eliminar seleccionadas",
	},
	MsgDeleteModeCancel: {
		LangEnglish:            "Cancel",
		LangChinese:            "取消",
		LangTraditionalChinese: "取消",
		LangJapanese:           "キャンセル",
		LangSpanish:            "Cancelar",
	},
	MsgDeleteModeConfirmTitle: {
		LangEnglish:            "Confirm Delete",
		LangChinese:            "确认删除",
		LangTraditionalChinese: "確認刪除",
		LangJapanese:           "削除確認",
		LangSpanish:            "Confirmar eliminación",
	},
	MsgDeleteModeConfirmButton: {
		LangEnglish:            "Confirm Delete",
		LangChinese:            "确认删除",
		LangTraditionalChinese: "確認刪除",
		LangJapanese:           "削除を確認",
		LangSpanish:            "Confirmar eliminación",
	},
	MsgDeleteModeBackButton: {
		LangEnglish:            "Back",
		LangChinese:            "返回继续选择",
		LangTraditionalChinese: "返回繼續選擇",
		LangJapanese:           "選択に戻る",
		LangSpanish:            "Volver",
	},
	MsgDeleteModeEmptySelection: {
		LangEnglish:            "Select at least one session.",
		LangChinese:            "请至少选择一个会话。",
		LangTraditionalChinese: "請至少選擇一個會話。",
		LangJapanese:           "少なくとも 1 つのセッションを選択してください。",
		LangSpanish:            "Seleccione al menos una sesión.",
	},
	MsgDeleteModeResultTitle: {
		LangEnglish:            "Delete Result",
		LangChinese:            "删除结果",
		LangTraditionalChinese: "刪除結果",
		LangJapanese:           "削除結果",
		LangSpanish:            "Resultado de eliminación",
	},
	MsgDeleteModeDeletingTitle: {
		LangEnglish:            "Deleting Sessions...",
		LangChinese:            "正在删除会话...",
		LangTraditionalChinese: "正在刪除會話...",
		LangJapanese:           "セッションを削除中...",
		LangSpanish:            "Eliminando sesiones...",
	},
	MsgDeleteModeDeletingBody: {
		LangEnglish:            "Deleting %d session(s), please wait...",
		LangChinese:            "正在删除 %d 个会话，请稍候...",
		LangTraditionalChinese: "正在刪除 %d 個會話，請稍候...",
		LangJapanese:           "%d 件のセッションを削除中、お待ちください...",
		LangSpanish:            "Eliminando %d sesión(es), por favor espere...",
	},
	MsgDeleteModeMissingSession: {
		LangEnglish:            "❌ Missing selected session: %s",
		LangChinese:            "❌ 已选会话不存在：%s",
		LangTraditionalChinese: "❌ 已選會話不存在：%s",
		LangJapanese:           "❌ 選択したセッションが見つかりません: %s",
		LangSpanish:            "❌ Falta la sesión seleccionada: %s",
	},
	MsgBannedWordBlocked: {
		LangEnglish:            "⚠️ Your message was blocked because it contains a prohibited word.",
		LangChinese:            "⚠️ 消息已被拦截，包含违禁词。",
		LangTraditionalChinese: "⚠️ 訊息已被攔截，包含違禁詞。",
		LangJapanese:           "⚠️ 禁止ワードが含まれているため、メッセージがブロックされました。",
		LangSpanish:            "⚠️ Su mensaje fue bloqueado porque contiene una palabra prohibida.",
	},
	MsgCommandDisabled: {
		LangEnglish:            "🚫 Command `%s` is disabled for this project.",
		LangChinese:            "🚫 命令 `%s` 在当前项目中已被禁用。",
		LangTraditionalChinese: "🚫 命令 `%s` 在當前專案中已被停用。",
		LangJapanese:           "🚫 コマンド `%s` はこのプロジェクトで無効化されています。",
		LangSpanish:            "🚫 El comando `%s` está deshabilitado para este proyecto.",
	},
	MsgAdminRequired: {
		LangEnglish:            "🔒 Command `%s` requires admin privilege. Set `admin_from` in config to authorize users.",
		LangChinese:            "🔒 命令 `%s` 需要管理员权限。请在配置中设置 `admin_from` 来授权用户。",
		LangTraditionalChinese: "🔒 命令 `%s` 需要管理員權限。請在配置中設定 `admin_from` 來授權使用者。",
		LangJapanese:           "🔒 コマンド `%s` には管理者権限が必要です。設定で `admin_from` を設定してユーザーを承認してください。",
		LangSpanish:            "🔒 El comando `%s` requiere privilegios de administrador. Configure `admin_from` en la configuración.",
	},
	MsgRateLimited: {
		LangEnglish:            "⏳ You are sending messages too fast. Please wait a moment.",
		LangChinese:            "⏳ 消息发送过快，请稍后再试。",
		LangTraditionalChinese: "⏳ 訊息發送過快，請稍後再試。",
		LangJapanese:           "⏳ メッセージの送信が速すぎます。しばらくお待ちください。",
		LangSpanish:            "⏳ Estás enviando mensajes demasiado rápido. Espera un momento.",
	},
	MsgPsSent: {
		LangEnglish:            "✅ P.S. delivered.",
		LangChinese:            "✅ P.S. 已送达。",
		LangTraditionalChinese: "✅ P.S. 已送達。",
		LangJapanese:           "✅ P.S. を送信しました。",
		LangSpanish:            "✅ P.S. entregado.",
	},
	MsgPsSendFailed: {
		LangEnglish:            "❌ Failed to deliver P.S.",
		LangChinese:            "❌ P.S. 发送失败。",
		LangTraditionalChinese: "❌ P.S. 傳送失敗。",
		LangJapanese:           "❌ P.S. の送信に失敗しました。",
		LangSpanish:            "❌ Error al entregar el P.S.",
	},
	MsgPsEmpty: {
		LangEnglish:            "Usage: `/ps <message>`",
		LangChinese:            "用法：`/ps <消息>`",
		LangTraditionalChinese: "用法：`/ps <訊息>`",
		LangJapanese:           "使い方：`/ps <メッセージ>`",
		LangSpanish:            "Uso: `/ps <mensaje>`",
	},
	MsgPsNoSession: {
		LangEnglish:            "No task is currently running.",
		LangChinese:            "当前没有正在执行的任务。",
		LangTraditionalChinese: "目前沒有正在執行的任務。",
		LangJapanese:           "現在実行中のタスクはありません。",
		LangSpanish:            "No hay ninguna tarea en ejecución.",
	},
	MsgSteered: {
		LangEnglish:            "↪️ Added to the current task.",
		LangChinese:            "↪️ 已并入当前任务。",
		LangTraditionalChinese: "↪️ 已併入目前任務。",
		LangJapanese:           "↪️ 現在のタスクに追加しました。",
		LangSpanish:            "↪️ Añadido a la tarea en curso.",
	},
	MsgSteerPending: {
		LangEnglish:            "⏳ Message received. Waiting for the current task to start before adding it.",
		LangChinese:            "⏳ 补充消息已收到，等待当前任务启动后追加。",
		LangTraditionalChinese: "⏳ 已收到補充訊息，等待目前任務啟動後追加。",
		LangJapanese:           "⏳ 補足メッセージを受信しました。現在のタスクの開始後に追加します。",
		LangSpanish:            "⏳ Mensaje recibido. Se añadirá cuando se inicie la tarea actual.",
	},
	MsgSteerUnsupportedBackend: {
		LangEnglish:            "❌ This agent backend cannot add input to a running turn. Native steering for Codex requires `backend = \"app_server\"` in [projects.agent.options]; otherwise wait for the current task to finish and send a normal message.",
		LangChinese:            "❌ 当前 Agent 后端不支持向进行中的回合追加内容。Codex 的原生 steer 需要在 [projects.agent.options] 中设置 `backend = \"app_server\"`；否则请等当前任务结束后作为普通消息发送。",
		LangTraditionalChinese: "❌ 目前 Agent 後端不支援向進行中的回合追加內容。Codex 的原生 steer 需要在 [projects.agent.options] 中設定 `backend = \"app_server\"`；否則請等目前任務結束後以一般訊息傳送。",
		LangJapanese:           "❌ このエージェントバックエンドは実行中のターンへの入力追加に対応していません。Codex のネイティブ steer には [projects.agent.options] で `backend = \"app_server\"` の設定が必要です。設定しない場合は、現在のタスク終了後に通常メッセージとして送信してください。",
		LangSpanish:            "❌ Este backend del agente no puede añadir entrada a un turno en ejecución. El steering nativo de Codex requiere `backend = \"app_server\"` en [projects.agent.options]; de lo contrario, espera a que termine la tarea actual y envía un mensaje normal.",
	},
	MsgSteerTurnGone: {
		LangEnglish:            "⚠️ The running turn just ended, so your addition was not delivered. Please send it as a normal message.",
		LangChinese:            "⚠️ 进行中的回合刚刚结束，补充内容未送达。请作为普通消息重新发送。",
		LangTraditionalChinese: "⚠️ 進行中的回合剛剛結束，補充內容未送達。請以一般訊息重新傳送。",
		LangJapanese:           "⚠️ 実行中のターンがちょうど終了したため、追加内容は届いていません。通常メッセージとして再送信してください。",
		LangSpanish:            "⚠️ El turno en ejecución acaba de terminar, por lo que tu añadido no se entregó. Envíalo como mensaje normal.",
	},
	MsgSteerOutcomeUnknown: {
		LangEnglish:            "⚠️ Could not confirm whether your addition reached the current turn (request timed out). It was NOT re-queued to avoid duplicates — check the upcoming output before resending.",
		LangChinese:            "⚠️ 无法确认补充内容是否已并入当前回合（请求超时）。为避免重复投递，消息未自动排队；请先观察后续输出再决定是否重发。",
		LangTraditionalChinese: "⚠️ 無法確認補充內容是否已併入目前回合（請求逾時）。為避免重複投遞，訊息未自動排隊；請先觀察後續輸出再決定是否重發。",
		LangJapanese:           "⚠️ 追加内容が現在のターンに反映されたか確認できませんでした（リクエストタイムアウト）。重複を避けるため再キューはしていません。今後の出力を確認してから再送信してください。",
		LangSpanish:            "⚠️ No se pudo confirmar si tu añadido llegó al turno actual (tiempo de espera agotado). NO se volvió a encolar para evitar duplicados; revisa la próxima salida antes de reenviar.",
	},
	MsgSteerMergedCompleted: {
		LangEnglish:            "↪️ Your addition was accepted just as the task finished — see the answer above.",
		LangChinese:            "↪️ 补充内容已被接受，但任务恰好完成，请查看上方回答。",
		LangTraditionalChinese: "↪️ 補充內容已被接受，但任務恰好完成，請查看上方回答。",
		LangJapanese:           "↪️ 追加内容は受け付けられましたが、タスクがちょうど完了しました。上の回答をご覧ください。",
		LangSpanish:            "↪️ Tu añadido fue aceptado justo cuando la tarea terminó; consulta la respuesta anterior.",
	},
	MsgCompletionNotification: {
		LangEnglish:            "✅ Completed: %s",
		LangChinese:            "✅ 已完成：%s",
		LangTraditionalChinese: "✅ 已完成：%s",
		LangJapanese:           "✅ 完了しました：%s",
		LangSpanish:            "✅ Completado: %s",
	},
	MsgCompletionOpenConversation: {
		LangEnglish:            "Open the original conversation:",
		LangChinese:            "点击回到原对话：",
		LangTraditionalChinese: "點擊回到原對話：",
		LangJapanese:           "元の会話を開く：",
		LangSpanish:            "Abre la conversación original:",
	},
	MsgUpdateNoticeAvailable: {
		LangEnglish:            "📦 codex-on-lark %s is available on the %s channel (you are on %s). Reply “update” to review the exact release plan before installing.",
		LangChinese:            "📦 codex-on-lark %s 已在 %s 通道发布（当前版本 %s）。回复「更新」可先查看精确 Release 计划，再确认安装。",
		LangTraditionalChinese: "📦 codex-on-lark %s 已在 %s 通道發布（目前版本 %s）。回覆「更新」可先查看精確 Release 計畫，再確認安裝。",
		LangJapanese:           "📦 codex-on-lark %s が %s チャンネルで利用できます（現在のバージョン %s）。「update」と返信すると、正確なリリースプランを確認してからインストールできます。",
		LangSpanish:            "📦 codex-on-lark %s está disponible en el canal %s (versión actual %s). Responde “update” para revisar el plan exacto antes de instalar.",
	},
	MsgUpdateNoticeAvailableAction: {
		LangEnglish:            "📦 codex-on-lark %s is available on the %s channel (you are on %s).",
		LangChinese:            "📦 codex-on-lark %s 已在 %s 通道发布（当前版本 %s）。",
		LangTraditionalChinese: "📦 codex-on-lark %s 已在 %s 通道發布（目前版本 %s）。",
		LangJapanese:           "📦 codex-on-lark %s が %s チャンネルで利用できます（現在のバージョン %s）。",
		LangSpanish:            "📦 codex-on-lark %s está disponible en el canal %s (versión actual %s).",
	},
	MsgUpdateBtnNow: {
		LangEnglish:            "Review update",
		LangChinese:            "查看更新",
		LangTraditionalChinese: "查看更新",
		LangJapanese:           "更新を確認",
		LangSpanish:            "Revisar actualización",
	},
	MsgUpdateBtnDirect: {
		LangEnglish:            "Update now",
		LangChinese:            "直接更新",
		LangTraditionalChinese: "直接更新",
		LangJapanese:           "今すぐ更新",
		LangSpanish:            "Actualizar ahora",
	},
	MsgUpdateHintReplyUpdate: {
		LangEnglish:            "or reply “update” to review the update",
		LangChinese:            "也可以回复「更新」查看",
		LangTraditionalChinese: "也可以回覆「更新」查看",
		LangJapanese:           "「update」と返信して更新内容を確認できます",
		LangSpanish:            "o responde “update” para revisar la actualización",
	},
	MsgUpdateHintReplyConfirm: {
		LangEnglish:            "or just reply “confirm”",
		LangChinese:            "也可以直接回复「确认」",
		LangTraditionalChinese: "也可以直接回覆「確認」",
		LangJapanese:           "「confirm」と返信するだけでもインストールできます",
		LangSpanish:            "o simplemente responde “confirm”",
	},
	MsgUpdateBtnChangelog: {
		LangEnglish:            "What's new",
		LangChinese:            "查看变更",
		LangTraditionalChinese: "查看變更",
		LangJapanese:           "更新内容",
		LangSpanish:            "Novedades",
	},
	MsgFeedbackUsage: {
		LangEnglish:            "\U0001F4EE Submit a bounded, redacted report for any problem or wish:\n`/feedback <describe it>`\nThe explicit command submits immediately. Recent errors and unsupported config keys are attached automatically; no preview, second confirmation, or GitHub account is needed.",
		LangChinese:            "\U0001F4EE 直接提交使用中的问题或想要的能力：\n`/feedback <描述>`\n这条明确命令会立即提交有界、脱敏的报告。最近的错误和不支持的配置项会自动附上，无需预览、二次确认或 GitHub 账号。",
		LangTraditionalChinese: "\U0001F4EE 直接提交使用中的問題或想要的能力：\n`/feedback <描述>`\n這條明確命令會立即提交有界、去敏的報告。最近的錯誤和不支援的設定項會自動附上，無需預覽、二次確認或 GitHub 帳號。",
		LangJapanese:           "\U0001F4EE 問題や要望を、範囲制限・マスキング済みのレポートとして直接送信します：\n`/feedback <内容を記述>`\nこの明示的なコマンドで直ちに送信されます。直近のエラーや未対応キーは自動添付され、プレビュー、再確認、GitHub アカウントは不要です。",
		LangSpanish:            "\U0001F4EE Envía directamente un informe acotado y redactado sobre cualquier problema o deseo:\n`/feedback <descríbelo>`\nEl comando explícito lo envía de inmediato. Los errores recientes y las claves no admitidas se adjuntan automáticamente; no hacen falta vista previa, segunda confirmación ni cuenta de GitHub.",
	},
	MsgFeedbackPendingMissing: {
		LangEnglish:            "This prepared feedback action is no longer available. Trigger Feedback again.",
		LangChinese:            "这次预备反馈操作已不可用，请重新触发 Feedback。",
		LangTraditionalChinese: "這次預備回饋操作已不可用，請重新觸發 Feedback。",
		LangJapanese:           "準備済みのフィードバック操作は使用できなくなりました。もう一度 Feedback を実行してください。",
		LangSpanish:            "Esta acción de feedback preparada ya no está disponible. Vuelve a activar Feedback.",
	},
	MsgFeedbackAskTitle: {
		LangEnglish:            "Report to the author?",
		LangChinese:            "要反馈给作者吗？",
		LangTraditionalChinese: "要回饋給作者嗎？",
		LangJapanese:           "作者に報告しますか？",
		LangSpanish:            "\u00bfInformar al autor?",
	},
	MsgFeedbackBtnSubmit: {
		LangEnglish:            "Report to author",
		LangChinese:            "反馈给作者",
		LangTraditionalChinese: "回饋給作者",
		LangJapanese:           "作者に報告",
		LangSpanish:            "Informar al autor",
	},
	MsgFeedbackSubmitted: {
		LangEnglish:            "Submission succeeded",
		LangChinese:            "提交成功",
		LangTraditionalChinese: "提交成功",
		LangJapanese:           "送信成功",
		LangSpanish:            "Envío correcto",
	},
	MsgFeedbackSubmitFailed: {
		LangEnglish:            "Submission failed",
		LangChinese:            "提交失败",
		LangTraditionalChinese: "提交失敗",
		LangJapanese:           "送信失敗",
		LangSpanish:            "Error al enviar",
	},
	MsgFeedbackDisabled: {
		LangEnglish:            "The feedback channel is disabled in this deployment ([feedback] in config.toml).",
		LangChinese:            "当前部署已关闭反馈通道（config.toml 的 [feedback] 段）。",
		LangTraditionalChinese: "目前部署已關閉回饋通道（config.toml 的 [feedback] 段）。",
		LangJapanese:           "このデプロイではフィードバックチャネルが無効になっています（config.toml の [feedback]）。",
		LangSpanish:            "El canal de feedback está deshabilitado en este despliegue ([feedback] en config.toml).",
	},
	MsgFeedbackHint: {
		LangEnglish:            "\U0001F4A1 Report this problem or a missing capability with `/feedback <describe it>`; it submits a bounded, redacted diagnostic report directly to the author.",
		LangChinese:            "\U0001F4A1 要反馈当前问题或缺失能力，可发送 `/feedback <描述>`；它会直接向作者提交有界、脱敏的诊断报告。",
		LangTraditionalChinese: "\U0001F4A1 要回饋目前問題或缺失能力，可傳送 `/feedback <描述>`；它會直接向作者提交有界、去敏的診斷報告。",
		LangJapanese:           "\U0001F4A1 この問題や不足している機能は `/feedback <内容>` で報告できます。範囲制限・マスキング済みの診断レポートが作者へ直接送信されます。",
		LangSpanish:            "\U0001F4A1 Informa de este problema o de una capacidad ausente con `/feedback <descríbela>`; enviará directamente al autor un informe de diagnóstico acotado y redactado.",
	},
	MsgFeedbackOfferSubmit: {
		LangEnglish:            "Send `/feedback submit-token %s` to submit this prepared, redacted diagnostic report.",
		LangChinese:            "发送 `/feedback submit-token %s`，即可提交这份已准备并脱敏的诊断报告。",
		LangTraditionalChinese: "傳送 `/feedback submit-token %s`，即可提交這份已準備並去敏的診斷報告。",
		LangJapanese:           "`/feedback submit-token %s` を送信すると、準備済み・マスキング済みの診断レポートを提出します。",
		LangSpanish:            "Envía `/feedback submit-token %s` para remitir este informe de diagnóstico preparado y redactado.",
	},
	MsgWhoamiTitle: {
		LangEnglish:            "🪪 **Your Identity**",
		LangChinese:            "🪪 **你的身份信息**",
		LangTraditionalChinese: "🪪 **你的身分資訊**",
		LangJapanese:           "🪪 **あなたの身元情報**",
		LangSpanish:            "🪪 **Tu identidad**",
	},
	MsgWhoamiCardTitle: {
		LangEnglish:            "Your Identity",
		LangChinese:            "你的身份信息",
		LangTraditionalChinese: "你的身分資訊",
		LangJapanese:           "あなたの身元情報",
		LangSpanish:            "Tu identidad",
	},
	MsgWhoamiName: {
		LangEnglish:            "Name",
		LangChinese:            "名称",
		LangTraditionalChinese: "名稱",
		LangJapanese:           "名前",
		LangSpanish:            "Nombre",
	},
	MsgWhoamiPlatform: {
		LangEnglish:            "Platform",
		LangChinese:            "平台",
		LangTraditionalChinese: "平台",
		LangJapanese:           "プラットフォーム",
		LangSpanish:            "Plataforma",
	},
	MsgWhoamiUsage: {
		LangEnglish:            "💡 Use the `User ID` above for `allow_from` and `admin_from` in your `config.toml`.",
		LangChinese:            "💡 可将上方 `User ID` 填入 `config.toml` 的 `allow_from` 或 `admin_from` 中。",
		LangTraditionalChinese: "💡 可將上方 `User ID` 填入 `config.toml` 的 `allow_from` 或 `admin_from` 中。",
		LangJapanese:           "💡 上記の `User ID` を `config.toml` の `allow_from` や `admin_from` に設定してください。",
		LangSpanish:            "💡 Usa el `User ID` de arriba para `allow_from` y `admin_from` en tu `config.toml`.",
	},
	MsgRelayNoBinding: {
		LangEnglish: "No relay binding in this chat.\nUse `/bind <project>` to bind another bot.\nThe <project> is the project name from your config.toml.",
		LangChinese: "当前群聊没有中继绑定。\n使用 `/bind <项目名>` 绑定另一个机器人。\n<项目名> 是 config.toml 中 [[projects]] 的 name 字段。",
	},
	MsgRelayBound: {
		LangEnglish: "Current relay binding: %s",
		LangChinese: "当前中继绑定: %s",
	},
	MsgRelayUsage: {
		LangEnglish: "Usage:\n  /bind <project>  — bind with another bot in this group\n  /bind remove     — remove binding\n  /bind            — show current binding\n\n<project> is the project name from config.toml [[projects]].",
		LangChinese: "用法:\n  /bind <项目名>  — 绑定群聊中的另一个机器人\n  /bind remove    — 解除绑定\n  /bind           — 查看当前绑定\n\n<项目名> 是 config.toml 中 [[projects]] 的 name 字段。",
	},
	MsgRelayNotAvailable: {
		LangEnglish: "Relay is not available. Make sure you have multiple projects configured.",
		LangChinese: "中继功能不可用。请确保配置了多个项目。",
	},
	MsgRelayUnbound: {
		LangEnglish: "Relay binding removed.",
		LangChinese: "中继绑定已解除。",
	},
	MsgRelayBindSelf: {
		LangEnglish: "Cannot bind to yourself. Specify a different project.",
		LangChinese: "不能绑定自己，请指定另一个项目。",
	},
	MsgRelayNotFound: {
		LangEnglish: "Project %q not found. Available projects: %s",
		LangChinese: "项目 %q 不存在。可用的项目: %s",
	},
	MsgRelayNoTarget: {
		LangEnglish: "Project %q not found. No other projects are configured.",
		LangChinese: "项目 %q 不存在。没有配置其他项目。",
	},
	MsgRelayBindRemoved: {
		LangEnglish:            "✅ Removed %s from binding",
		LangChinese:            "✅ 已从绑定中移除 %s",
		LangTraditionalChinese: "✅ 已從綁定中移除 %s",
		LangJapanese:           "✅ %s をバインドから削除しました",
		LangSpanish:            "✅ Eliminado %s del enlace",
	},
	MsgRelayBindNotFound: {
		LangEnglish:            "❌ %s is not bound or binding does not exist",
		LangChinese:            "❌ %s 未绑定或绑定不存在",
		LangTraditionalChinese: "❌ %s 未綁定或綁定不存在",
		LangJapanese:           "❌ %s はバインドされていないか、バインドが存在しません",
		LangSpanish:            "❌ %s no está vinculado o el enlace no existe",
	},
	MsgRelayBindSuccess: {
		LangEnglish:            "✅ Bind successful! Current group bound: %s\n\nYou can now ask this bot to communicate with %s.\nExample: \"Ask %s about ...\"",
		LangChinese:            "✅ 绑定成功！当前群组已绑定: %s\n\n你现在可以让本机器人去询问 %s。\n示例：\"帮我问一下 %s ...\"",
		LangTraditionalChinese: "✅ 綁定成功！當前群組已綁定: %s\n\n你現在可以讓本機器人去詢問 %s。\n示例：\"幫我問一下 %s ...\"",
		LangJapanese:           "✅ バインド成功！現在のグループ: %s\n\nこのボットに %s への問い合わせを依頼できます。\n例：「%s に...を聞いて」",
		LangSpanish:            "✅ ¡Enlace exitoso! Grupo actual: %s\n\nAhora puede pedir a este bot que consulte a %s.\nEjemplo: \"Pregunta a %s sobre ...\"",
	},
	MsgRelaySetupHint: {
		LangEnglish:            "\n\n⚠️ This agent does not auto-inject codex-on-lark instructions.\nPlease run `/bind setup` or `/cron setup` to write instructions to %s.",
		LangChinese:            "\n\n⚠️ 当前 agent 不会自动注入 codex-on-lark 指令。\n请运行 `/bind setup` 或 `/cron setup` 将指令写入 %s。",
		LangTraditionalChinese: "\n\n⚠️ 當前 agent 不會自動注入 codex-on-lark 指令。\n請執行 `/bind setup` 或 `/cron setup` 將指令寫入 %s。",
		LangJapanese:           "\n\n⚠️ このエージェントは codex-on-lark の指示を自動注入しません。\n`/bind setup` または `/cron setup` を実行して %s に指示を書き込んでください。",
		LangSpanish:            "\n\n⚠️ Este agente no inyecta automáticamente las instrucciones de codex-on-lark.\nEjecute `/bind setup` o `/cron setup` para escribirlas en %s.",
	},
	MsgRelaySetupOK: {
		LangEnglish:            "✅ codex-on-lark instructions written to %s\nThe agent can now use relay, cron, and attachment send-back.",
		LangChinese:            "✅ codex-on-lark 指令已写入 %s\nagent 现在可以使用中继、定时任务和附件回传功能了。",
		LangTraditionalChinese: "✅ codex-on-lark 指令已寫入 %s\nagent 現在可以使用中繼、定時任務和附件回傳功能了。",
		LangJapanese:           "✅ codex-on-lark の指示を %s に書き込みました。\nエージェントがリレー、cron、添付ファイル返送を使えるようになりました。",
		LangSpanish:            "✅ Instrucciones de codex-on-lark escritas en %s\nEl agente ahora puede usar relay, cron y reenvío de adjuntos.",
	},
	MsgRelaySetupExists: {
		LangEnglish:            "ℹ️ codex-on-lark instructions already exist in %s — no changes made.",
		LangChinese:            "ℹ️ codex-on-lark 指令已存在于 %s 中，无需重复写入。",
		LangTraditionalChinese: "ℹ️ codex-on-lark 指令已存在於 %s 中，無需重複寫入。",
		LangJapanese:           "ℹ️ codex-on-lark の指示は既に %s に存在します。変更はありません。",
		LangSpanish:            "ℹ️ Las instrucciones de codex-on-lark ya existen en %s — sin cambios.",
	},
	MsgRelaySetupNoMemory: {
		LangEnglish:            "❌ This agent does not support instruction files.",
		LangChinese:            "❌ 当前 agent 不支持指令文件。",
		LangTraditionalChinese: "❌ 當前 agent 不支持指令檔案。",
		LangJapanese:           "❌ このエージェントは指示ファイルをサポートしていません。",
		LangSpanish:            "❌ Este agente no soporta archivos de instrucciones.",
	},
	MsgSetupNative: {
		LangEnglish:            "✅ This agent natively supports codex-on-lark instructions — no setup needed.",
		LangChinese:            "✅ 当前 agent 已原生支持 codex-on-lark 指令，无需额外配置。",
		LangTraditionalChinese: "✅ 當前 agent 已原生支持 codex-on-lark 指令，無需額外配置。",
		LangJapanese:           "✅ このエージェントは codex-on-lark の指示をネイティブサポートしています。セットアップ不要です。",
		LangSpanish:            "✅ Este agente soporta nativamente las instrucciones de codex-on-lark — no se necesita configuración.",
	},
	MsgCronSetupOK: {
		LangEnglish:            "✅ codex-on-lark instructions written to %s\nThe agent can now use relay, cron, and attachment send-back.",
		LangChinese:            "✅ codex-on-lark 指令已写入 %s\nagent 现在可以使用中继、定时任务和附件回传功能了。",
		LangTraditionalChinese: "✅ codex-on-lark 指令已寫入 %s\nagent 現在可以使用中繼、定時任務和附件回傳功能了。",
		LangJapanese:           "✅ codex-on-lark の指示を %s に書き込みました。\nエージェントがリレー、cron、添付ファイル返送を使えるようになりました。",
		LangSpanish:            "✅ Instrucciones de codex-on-lark escritas en %s\nEl agente ahora puede usar relay, cron y reenvío de adjuntos.",
	},
	MsgSearchUsage: {
		LangEnglish:            "Usage: /search <keyword>\nSearch sessions by name or ID.",
		LangChinese:            "用法: /search <关键词>\n搜索会话名称或 ID。",
		LangTraditionalChinese: "用法: /search <關鍵詞>\n搜尋會話名稱或 ID。",
		LangJapanese:           "使い方: /search <キーワード>\nセッション名またはIDで検索。",
		LangSpanish:            "Uso: /search <palabra_clave>\nBuscar sesiones por nombre o ID.",
	},
	MsgSearchError: {
		LangEnglish:            "❌ Search error: %v",
		LangChinese:            "❌ 搜索失败: %v",
		LangTraditionalChinese: "❌ 搜尋失敗: %v",
		LangJapanese:           "❌ 検索エラー: %v",
		LangSpanish:            "❌ Error de búsqueda: %v",
	},
	MsgSearchNoResult: {
		LangEnglish:            "No sessions found matching %q",
		LangChinese:            "没有找到匹配 %q 的会话",
		LangTraditionalChinese: "沒有找到匹配 %q 的會話",
		LangJapanese:           "%q に一致するセッションが見つかりません",
		LangSpanish:            "No se encontraron sesiones que coincidan con %q",
	},
	MsgSearchResult: {
		LangEnglish:            "🔍 Found %d session(s) matching %q:",
		LangChinese:            "🔍 找到 %d 个匹配 %q 的会话:",
		LangTraditionalChinese: "🔍 找到 %d 個匹配 %q 的會話:",
		LangJapanese:           "🔍 %q に一致する %d 件のセッション:",
		LangSpanish:            "🔍 Se encontraron %d sesiones que coinciden con %q:",
	},
	MsgSearchHint: {
		LangEnglish:            "Use /switch <id> to switch to a session.",
		LangChinese:            "使用 /switch <id> 切换到对应会话。",
		LangTraditionalChinese: "使用 /switch <id> 切換到對應會話。",
		LangJapanese:           "/switch <id> でセッションを切り替え。",
		LangSpanish:            "Usa /switch <id> para cambiar a una sesión.",
	},
	// Builtin command descriptions
	MsgBuiltinCmdNew: {
		LangEnglish:            "Start a new session, optional first prompt: [prompt]",
		LangChinese:            "创建新会话，可选首个问题: [问题]",
		LangTraditionalChinese: "建立新會話，可選第一個問題: [問題]",
		LangJapanese:           "新しいセッションを開始、任意の最初のプロンプト: [プロンプト]",
		LangSpanish:            "Iniciar una sesión, primer mensaje opcional: [mensaje]",
	},
	MsgBuiltinCmdList: {
		LangEnglish:            "List agent sessions",
		LangChinese:            "列出 Agent 会话列表",
		LangTraditionalChinese: "列出 Agent 會話列表",
		LangJapanese:           "エージェントセッション一覧",
		LangSpanish:            "Listar sesiones del agente",
	},
	MsgBuiltinCmdSearch: {
		LangEnglish:            "Search sessions by name or ID, arg: <keyword>",
		LangChinese:            "搜索会话名称或 ID，参数: <关键词>",
		LangTraditionalChinese: "搜尋會話名稱或 ID，參數: <關鍵詞>",
		LangJapanese:           "セッションを名前またはIDで検索、引数: <キーワード>",
		LangSpanish:            "Buscar sesiones por nombre o ID, arg: <palabra_clave>",
	},
	MsgBuiltinCmdSwitch: {
		LangEnglish:            "Resume a session by its list number, arg: <number>",
		LangChinese:            "按列表序号切换会话，参数: <序号>",
		LangTraditionalChinese: "按列表序號切換會話，參數: <序號>",
		LangJapanese:           "リスト番号でセッションを切り替え、引数: <番号>",
		LangSpanish:            "Reanudar sesión por su número en la lista, arg: <número>",
	},
	MsgBuiltinCmdDelete: {
		LangEnglish:            "Delete session(s) by list number, args: <number> | 1,2,3 | 3-7 | 1,3-5,8",
		LangChinese:            "按列表序号删除会话，参数: <序号> | 1,2,3 | 3-7 | 1,3-5,8",
		LangTraditionalChinese: "按列表序號刪除會話，參數: <序號> | 1,2,3 | 3-7 | 1,3-5,8",
		LangJapanese:           "リスト番号でセッションを削除、引数: <番号> | 1,2,3 | 3-7 | 1,3-5,8",
		LangSpanish:            "Eliminar sesión(es) por número de lista, args: <número> | 1,2,3 | 3-7 | 1,3-5,8",
	},
	MsgBuiltinCmdName: {
		LangEnglish:            "Name a session for easy identification, arg: [number] <text>",
		LangChinese:            "给会话命名，方便识别，参数: [序号] <名称>",
		LangTraditionalChinese: "為會話命名，方便辨識，參數: [序號] <名稱>",
		LangJapanese:           "セッションに名前を付ける、引数: [番号] <名前>",
		LangSpanish:            "Nombrar una sesión para fácil identificación, arg: [número] <texto>",
	},
	MsgBuiltinCmdCurrent: {
		LangEnglish:            "Show current active session",
		LangChinese:            "查看当前活跃会话",
		LangTraditionalChinese: "查看當前活躍會話",
		LangJapanese:           "現在のアクティブセッションを表示",
		LangSpanish:            "Mostrar sesión activa actual",
	},
	MsgBuiltinCmdHistory: {
		LangEnglish:            "Show last n messages, arg: [n] (default 10)",
		LangChinese:            "查看最近 n 条消息，参数: [n]（默认 10）",
		LangTraditionalChinese: "查看最近 n 條訊息，參數: [n]（預設 10）",
		LangJapanese:           "直近 n 件のメッセージを表示、引数: [n]（デフォルト 10）",
		LangSpanish:            "Mostrar últimos n mensajes, arg: [n] (por defecto 10)",
	},
	MsgBuiltinCmdProvider: {
		LangEnglish:            "Manage API providers, arg: [list|add|remove|switch|clear]",
		LangChinese:            "管理 API Provider，参数: [list|add|remove|switch|clear]",
		LangTraditionalChinese: "管理 API Provider，參數: [list|add|remove|switch|clear]",
		LangJapanese:           "API プロバイダ管理、引数: [list|add|remove|switch|clear]",
		LangSpanish:            "Gestionar proveedores API, arg: [list|add|remove|switch|clear]",
	},
	MsgBuiltinCmdMemory: {
		LangEnglish:            "View/edit agent memory files, arg: [add|global|global add]",
		LangChinese:            "查看/编辑 Agent 记忆文件，参数: [add|global|global add]",
		LangTraditionalChinese: "查看/編輯 Agent 記憶檔案，參數: [add|global|global add]",
		LangJapanese:           "エージェントメモリの表示/編集、引数: [add|global|global add]",
		LangSpanish:            "Ver/editar archivos de memoria del agente, arg: [add|global|global add]",
	},
	MsgBuiltinCmdAllow: {
		LangEnglish:            "Pre-allow a tool (next session), arg: <tool>",
		LangChinese:            "预授权工具（下次会话生效），参数: <工具名>",
		LangTraditionalChinese: "預授權工具（下次會話生效），參數: <工具名>",
		LangJapanese:           "ツールを事前許可（次のセッションで有効）、引数: <ツール>",
		LangSpanish:            "Pre-autorizar herramienta (próxima sesión), arg: <herramienta>",
	},
	MsgBuiltinCmdModel: {
		LangEnglish:            "View/set this chat's model; default manages this bot/project's global default",
		LangChinese:            "查看/设置本聊天模型；default 管理当前机器人/项目的全局默认",
		LangTraditionalChinese: "查看/設定本聊天模型；default 管理目前機器人/專案的全域預設",
		LangJapanese:           "このチャットのモデルを表示・設定。default でこのボット/プロジェクトの全体の既定値を管理",
		LangSpanish:            "Ver/configurar el modelo de este chat; default gestiona el predeterminado global de este bot/proyecto",
	},
	MsgBuiltinCmdReasoning: {
		LangEnglish:            "View reasoning effort; set default or this chat's effort",
		LangChinese:            "查看推理强度；设置默认值或本聊天强度",
		LangTraditionalChinese: "查看推理強度；設定預設值或本聊天強度",
		LangJapanese:           "推論強度を表示し、既定値またはこのチャットの強度を設定",
		LangSpanish:            "Ver esfuerzo; ajustar valor predeterminado o de este chat",
	},
	MsgBuiltinCmdMode: {
		LangEnglish:            "View/switch permission mode, arg: [name]",
		LangChinese:            "查看/切换权限模式，参数: [名称]",
		LangTraditionalChinese: "查看/切換權限模式，參數: [名稱]",
		LangJapanese:           "権限モードの表示/切り替え、引数: [名前]",
		LangSpanish:            "Ver/cambiar modo de permisos, arg: [nombre]",
	},
	MsgBuiltinCmdLang: {
		LangEnglish:            "View/switch language, arg: [en|zh|zh-TW|ja|es|auto]",
		LangChinese:            "查看/切换语言，参数: [en|zh|zh-TW|ja|es|auto]",
		LangTraditionalChinese: "查看/切換語言，參數: [en|zh|zh-TW|ja|es|auto]",
		LangJapanese:           "言語の表示/切り替え、引数: [en|zh|zh-TW|ja|es|auto]",
		LangSpanish:            "Ver/cambiar idioma, arg: [en|zh|zh-TW|ja|es|auto]",
	},
	MsgBuiltinCmdQuiet: {
		LangEnglish:            "Toggle thinking/tool progress, arg: [global]",
		LangChinese:            "开关思考和工具进度消息, 参数: [global]",
		LangTraditionalChinese: "開關思考和工具進度訊息, 參數: [global]",
		LangJapanese:           "思考/ツール進捗メッセージの表示切替, 引数: [global]",
		LangSpanish:            "Alternar mensajes de progreso, arg: [global]",
	},
	MsgBuiltinCmdCompress: {
		LangEnglish:            "Compress conversation context",
		LangChinese:            "压缩会话上下文",
		LangTraditionalChinese: "壓縮會話上下文",
		LangJapanese:           "会話コンテキストを圧縮",
		LangSpanish:            "Comprimir contexto de conversación",
	},
	MsgBuiltinCmdStop: {
		LangEnglish:            "Stop current execution",
		LangChinese:            "停止当前执行",
		LangTraditionalChinese: "停止當前執行",
		LangJapanese:           "現在の実行を停止",
		LangSpanish:            "Detener ejecución actual",
	},
	MsgBuiltinCmdCron: {
		LangEnglish:            "Manage scheduled tasks, arg: [add|list|exec|del|enable|disable]",
		LangChinese:            "管理定时任务，参数: [add|list|exec|del|enable|disable]",
		LangTraditionalChinese: "管理定時任務，參數: [add|list|exec|del|enable|disable]",
		LangJapanese:           "スケジュールタスク管理、引数: [add|list|exec|del|enable|disable]",
		LangSpanish:            "Gestionar tareas programadas, arg: [add|list|exec|del|enable|disable]",
	},
	MsgBuiltinCmdCommands: {
		LangEnglish:            "Manage custom slash commands, arg: [add|del]",
		LangChinese:            "管理自定义命令，参数: [add|del]",
		LangTraditionalChinese: "管理自訂命令，參數: [add|del]",
		LangJapanese:           "カスタムコマンド管理、引数: [add|del]",
		LangSpanish:            "Gestionar comandos personalizados, arg: [add|del]",
	},
	MsgBuiltinCmdAlias: {
		LangEnglish:            "Manage command aliases, arg: [add|del]",
		LangChinese:            "管理命令别名，参数: [add|del]",
		LangTraditionalChinese: "管理命令別名，參數: [add|del]",
		LangJapanese:           "コマンドエイリアス管理、引数: [add|del]",
		LangSpanish:            "Gestionar alias de comandos, arg: [add|del]",
	},
	MsgBuiltinCmdSkills: {
		LangEnglish:            "List agent skills (from SKILL.md)",
		LangChinese:            "列出 Agent Skills（来自 SKILL.md）",
		LangTraditionalChinese: "列出 Agent Skills（來自 SKILL.md）",
		LangJapanese:           "エージェントスキル一覧（SKILL.md から）",
		LangSpanish:            "Listar skills del agente (desde SKILL.md)",
	},
	MsgBuiltinCmdConfig: {
		LangEnglish:            "View/update runtime configuration, arg: [get|set|reload] [key] [value]",
		LangChinese:            "查看/修改运行时配置，参数: [get|set|reload] [键] [值]",
		LangTraditionalChinese: "查看/修改執行階段配置，參數: [get|set|reload] [鍵] [值]",
		LangJapanese:           "ランタイム設定の表示/変更、引数: [get|set|reload] [キー] [値]",
		LangSpanish:            "Ver/actualizar configuración en tiempo de ejecución, arg: [get|set|reload] [clave] [valor]",
	},
	MsgMacTitle: {
		LangEnglish:            "Mac permissions",
		LangChinese:            "Mac 权限设置",
		LangTraditionalChinese: "Mac 權限設定",
		LangJapanese:           "Mac のアクセス権",
		LangSpanish:            "Permisos del Mac",
	},
	MsgMacLegacyIntro: {
		LangEnglish:            "Chat needs no extra access. After updating, recheck only what you use.",
		LangChinese:            "聊天无需授权。升级后，只需重新确认用到的权限。",
		LangTraditionalChinese: "聊天無需授權。更新後，只需重新確認用到的權限。",
		LangJapanese:           "チャットには不要です。更新後は必要な項目だけ再確認してください。",
		LangSpanish:            "Chatear no requiere permisos. Tras actualizar, revisa solo los que uses.",
	},
	MsgMacReopen: {
		LangEnglish:            "Reopen in Terminal",
		LangChinese:            "稍后在终端重新打开",
		LangTraditionalChinese: "稍後在終端機重新開啟",
		LangJapanese:           "ターミナルから再度開く",
		LangSpanish:            "Volver a abrir en Terminal",
	},
	MsgMacIntro: {
		LangEnglish:            "Chat works without these permissions. Choose only what you need.",
		LangChinese:            "聊天无需这些权限，按任务需要开启即可。",
		LangTraditionalChinese: "聊天無需這些權限，依工作需要開啟即可。",
		LangJapanese:           "チャットには不要です。必要な項目だけ選んでください。",
		LangSpanish:            "Para chatear no hacen falta. Elige solo lo que necesites.",
	},
	MsgMacAccess: {
		LangEnglish:            "Accessibility",
		LangChinese:            "辅助功能",
		LangTraditionalChinese: "輔助使用",
		LangJapanese:           "アクセシビリティ",
		LangSpanish:            "Accesibilidad",
	},
	MsgMacAccessHint: {
		LangEnglish:            "Click and type in Mac apps",
		LangChinese:            "在 Mac 应用中点击和输入",
		LangTraditionalChinese: "在 Mac App 中點按和輸入",
		LangJapanese:           "アプリのクリックと文字入力",
		LangSpanish:            "Hacer clic y escribir en apps",
	},
	MsgMacScreen: {
		LangEnglish:            "Screen recording",
		LangChinese:            "屏幕录制",
		LangTraditionalChinese: "螢幕錄製",
		LangJapanese:           "画面収録",
		LangSpanish:            "Grabación de pantalla",
	},
	MsgMacScreenHint: {
		LangEnglish:            "View your screen during tasks",
		LangChinese:            "执行任务时查看屏幕内容",
		LangTraditionalChinese: "執行工作時查看螢幕內容",
		LangJapanese:           "作業中に画面を確認",
		LangSpanish:            "Ver tu pantalla durante las tareas",
	},
	MsgMacFolders: {
		LangEnglish:            "Files and folders",
		LangChinese:            "文件与文件夹",
		LangTraditionalChinese: "檔案與檔案夾",
		LangJapanese:           "ファイルとフォルダ",
		LangSpanish:            "Archivos y carpetas",
	},
	MsgMacFoldersHint: {
		LangEnglish:            "Access Desktop, Documents or Downloads",
		LangChinese:            "访问桌面、文稿或下载文件夹",
		LangTraditionalChinese: "取用桌面、文件或下載項目",
		LangJapanese:           "デスクトップ、書類、ダウンロードを開く",
		LangSpanish:            "Acceder a Escritorio, Documentos o Descargas",
	},
	MsgMacApps: {
		LangEnglish:            "Automation",
		LangChinese:            "自动化",
		LangTraditionalChinese: "自動化",
		LangJapanese:           "オートメーション",
		LangSpanish:            "Automatización",
	},
	MsgMacAppsHint: {
		LangEnglish:            "Control apps you choose",
		LangChinese:            "控制你选择的应用",
		LangTraditionalChinese: "控制你選擇的 App",
		LangJapanese:           "選択したアプリを操作",
		LangSpanish:            "Controlar las apps que elijas",
	},
	MsgMacGranted: {
		LangEnglish:            "Allowed",
		LangChinese:            "已允许",
		LangTraditionalChinese: "已允許",
		LangJapanese:           "許可済み",
		LangSpanish:            "Permitido",
	},
	MsgMacLater: {
		LangEnglish:            "Maybe later",
		LangChinese:            "稍后再说",
		LangTraditionalChinese: "稍後再說",
		LangJapanese:           "あとで",
		LangSpanish:            "Más tarde",
	},
	MsgMacDone: {
		LangEnglish:            "Done",
		LangChinese:            "完成",
		LangTraditionalChinese: "完成",
		LangJapanese:           "完了",
		LangSpanish:            "Listo",
	},
	MsgMacMore: {
		LangEnglish:            "Privacy & Security",
		LangChinese:            "隐私与安全性",
		LangTraditionalChinese: "隱私權與安全性",
		LangJapanese:           "プライバシーとセキュリティ",
		LangSpanish:            "Privacidad y seguridad",
	},
	MsgMacBack: {
		LangEnglish:            "Back",
		LangChinese:            "返回",
		LangTraditionalChinese: "返回",
		LangJapanese:           "戻る",
		LangSpanish:            "Volver",
	},
	MsgMacDrag: {
		LangEnglish:            "Drag to System Settings",
		LangChinese:            "拖入系统设置",
		LangTraditionalChinese: "拖到系統設定",
		LangJapanese:           "システム設定へドラッグ",
		LangSpanish:            "Arrastra a Ajustes",
	},
	MsgMacOpen: {
		LangEnglish:            "Open settings",
		LangChinese:            "打开设置",
		LangTraditionalChinese: "打開設定",
		LangJapanese:           "設定を開く",
		LangSpanish:            "Abrir ajustes",
	},
	MsgMacCheck: {
		LangEnglish:            "Check again",
		LangChinese:            "重新检查",
		LangTraditionalChinese: "重新檢查",
		LangJapanese:           "再確認",
		LangSpanish:            "Comprobar",
	},
	MsgMacAlternative: {
		LangEnglish:            "Other options",
		LangChinese:            "其他方式",
		LangTraditionalChinese: "其他方式",
		LangJapanese:           "ほかの方法",
		LangSpanish:            "Otras opciones",
	},
	MsgMacPrompt: {
		LangEnglish:            "Request access",
		LangChinese:            "请求授权",
		LangTraditionalChinese: "要求授權",
		LangJapanese:           "許可をリクエスト",
		LangSpanish:            "Solicitar acceso",
	},
	MsgMacReveal: {
		LangEnglish:            "Show in Finder",
		LangChinese:            "在访达中显示",
		LangTraditionalChinese: "在 Finder 中顯示",
		LangJapanese:           "Finder に表示",
		LangSpanish:            "Mostrar en Finder",
	},
	MsgMacFallback: {
		LangEnglish:            "Use the prompt or click + in this list, press ⇧⌘G and paste the file path.",
		LangChinese:            "可用系统提示申请，或点列表下的「+」，按 ⇧⌘G 粘贴程序路径。",
		LangTraditionalChinese: "可用系統提示申請，或按列表下的「+」，按 ⇧⌘G 貼上程式路徑。",
		LangJapanese:           "許可を求めるか、一覧の「+」で ⇧⌘G を押してパスを貼り付けます。",
		LangSpanish:            "Usa la solicitud o pulsa + en la lista, después ⇧⌘G y pega la ruta del archivo.",
	},
	MsgMacPending: {
		LangEnglish:            "Check this item and any macOS prompt. If asked to restart, wait for tasks to finish.",
		LangChinese:            "请核对开关和系统提示。若需重启服务，请先等任务结束。",
		LangTraditionalChinese: "請核對開關和系統提示。若需重新啟動服務，請先等工作完成。",
		LangJapanese:           "設定と認証を確認してください。再起動が必要な場合はタスクの終了を待ちます。",
		LangSpanish:            "Revisa el ajuste y los avisos de macOS. Si pide reiniciar, espera a que terminen las tareas.",
	},
	MsgMacFailed: {
		LangEnglish:            "Couldn’t open Settings. Open manually",
		LangChinese:            "无法打开设置，请手动前往",
		LangTraditionalChinese: "無法開啟設定，請手動前往",
		LangJapanese:           "設定を手動で開いてください",
		LangSpanish:            "No se pudo abrir. Ve a",
	},
	MsgMacFolderHelp: {
		LangEnglish:            "Select folders to access. macOS may ask about each one.",
		LangChinese:            "仅申请勾选的文件夹，macOS 可能逐项询问。",
		LangTraditionalChinese: "僅申請勾選的檔案夾，macOS 可能逐項詢問。",
		LangJapanese:           "選んだフォルダごとに許可を求められることがあります。",
		LangSpanish:            "Elige las carpetas. macOS puede pedir permiso para cada una.",
	},
	MsgMacAppHelp: {
		LangEnglish:            "Open the apps first. macOS may ask about each one.",
		LangChinese:            "请先打开要控制的应用，macOS 可能逐项询问。",
		LangTraditionalChinese: "請先打開要控制的 App，macOS 可能逐項詢問。",
		LangJapanese:           "先に対象アプリを開きます。アプリごとに許可を求められることがあります。",
		LangSpanish:            "Abre antes las apps. macOS puede pedir permiso para cada una.",
	},
	MsgMacDesktop: {
		LangEnglish:            "Desktop",
		LangChinese:            "桌面",
		LangTraditionalChinese: "桌面",
		LangJapanese:           "デスクトップ",
		LangSpanish:            "Escritorio",
	},
	MsgMacDocuments: {
		LangEnglish:            "Documents",
		LangChinese:            "文稿",
		LangTraditionalChinese: "文件",
		LangJapanese:           "書類",
		LangSpanish:            "Documentos",
	},
	MsgMacDownloads: {
		LangEnglish:            "Downloads",
		LangChinese:            "下载",
		LangTraditionalChinese: "下載項目",
		LangJapanese:           "ダウンロード",
		LangSpanish:            "Descargas",
	},
	MsgMacAllow: {
		LangEnglish:            "Request selected",
		LangChinese:            "申请所选权限",
		LangTraditionalChinese: "申請所選權限",
		LangJapanese:           "選択項目を申請",
		LangSpanish:            "Solicitar acceso",
	},
	MsgMacUnconfirmed: {
		LangEnglish:            "Not confirmed",
		LangChinese:            "未确认",
		LangTraditionalChinese: "未確認",
		LangJapanese:           "未確認",
		LangSpanish:            "Sin confirmar",
	},
	MsgMacNotRunning: {
		LangEnglish:            "Open app first",
		LangChinese:            "请先打开应用",
		LangTraditionalChinese: "請先打開 App",
		LangJapanese:           "先に起動",
		LangSpanish:            "Abre la app",
	},
	MsgMacAllowedDetail: {
		LangEnglish:            "If macOS asks for a restart, wait for tasks to finish.",
		LangChinese:            "若 macOS 要求重启服务，请先等任务结束。",
		LangTraditionalChinese: "若 macOS 要求重新啟動服務，請先等工作完成。",
		LangJapanese:           "再起動を求められた場合はタスクの終了を待ってください。",
		LangSpanish:            "Si macOS pide reiniciar, espera a que terminen las tareas.",
	},
	MsgMacAccess27: {
		LangEnglish:            "Accessibility",
		LangChinese:            "无障碍",
		LangTraditionalChinese: "輔助使用",
		LangJapanese:           "アクセシビリティ",
		LangSpanish:            "Accesibilidad",
	},
	MsgMacPrivacy27: {
		LangEnglish:            "Privacy & Security",
		LangChinese:            "隐私与安全",
		LangTraditionalChinese: "隱私權與安全性",
		LangJapanese:           "プライバシーとセキュリティ",
		LangSpanish:            "Privacidad y seguridad",
	},
	MsgMacPrivacy12: {
		LangEnglish:            "Security & Privacy",
		LangChinese:            "安全性与隐私",
		LangTraditionalChinese: "安全性與隱私權",
		LangJapanese:           "セキュリティとプライバシー",
		LangSpanish:            "Seguridad y privacidad",
	},
	MsgMacScreenAudio: {
		LangEnglish:            "Screen & System Audio Recording",
		LangChinese:            "录屏与系统录音",
		LangTraditionalChinese: "螢幕與系統錄音",
		LangJapanese:           "画面収録とシステムオーディオ録音",
		LangSpanish:            "Grabación de pantalla y del audio del sistema",
	},
	MsgMacAudioOnly: {
		LangEnglish:            "System Audio Recording Only",
		LangChinese:            "仅系统录音",
		LangTraditionalChinese: "僅限系統錄音",
		LangJapanese:           "システムオーディオ録音のみ",
		LangSpanish:            "Solo grabación del audio del sistema",
	},
	MsgMacExample: {
		LangEnglish:            "Example",
		LangChinese:            "示意",
		LangTraditionalChinese: "示意",
		LangJapanese:           "例",
		LangSpanish:            "Ejemplo",
	},
	MsgMacSwitch: {
		LangEnglish:            "Turn on this switch in System Settings.",
		LangChinese:            "在系统设置中，打开这一行的开关。",
		LangTraditionalChinese: "在系統設定中，打開這一列的開關。",
		LangJapanese:           "システム設定でこの行のスイッチをオンにします。",
		LangSpanish:            "Activa este interruptor en Ajustes del Sistema.",
	},
	MsgMacTick: {
		LangEnglish:            "Select this checkbox in System Preferences.",
		LangChinese:            "在系统偏好设置中勾选这一项。",
		LangTraditionalChinese: "在系統偏好設定中勾選此項。",
		LangJapanese:           "システム環境設定でこの項目にチェックを入れます。",
		LangSpanish:            "Marca esta casilla en Preferencias del Sistema.",
	},
	MsgMacMissing: {
		LangEnglish:            "Not listed? Show drag card",
		LangChinese:            "列表里没有？显示拖拽卡片",
		LangTraditionalChinese: "列表裡沒有？顯示拖移卡片",
		LangJapanese:           "一覧にない場合はドラッグ用カードを表示",
		LangSpanish:            "¿No aparece? Ver ficha para arrastrar",
	},
	MsgMacListed: {
		LangEnglish:            "Hide drag card",
		LangChinese:            "收起拖拽卡片",
		LangTraditionalChinese: "收起拖移卡片",
		LangJapanese:           "ドラッグ用カードを隠す",
		LangSpanish:            "Ocultar ficha",
	},
	MsgMacThen: {
		LangEnglish:            "Then enable this item",
		LangChinese:            "再开启同名项",
		LangTraditionalChinese: "再開啟同名項目",
		LangJapanese:           "追加した項目をオンにする",
		LangSpanish:            "Activa esta opción",
	},
	MsgMacCopyPath: {
		LangEnglish:            "Copy path",
		LangChinese:            "复制路径",
		LangTraditionalChinese: "拷貝路徑",
		LangJapanese:           "パスをコピー",
		LangSpanish:            "Copiar ruta",
	},
	MsgMacCopied: {
		LangEnglish:            "Copied",
		LangChinese:            "已复制",
		LangTraditionalChinese: "已拷貝",
		LangJapanese:           "コピー済み",
		LangSpanish:            "Copiado",
	},
	MsgMacConfirm: {
		LangEnglish:            "If prompted, authenticate in macOS and enable this item.",
		LangChinese:            "如有系统提示，请在 macOS 中验证身份并开启此项。",
		LangTraditionalChinese: "如有系統提示，請在 macOS 中驗證身分並開啟此項。",
		LangJapanese:           "求められたら macOS で認証し、この項目をオンにします。",
		LangSpanish:            "Si macOS lo solicita, autentícate y activa esta opción.",
	},
	MsgMacCancelled: {
		LangEnglish:            "Drag cancelled. Try again or use Other options.",
		LangChinese:            "拖放未完成。可重试或选择其他方式。",
		LangTraditionalChinese: "拖放未完成。可重試或選擇其他方式。",
		LangJapanese:           "追加できませんでした。再試行するか、ほかの方法を選びます。",
		LangSpanish:            "Se canceló el arrastre. Reinténtalo o usa Otras opciones.",
	},
	MsgMacMissingFile: {
		LangEnglish:            "File unavailable. Reopen setup from your installation.",
		LangChinese:            "程序文件不可用，请从当前安装重新打开设置。",
		LangTraditionalChinese: "程式檔案無法使用，請從目前的安裝重新開啟設定。",
		LangJapanese:           "ファイルがありません。現在のインストールから設定を開き直してください。",
		LangSpanish:            "Archivo no disponible. Vuelve a abrir la configuración desde tu instalación.",
	},
	MsgMacRetryHint: {
		LangEnglish:            "Open any closed apps. If no prompt appears, review Settings and retry.",
		LangChinese:            "请先打开目标应用。没有弹窗时，去设置核对权限后重试。",
		LangTraditionalChinese: "請先打開目標 App。沒有提示時，前往設定核對權限後重試。",
		LangJapanese:           "対象アプリを開き、確認が出ない場合は設定を確認して再試行します。",
		LangSpanish:            "Abre las apps. Si no hay aviso, revisa los permisos en Ajustes y reintenta.",
	},
	MsgMacRetryFolders: {
		LangEnglish:            "If no prompt appears, review Files & Folders in Settings and retry.",
		LangChinese:            "没有弹窗时，去设置核对「文件与文件夹」后重试。",
		LangTraditionalChinese: "沒有提示時，前往設定核對「檔案和檔案夾」後重試。",
		LangJapanese:           "確認が出ない場合は設定の「ファイルとフォルダ」を確認して再試行します。",
		LangSpanish:            "Si no hay aviso, revisa Archivos y carpetas en Ajustes y reintenta.",
	},
	MsgMacRetry: {
		LangEnglish:            "Retry selected",
		LangChinese:            "重试所选项",
		LangTraditionalChinese: "重試所選項目",
		LangJapanese:           "選択項目を再試行",
		LangSpanish:            "Reintentar selección",
	},
	MsgMacUnchecked: {
		LangEnglish:            "Not checked",
		LangChinese:            "未检查",
		LangTraditionalChinese: "未檢查",
		LangJapanese:           "未チェック",
		LangSpanish:            "Sin revisar",
	},
	MsgMacChecking: {
		LangEnglish:            "Checking…",
		LangChinese:            "正在检查…",
		LangTraditionalChinese: "正在檢查…",
		LangJapanese:           "確認中…",
		LangSpanish:            "Comprobando…",
	},
	MsgMacStop: {
		LangEnglish:            "Stop after this item",
		LangChinese:            "此项后停止",
		LangTraditionalChinese: "此項後停止",
		LangJapanese:           "この項目で停止",
		LangSpanish:            "Parar tras este",
	},
	MsgMacDenied: {
		LangEnglish:            "No access",
		LangChinese:            "无访问权限",
		LangTraditionalChinese: "無存取權限",
		LangJapanese:           "許可なし",
		LangSpanish:            "Sin acceso",
	},
	MsgMacAvailable: {
		LangEnglish:            "Accessible",
		LangChinese:            "可访问",
		LangTraditionalChinese: "可取用",
		LangJapanese:           "アクセス可",
		LangSpanish:            "Accesible",
	},
	MsgMacSelected: {
		LangEnglish:            "Selected",
		LangChinese:            "已勾选",
		LangTraditionalChinese: "已勾選",
		LangJapanese:           "選択中",
		LangSpanish:            "Elegido",
	},
	MsgMacCopyCommand: {
		LangEnglish:            "Copy command",
		LangChinese:            "复制命令",
		LangTraditionalChinese: "拷貝指令",
		LangJapanese:           "コマンドをコピー",
		LangSpanish:            "Copiar comando",
	},
	MsgMacSettings12: {
		LangEnglish:            "Drag to System Preferences",
		LangChinese:            "拖入系统偏好设置",
		LangTraditionalChinese: "拖到系統偏好設定",
		LangJapanese:           "システム環境設定へドラッグ",
		LangSpanish:            "Arrastra a Preferencias",
	},
	MsgMacRecheck: {
		LangEnglish:            "Select items to check again after changing Settings.",
		LangChinese:            "设置如有变动，请勾选相应项重新检查。",
		LangTraditionalChinese: "更改設定後，請勾選對應項目重新檢查。",
		LangJapanese:           "設定の変更後は対象を選び、再確認してください。",
		LangSpanish:            "Tras cambiar los ajustes, selecciona las opciones que quieras revisar.",
	},
	MsgBuiltinCmdPermissions: {
		LangEnglish:            "Review macOS permissions in a private admin chat",
		LangChinese:            "管理员私聊查看 macOS 权限",
		LangTraditionalChinese: "管理員私聊查看 macOS 權限",
		LangJapanese:           "管理者の個別チャットで macOS の権限を確認",
		LangSpanish:            "Consultar permisos de macOS en un chat privado de administrador",
	},
	MsgPermissionPrivate: {
		LangEnglish:            "Send /permissions without arguments in a private admin chat. Access can only be granted on your Mac.",
		LangChinese:            "请由管理员私聊发送 /permissions，不带参数。只能在 Mac 上授权。",
		LangTraditionalChinese: "請由管理員私聊傳送 /permissions，不帶參數。只能在 Mac 上授權。",
		LangJapanese:           "管理者の個別チャットで /permissions を引数なしで送信してください。許可は Mac で行います。",
		LangSpanish:            "Envía /permissions sin argumentos en un chat privado de administrador. Autoriza en el Mac.",
	},
	MsgPermissionReport: {
		LangEnglish:            "Accessibility %s · Screen recording %s\n✓ available, – unconfirmed, ? unknown. Other access was not checked. On your Mac run %s permissions setup",
		LangChinese:            "辅助功能 %s · 屏幕录制 %s\n✓ 可用，– 未确认，? 未知。文件夹和自动化等权限未检测。在 Mac 上运行 %s permissions setup",
		LangTraditionalChinese: "輔助使用 %s · 螢幕錄製 %s\n✓ 可用，– 未確認，? 未知。其他權限未檢查。在 Mac 上執行 %s permissions setup",
		LangJapanese:           "アクセシビリティ %s · 画面収録 %s\n✓ 利用可、– 未確認、? 不明。その他は未確認です。Mac で %s permissions setup を実行してください。",
		LangSpanish:            "Accesibilidad %s · Grabación de pantalla %s\n✓ disponible, – sin confirmar, ? desconocido. Otros permisos sin verificar. En el Mac ejecuta %s permissions setup",
	},
	MsgBuiltinCmdDoctor: {
		LangEnglish:            "Run system diagnostics",
		LangChinese:            "运行系统诊断",
		LangTraditionalChinese: "執行系統診斷",
		LangJapanese:           "システム診断を実行",
		LangSpanish:            "Ejecutar diagnósticos del sistema",
	},
	MsgBuiltinCmdUpgrade: {
		LangEnglish:            "Check for updates and self-update",
		LangChinese:            "检查更新并自动升级",
		LangTraditionalChinese: "檢查更新並自動升級",
		LangJapanese:           "アップデートを確認して自動更新",
		LangSpanish:            "Buscar actualizaciones y auto-actualizar",
	},
	MsgBuiltinCmdRestart: {
		LangEnglish:            "Restart codex-on-lark service",
		LangChinese:            "重启 codex-on-lark 服务",
		LangTraditionalChinese: "重啟 codex-on-lark 服務",
		LangJapanese:           "codex-on-lark サービスを再起動",
		LangSpanish:            "Reiniciar el servicio codex-on-lark",
	},
	MsgBuiltinCmdStatus: {
		LangEnglish:            "Show system status",
		LangChinese:            "查看系统状态",
		LangTraditionalChinese: "查看系統狀態",
		LangJapanese:           "システム状態を表示",
		LangSpanish:            "Mostrar estado del sistema",
	},
	MsgBuiltinCmdUsage: {
		LangEnglish:            "Show account/model quota usage",
		LangChinese:            "查看账号/模型限额使用情况",
		LangTraditionalChinese: "查看帳號/模型限額使用情況",
		LangJapanese:           "アカウント/モデル使用量を表示",
		LangSpanish:            "Mostrar uso de cuota de cuenta/modelo",
	},
	MsgBuiltinCmdVersion: {
		LangEnglish:            "Show codex-on-lark version",
		LangChinese:            "查看 codex-on-lark 版本",
		LangTraditionalChinese: "查看 codex-on-lark 版本",
		LangJapanese:           "codex-on-lark のバージョンを表示",
		LangSpanish:            "Mostrar versión de codex-on-lark",
	},
	MsgBuiltinCmdHelp: {
		LangEnglish:            "Show this help",
		LangChinese:            "显示此帮助",
		LangTraditionalChinese: "顯示此說明",
		LangJapanese:           "このヘルプを表示",
		LangSpanish:            "Mostrar esta ayuda",
	},
	MsgBuiltinCmdStart: {
		LangEnglish:            "Show welcome guide, project, and permissions",
		LangChinese:            "查看欢迎引导、当前项目与执行权限",
		LangTraditionalChinese: "查看歡迎引導、目前專案與執行權限",
		LangJapanese:           "ウェルカム案内・プロジェクト・実行権限を表示",
		LangSpanish:            "Mostrar guía de bienvenida, proyecto y permisos",
	},
	MsgBuiltinCmdBind: {
		LangEnglish:            "Bind current session to a target, arg: <target>",
		LangChinese:            "绑定当前会话到目标，参数: <目标>",
		LangTraditionalChinese: "綁定當前會話到目標，參數: <目標>",
		LangJapanese:           "現在のセッションをターゲットにバインド、引数: <ターゲット>",
		LangSpanish:            "Vincular sesión actual a un objetivo, arg: <objetivo>",
	},
	MsgBuiltinCmdShell: {
		LangEnglish:            "Run a shell command, arg: <command>",
		LangChinese:            "执行 Shell 命令，参数: <命令>",
		LangTraditionalChinese: "執行 Shell 命令，參數: <命令>",
		LangJapanese:           "シェルコマンドを実行、引数: <コマンド>",
		LangSpanish:            "Ejecutar un comando shell, arg: <comando>",
	},
	MsgBuiltinCmdDir: {
		LangEnglish:            "Show, switch, or reset agent working directory, arg: <path>",
		LangChinese:            "查看、切换或重置 Agent 工作目录，参数: <路径>",
		LangTraditionalChinese: "查看、切換或重置 Agent 工作目錄，參數: <路徑>",
		LangJapanese:           "エージェントの作業ディレクトリを表示/変更/リセット、引数: <パス>",
		LangSpanish:            "Ver, cambiar o restablecer el directorio de trabajo del agente, arg: <ruta>",
	},
	MsgBuiltinCmdDiff: {
		LangEnglish:            "Generate git diff as HTML file, arg: [target]",
		LangChinese:            "生成 git diff 并以 HTML 文件发送，参数: [目标]",
		LangTraditionalChinese: "產生 git diff 並以 HTML 檔案傳送，參數: [目標]",
		LangJapanese:           "git diff を HTML ファイルで生成、引数: [ターゲット]",
		LangSpanish:            "Generar git diff como archivo HTML, arg: [objetivo]",
	},
	MsgBuiltinCmdPs: {
		LangEnglish:            "Send a P.S. to the running task",
		LangChinese:            "向正在执行的任务追加补充信息",
		LangTraditionalChinese: "向正在執行的任務追加補充資訊",
		LangJapanese:           "実行中のタスクに補足情報を送信",
		LangSpanish:            "Enviar un P.S. a la tarea en curso",
	},
	MsgDiffEmpty: {
		LangEnglish:            "No diff — clean working tree (or no changes vs `%s`).",
		LangChinese:            "无差异 — 工作区干净（或与 `%s` 无变化）。",
		LangTraditionalChinese: "無差異 — 工作區乾淨（或與 `%s` 無變化）。",
		LangJapanese:           "差分なし — 作業ツリーはクリーン（または `%s` との差分なし）。",
		LangSpanish:            "Sin diferencias — árbol limpio (o sin cambios vs `%s`).",
	},
	MsgDiffNoDiff2HTML: {
		LangEnglish:            "`diff2html` is not installed, sending plain text diff.\nInstall: `npm install -g diff2html-cli`",
		LangChinese:            "未安装 `diff2html`，将以纯文本发送差异。\n安装命令: `npm install -g diff2html-cli`",
		LangTraditionalChinese: "未安裝 `diff2html`，將以純文字傳送差異。\n安裝指令: `npm install -g diff2html-cli`",
		LangJapanese:           "`diff2html` がインストールされていません。プレーンテキストで差分を送信します。\nインストール: `npm install -g diff2html-cli`",
		LangSpanish:            "`diff2html` no está instalado, enviando diff en texto plano.\nInstalar: `npm install -g diff2html-cli`",
	},
	MsgDirChanged: {
		LangEnglish:            "✅ Work directory changed to: `%s`\nThe next session will start in this directory.",
		LangChinese:            "✅ 工作目录已切换为: `%s`\n下次会话将在此目录下启动。",
		LangTraditionalChinese: "✅ 工作目錄已切換為: `%s`\n下次會話將在此目錄下啟動。",
		LangJapanese:           "✅ 作業ディレクトリを変更しました: `%s`\n次のセッションはこのディレクトリで起動します。",
		LangSpanish:            "✅ Directorio de trabajo cambiado a: `%s`\nLa próxima sesión iniciará en este directorio.",
	},
	MsgDirCurrent: {
		LangEnglish:            "📂 Current work directory: `%s`",
		LangChinese:            "📂 当前工作目录: `%s`",
		LangTraditionalChinese: "📂 當前工作目錄: `%s`",
		LangJapanese:           "📂 現在の作業ディレクトリ: `%s`",
		LangSpanish:            "📂 Directorio de trabajo actual: `%s`",
	},
	MsgDirReset: {
		LangEnglish:            "✅ Work directory reset to the configured default: `%s`",
		LangChinese:            "✅ 工作目录已重置为配置的默认目录: `%s`",
		LangTraditionalChinese: "✅ 工作目錄已重置為設定的預設目錄: `%s`",
		LangJapanese:           "✅ 作業ディレクトリを設定済みのデフォルトに戻しました: `%s`",
		LangSpanish:            "✅ El directorio de trabajo se restauró al valor predeterminado configurado: `%s`",
	},
	MsgDirUsage: {
		LangEnglish:            "Usage: `/dir <path>`\n       `/dir reset`\nExample: `/dir ../project`",
		LangChinese:            "用法: `/dir <路径>`\n      `/dir reset`\n示例: `/dir ../project`",
		LangTraditionalChinese: "用法: `/dir <路徑>`\n      `/dir reset`\n範例: `/dir ../project`",
		LangJapanese:           "使い方: `/dir <パス>`\n       `/dir reset`\n例: `/dir ../project`",
		LangSpanish:            "Uso: `/dir <ruta>`\n      `/dir reset`\nEjemplo: `/dir ../project`",
	},
	MsgDirNotSupported: {
		LangEnglish:            "This agent does not support dynamic work directory switching.",
		LangChinese:            "当前 Agent 不支持动态切换工作目录。",
		LangTraditionalChinese: "當前 Agent 不支援動態切換工作目錄。",
		LangJapanese:           "このエージェントは動的な作業ディレクトリの切り替えをサポートしていません。",
		LangSpanish:            "Este agente no soporta el cambio dinámico de directorio de trabajo.",
	},
	MsgDirInvalidPath: {
		LangEnglish:            "❌ Directory does not exist: `%s`",
		LangChinese:            "❌ 目录不存在: `%s`",
		LangTraditionalChinese: "❌ 目錄不存在: `%s`",
		LangJapanese:           "❌ ディレクトリが存在しません: `%s`",
		LangSpanish:            "❌ El directorio no existe: `%s`",
	},
	MsgDirHistoryTitle: {
		LangEnglish:            "📋 History:",
		LangChinese:            "📋 历史记录:",
		LangTraditionalChinese: "📋 歷史記錄:",
		LangJapanese:           "📋 履歴:",
		LangSpanish:            "📋 Historial:",
	},
	MsgDirHistoryHint: {
		LangEnglish:            "💡 Use `/dir <number>` to switch, or `/dir -` for previous.",
		LangChinese:            "💡 使用 `/dir <序号>` 切换，或 `/dir -` 返回上一个目录。",
		LangTraditionalChinese: "💡 使用 `/dir <序號>` 切換，或 `/dir -` 返回上一個目錄。",
		LangJapanese:           "💡 `/dir <番号>` で切り替え、`/dir -` で前のディレクトリに戻ります。",
		LangSpanish:            "💡 Usa `/dir <número>` para cambiar, o `/dir -` para el anterior.",
	},
	MsgDirInvalidIndex: {
		LangEnglish:            "❌ Invalid history index: %d",
		LangChinese:            "❌ 无效的历史序号: %d",
		LangTraditionalChinese: "❌ 無效的歷史序號: %d",
		LangJapanese:           "❌ 無効な履歴番号: %d",
		LangSpanish:            "❌ Índice de historial inválido: %d",
	},
	MsgDirNoHistory: {
		LangEnglish:            "❌ No directory history available.",
		LangChinese:            "❌ 暂无目录历史记录。",
		LangTraditionalChinese: "❌ 暫無目錄歷史記錄。",
		LangJapanese:           "❌ ディレクトリの履歴がありません。",
		LangSpanish:            "❌ No hay historial de directorios.",
	},
	MsgDirNoPrevious: {
		LangEnglish:            "❌ No previous directory in history.",
		LangChinese:            "❌ 没有上一个目录记录。",
		LangTraditionalChinese: "❌ 沒有上一個目錄記錄。",
		LangJapanese:           "❌ 前のディレクトリが履歴にありません。",
		LangSpanish:            "❌ No hay directorio anterior en el historial.",
	},
	MsgDirCardTitle: {
		LangEnglish:            "Working directory",
		LangChinese:            "工作目录",
		LangTraditionalChinese: "工作目錄",
		LangJapanese:           "作業ディレクトリ",
		LangSpanish:            "Directorio de trabajo",
	},
	MsgDirCardPageHint: {
		LangEnglish:            "Page %d/%d — use `/dir <page>` or the buttons below.",
		LangChinese:            "第 %d/%d 页 — 可用 `/dir <页码>` 或下方按钮翻页。",
		LangTraditionalChinese: "第 %d/%d 頁 — 可用 `/dir <頁碼>` 或下方按鈕翻頁。",
		LangJapanese:           "%d/%d ページ — `/dir <ページ>` または下のボタンで移動。",
		LangSpanish:            "Página %d/%d — usa `/dir <página>` o los botones.",
	},
	MsgDirCardEmptyHistory: {
		LangEnglish:            "No directory history yet. Type `/dir <path>` to switch, or use **Reset** to restore the default.",
		LangChinese:            "暂无目录历史。可发送 `/dir <路径>` 切换，或点 **重置** 恢复默认目录。",
		LangTraditionalChinese: "暫無目錄歷史。可傳送 `/dir <路徑>` 切換，或點 **重置** 恢復預設目錄。",
		LangJapanese:           "まだディレクトリ履歴がありません。`/dir <パス>` で切替えるか、**リセット** で既定に戻せます。",
		LangSpanish:            "Aún no hay historial de directorios. Usa `/dir <ruta>` o **Restablecer** al valor por defecto.",
	},
	MsgDirCardReset: {
		LangEnglish:            "Reset",
		LangChinese:            "重置",
		LangTraditionalChinese: "重置",
		LangJapanese:           "リセット",
		LangSpanish:            "Restablecer",
	},
	MsgDirCardPrev: {
		LangEnglish:            "Previous",
		LangChinese:            "上一目录",
		LangTraditionalChinese: "上一目錄",
		LangJapanese:           "前へ",
		LangSpanish:            "Anterior",
	},
	MsgShow: {
		LangEnglish:            "View file / directory / snippet by reference",
		LangChinese:            "按引用查看文件、目录或代码片段",
		LangTraditionalChinese: "按引用查看檔案、目錄或程式碼片段",
		LangJapanese:           "参照からファイル・ディレクトリ・コード断片を表示",
		LangSpanish:            "Ver archivo/directorio/fragmento por referencia",
	},
	MsgShowUsage: {
		LangEnglish:            "Usage: `/show <path|path:line|path:start-end|dir/>`\nExample: `/show svc/recovery_session_reconciler.go:12`",
		LangChinese:            "用法: `/show <路径|路径:行号|路径:起止行|目录/>`\n示例: `/show svc/recovery_session_reconciler.go:12`",
		LangTraditionalChinese: "用法: `/show <路徑|路徑:行號|路徑:起止行|目錄/>`\n範例: `/show svc/recovery_session_reconciler.go:12`",
		LangJapanese:           "使い方: `/show <パス|パス:行|パス:開始-終了|dir/>`\n例: `/show svc/recovery_session_reconciler.go:12`",
		LangSpanish:            "Uso: `/show <ruta|ruta:línea|ruta:inicio-fin|dir/>`\nEjemplo: `/show svc/recovery_session_reconciler.go:12`",
	},
	MsgShowParseError: {
		LangEnglish:            "❌ Cannot parse reference: `%s`",
		LangChinese:            "❌ 无法解析引用: `%s`",
		LangTraditionalChinese: "❌ 無法解析引用: `%s`",
		LangJapanese:           "❌ 参照を解析できません: `%s`",
		LangSpanish:            "❌ No se puede interpretar la referencia: `%s`",
	},
	MsgShowNotFound: {
		LangEnglish:            "❌ Referenced path does not exist: `%s`",
		LangChinese:            "❌ 引用路径不存在: `%s`",
		LangTraditionalChinese: "❌ 引用路徑不存在: `%s`",
		LangJapanese:           "❌ 参照パスが存在しません: `%s`",
		LangSpanish:            "❌ La ruta referenciada no existe: `%s`",
	},
	MsgShowDirWithLocation: {
		LangEnglish:            "❌ Directory references cannot include line information: `%s`",
		LangChinese:            "❌ 目录引用不能带行号信息: `%s`",
		LangTraditionalChinese: "❌ 目錄引用不能帶行號資訊: `%s`",
		LangJapanese:           "❌ ディレクトリ参照に行情報は指定できません: `%s`",
		LangSpanish:            "❌ Una referencia de directorio no puede incluir líneas: `%s`",
	},
	MsgShowReadFailed: {
		LangEnglish:            "❌ Failed to read reference: %s",
		LangChinese:            "❌ 读取引用失败: %s",
		LangTraditionalChinese: "❌ 讀取引用失敗: %s",
		LangJapanese:           "❌ 参照の読み取りに失敗しました: %s",
		LangSpanish:            "❌ Error al leer la referencia: %s",
	},

	// Multi-workspace messages
	MsgWsNotEnabled: {
		LangEnglish:            "Workspace commands are only available in multi-workspace mode.",
		LangChinese:            "工作区命令仅在多工作区模式下可用。",
		LangTraditionalChinese: "工作區命令僅在多工作區模式下可用。",
		LangJapanese:           "ワークスペースコマンドはマルチワークスペースモードでのみ使用できます。",
		LangSpanish:            "Los comandos de workspace solo están disponibles en modo multi-workspace.",
	},
	MsgWsNoBinding: {
		LangEnglish:            "No workspace bound to this channel.",
		LangChinese:            "此频道未绑定工作区。",
		LangTraditionalChinese: "此頻道未綁定工作區。",
		LangJapanese:           "このチャンネルにワークスペースがバインドされていません。",
		LangSpanish:            "No hay workspace vinculado a este canal.",
	},
	MsgWsInfo: {
		LangEnglish:            "Workspace: `%s`\nBound: %s",
		LangChinese:            "工作区: `%s`\n绑定时间: %s",
		LangTraditionalChinese: "工作區: `%s`\n綁定時間: %s",
		LangJapanese:           "ワークスペース: `%s`\nバインド: %s",
		LangSpanish:            "Workspace: `%s`\nVinculado: %s",
	},
	MsgWsInfoShared: {
		LangEnglish:            "Workspace: `%s`\nBound: %s\nSource: shared",
		LangChinese:            "工作区: `%s`\n绑定时间: %s\n来源: shared",
		LangTraditionalChinese: "工作區: `%s`\n綁定時間: %s\n來源: shared",
		LangJapanese:           "ワークスペース: `%s`\nバインド: %s\nソース: shared",
		LangSpanish:            "Workspace: `%s`\nVinculado: %s\nOrigen: shared",
	},
	MsgWsUsage: {
		LangEnglish:            "Usage: `/workspace [bind <name> | route <absolute-path> | init <url> | unbind | list | shared ...]`",
		LangChinese:            "用法: `/workspace [bind <名称> | route <绝对路径> | init <仓库地址> | unbind | list | shared ...]`",
		LangTraditionalChinese: "用法: `/workspace [bind <名稱> | route <絕對路徑> | init <倉庫地址> | unbind | list | shared ...]`",
		LangJapanese:           "使い方: `/workspace [bind <名前> | route <絶対パス> | init <url> | unbind | list | shared ...]`",
		LangSpanish:            "Uso: `/workspace [bind <nombre> | route <ruta-absoluta> | init <url> | unbind | list | shared ...]`",
	},
	MsgWsInitUsage: {
		LangEnglish:            "Usage: `/workspace init <git-url or directory-path>`",
		LangChinese:            "用法: `/workspace init <git仓库地址或目录路径>`",
		LangTraditionalChinese: "用法: `/workspace init <git倉庫地址或目錄路徑>`",
		LangJapanese:           "使い方: `/workspace init <git-urlまたはディレクトリパス>`",
		LangSpanish:            "Uso: `/workspace init <git-url o ruta-de-directorio>`",
	},
	MsgWsBindUsage: {
		LangEnglish:            "Usage: `/workspace bind <workspace-name>`",
		LangChinese:            "用法: `/workspace bind <工作区名称>`",
		LangTraditionalChinese: "用法: `/workspace bind <工作區名稱>`",
		LangJapanese:           "使い方: `/workspace bind <ワークスペース名>`",
		LangSpanish:            "Uso: `/workspace bind <nombre-workspace>`",
	},
	MsgWsBindSuccess: {
		LangEnglish:            "✅ Workspace bound: `%s`",
		LangChinese:            "✅ 工作区绑定成功: `%s`",
		LangTraditionalChinese: "✅ 工作區綁定成功: `%s`",
		LangJapanese:           "✅ ワークスペースをバインドしました: `%s`",
		LangSpanish:            "✅ Workspace vinculado: `%s`",
	},
	MsgWsBindNotFound: {
		LangEnglish:            "Workspace not found: `%s`",
		LangChinese:            "工作区不存在: `%s`",
		LangTraditionalChinese: "工作區不存在: `%s`",
		LangJapanese:           "ワークスペースが見つかりません: `%s`",
		LangSpanish:            "Workspace no encontrado: `%s`",
	},
	MsgWsRouteUsage: {
		LangEnglish:            "Usage: `/workspace route <absolute-path>`",
		LangChinese:            "用法: `/workspace route <绝对路径>`",
		LangTraditionalChinese: "用法: `/workspace route <絕對路徑>`",
		LangJapanese:           "使い方: `/workspace route <絶対パス>`",
		LangSpanish:            "Uso: `/workspace route <ruta-absoluta>`",
	},
	MsgWsRouteSuccess: {
		LangEnglish:            "✅ Workspace routed: `%s`",
		LangChinese:            "✅ 工作区路由成功: `%s`",
		LangTraditionalChinese: "✅ 工作區路由成功: `%s`",
		LangJapanese:           "✅ ワークスペースをルーティングしました: `%s`",
		LangSpanish:            "✅ Workspace enrutado: `%s`",
	},
	MsgWsRouteAbsoluteRequired: {
		LangEnglish:            "Workspace route must use an absolute path: `%s`",
		LangChinese:            "工作区路由必须使用绝对路径: `%s`",
		LangTraditionalChinese: "工作區路由必須使用絕對路徑: `%s`",
		LangJapanese:           "ワークスペースの route には絶対パスが必要です: `%s`",
		LangSpanish:            "La ruta del workspace debe ser absoluta: `%s`",
	},
	MsgWsRouteNotFound: {
		LangEnglish:            "Workspace path not found: `%s`",
		LangChinese:            "工作区路径不存在: `%s`",
		LangTraditionalChinese: "工作區路徑不存在: `%s`",
		LangJapanese:           "ワークスペースのパスが見つかりません: `%s`",
		LangSpanish:            "Ruta de workspace no encontrada: `%s`",
	},
	MsgWsRouteNotDirectory: {
		LangEnglish:            "Workspace route target is not a directory: `%s`",
		LangChinese:            "工作区路由目标不是目录: `%s`",
		LangTraditionalChinese: "工作區路由目標不是目錄: `%s`",
		LangJapanese:           "ワークスペースの route 先がディレクトリではありません: `%s`",
		LangSpanish:            "El destino de workspace route no es un directorio: `%s`",
	},
	MsgWsUnbindSuccess: {
		LangEnglish:            "✅ Workspace unbound.",
		LangChinese:            "✅ 已解除工作区绑定。",
		LangTraditionalChinese: "✅ 已解除工作區綁定。",
		LangJapanese:           "✅ ワークスペースのバインドを解除しました。",
		LangSpanish:            "✅ Workspace desvinculado.",
	},
	MsgWsListEmpty: {
		LangEnglish:            "No workspaces bound.",
		LangChinese:            "没有绑定的工作区。",
		LangTraditionalChinese: "沒有綁定的工作區。",
		LangJapanese:           "バインドされたワークスペースがありません。",
		LangSpanish:            "No hay workspaces vinculados.",
	},
	MsgWsListTitle: {
		LangEnglish:            "Bound workspaces:",
		LangChinese:            "已绑定的工作区：",
		LangTraditionalChinese: "已綁定的工作區：",
		LangJapanese:           "バインドされたワークスペース：",
		LangSpanish:            "Workspaces vinculados:",
	},
	MsgWsSharedNoBinding: {
		LangEnglish:            "No shared workspace bound to this channel.",
		LangChinese:            "此频道未绑定共享工作区。",
		LangTraditionalChinese: "此頻道未綁定共享工作區。",
		LangJapanese:           "このチャンネルに共有ワークスペースがバインドされていません。",
		LangSpanish:            "No hay workspace compartido vinculado a este canal.",
	},
	MsgWsSharedUsage: {
		LangEnglish:            "Usage: `/workspace shared [bind <name> | route <absolute-path> | init <url> | unbind | list]`",
		LangChinese:            "用法: `/workspace shared [bind <名称> | route <绝对路径> | init <仓库地址> | unbind | list]`",
		LangTraditionalChinese: "用法: `/workspace shared [bind <名稱> | route <絕對路徑> | init <倉庫地址> | unbind | list]`",
		LangJapanese:           "使い方: `/workspace shared [bind <名前> | route <絶対パス> | init <url> | unbind | list]`",
		LangSpanish:            "Uso: `/workspace shared [bind <nombre> | route <ruta-absoluta> | init <url> | unbind | list]`",
	},
	MsgWsSharedBindSuccess: {
		LangEnglish:            "✅ Shared workspace bound: `%s`",
		LangChinese:            "✅ 共享工作区绑定成功: `%s`",
		LangTraditionalChinese: "✅ 共享工作區綁定成功: `%s`",
		LangJapanese:           "✅ 共有ワークスペースをバインドしました: `%s`",
		LangSpanish:            "✅ Workspace compartido vinculado: `%s`",
	},
	MsgWsSharedRouteSuccess: {
		LangEnglish:            "✅ Shared workspace routed: `%s`",
		LangChinese:            "✅ 共享工作区路由成功: `%s`",
		LangTraditionalChinese: "✅ 共享工作區路由成功: `%s`",
		LangJapanese:           "✅ 共有ワークスペースをルーティングしました: `%s`",
		LangSpanish:            "✅ Workspace compartido enrutado: `%s`",
	},
	MsgWsSharedUnbindSuccess: {
		LangEnglish:            "✅ Shared workspace unbound.",
		LangChinese:            "✅ 已解除共享工作区绑定。",
		LangTraditionalChinese: "✅ 已解除共享工作區綁定。",
		LangJapanese:           "✅ 共有ワークスペースのバインドを解除しました。",
		LangSpanish:            "✅ Workspace compartido desvinculado.",
	},
	MsgWsSharedListEmpty: {
		LangEnglish:            "No shared workspaces bound.",
		LangChinese:            "没有绑定的共享工作区。",
		LangTraditionalChinese: "沒有綁定的共享工作區。",
		LangJapanese:           "バインドされた共有ワークスペースがありません。",
		LangSpanish:            "No hay workspaces compartidos vinculados.",
	},
	MsgWsSharedListTitle: {
		LangEnglish:            "Shared workspaces:",
		LangChinese:            "共享工作区：",
		LangTraditionalChinese: "共享工作區：",
		LangJapanese:           "共有ワークスペース：",
		LangSpanish:            "Workspaces compartidos:",
	},
	MsgWsSharedOnlyHint: {
		LangEnglish:            "The current effective workspace comes from the shared layer. Use `/workspace shared unbind` to remove it.",
		LangChinese:            "当前生效的工作区来自 shared 层。请使用 `/workspace shared unbind` 解除绑定。",
		LangTraditionalChinese: "當前生效的工作區來自 shared 層。請使用 `/workspace shared unbind` 解除綁定。",
		LangJapanese:           "現在有効なワークスペースは shared レイヤー由来です。解除するには `/workspace shared unbind` を使用してください。",
		LangSpanish:            "El workspace efectivo actual proviene de la capa shared. Usa `/workspace shared unbind` para quitarlo.",
	},
	MsgWsNotFoundHint: {
		LangEnglish:            "No workspace found for this channel. Send a git repo URL, a local directory path, or use `/workspace init <url-or-path>`.",
		LangChinese:            "此频道未找到工作区。请发送 git 仓库地址或本地目录路径，或使用 `/workspace init <仓库地址或目录路径>`。",
		LangTraditionalChinese: "此頻道未找到工作區。請發送 git 倉庫地址或本地目錄路徑，或使用 `/workspace init <倉庫地址或目錄路徑>`。",
		LangJapanese:           "このチャンネルにワークスペースが見つかりません。git URL またはローカルディレクトリパスを送信するか、`/workspace init <urlまたはパス>` を使用してください。",
		LangSpanish:            "No se encontró workspace para este canal. Envía una URL de repo git, una ruta de directorio local, o usa `/workspace init <url-o-ruta>`.",
	},
	MsgWsNotFoundHintGitOnly: {
		LangEnglish:            "No workspace found for this channel. Send a git repo URL or use `/workspace init <git-url>`.",
		LangChinese:            "此频道未找到工作区。请发送 git 仓库地址，或使用 `/workspace init <git仓库地址>`。",
		LangTraditionalChinese: "此頻道未找到工作區。請發送 git 倉庫地址，或使用 `/workspace init <git倉庫地址>`。",
		LangJapanese:           "このチャンネルにワークスペースが見つかりません。git URL を送信するか、`/workspace init <git-url>` を使用してください。",
		LangSpanish:            "No se encontró workspace para este canal. Envía una URL de repo git o usa `/workspace init <git-url>`.",
	},
	MsgWsResolutionError: {
		LangEnglish:            "Workspace resolution error: %v",
		LangChinese:            "工作区解析错误: %v",
		LangTraditionalChinese: "工作區解析錯誤: %v",
		LangJapanese:           "ワークスペース解決エラー: %v",
		LangSpanish:            "Error de resolución de workspace: %v",
	},
	MsgWsCloneProgress: {
		LangEnglish:            "🔄 Cloning repository: %s",
		LangChinese:            "🔄 正在克隆仓库: %s",
		LangTraditionalChinese: "🔄 正在克隆倉庫: %s",
		LangJapanese:           "🔄 リポジトリをクローン中: %s",
		LangSpanish:            "🔄 Clonando repositorio: %s",
	},
	MsgWsCloneSuccess: {
		LangEnglish:            "✅ Repository cloned successfully: `%s`",
		LangChinese:            "✅ 仓库克隆成功: `%s`",
		LangTraditionalChinese: "✅ 倉庫克隆成功: `%s`",
		LangJapanese:           "✅ リポジトリのクローンに成功しました: `%s`",
		LangSpanish:            "✅ Repositorio clonado exitosamente: `%s`",
	},
	MsgWsCloneFailed: {
		LangEnglish:            "❌ Failed to clone repository: %v",
		LangChinese:            "❌ 克隆仓库失败: %v",
		LangTraditionalChinese: "❌ 克隆倉庫失敗: %v",
		LangJapanese:           "❌ リポジトリのクローンに失敗しました: %v",
		LangSpanish:            "❌ Error al clonar repositorio: %v",
	},
	MsgWsInitDirNotFound: {
		LangEnglish:            "Directory not found: `%s`. Please provide a valid directory path or a git URL.",
		LangChinese:            "目录不存在: `%s`。请提供有效的目录路径或 git 仓库地址。",
		LangTraditionalChinese: "目錄不存在: `%s`。請提供有效的目錄路徑或 git 倉庫地址。",
		LangJapanese:           "ディレクトリが見つかりません: `%s`。有効なディレクトリパスまたは git URL を指定してください。",
		LangSpanish:            "Directorio no encontrado: `%s`. Proporcione una ruta de directorio válida o una URL de git.",
	},
	MsgWsInitInvalidTarget: {
		LangEnglish:            "Please provide a git URL (e.g. `https://github.com/org/repo`) or a local directory path.",
		LangChinese:            "请提供 git 仓库地址（如 `https://github.com/org/repo`）或本地目录路径。",
		LangTraditionalChinese: "請提供 git 倉庫地址（如 `https://github.com/org/repo`）或本地目錄路徑。",
		LangJapanese:           "git URL（例: `https://github.com/org/repo`）またはローカルディレクトリパスを指定してください。",
		LangSpanish:            "Proporcione una URL de git (ej. `https://github.com/org/repo`) o una ruta de directorio local.",
	},
	MsgWsInitLocalPathsDisabled: {
		LangEnglish:            "Local directory targets are disabled for `/workspace init`. Use a git URL, or enable `workspace_init_allow_local_paths = true` for this project.",
		LangChinese:            "`/workspace init` 未启用本地目录目标。请使用 git 仓库地址，或在此项目配置 `workspace_init_allow_local_paths = true`。",
		LangTraditionalChinese: "`/workspace init` 未啟用本機目錄目標。請使用 git 倉庫地址，或在此專案配置 `workspace_init_allow_local_paths = true`。",
		LangJapanese:           "`/workspace init` ではローカルディレクトリ対象が無効です。git URL を使うか、このプロジェクトで `workspace_init_allow_local_paths = true` を有効にしてください。",
		LangSpanish:            "Los destinos de directorio local están deshabilitados para `/workspace init`. Use una URL de git o habilite `workspace_init_allow_local_paths = true` para este proyecto.",
	},
}

func (i *I18n) T(key MsgKey) string {
	i.mu.RLock()
	lang := i.currentLang()
	i.mu.RUnlock()
	return translateMessage(key, lang)
}

// TForText resolves a message from the locale of its own triggering text.
// In auto mode this deliberately ignores the mutable engine-wide detected
// language, which may belong to another concurrent or queued conversation.
func (i *I18n) TForText(key MsgKey, text string) string {
	return translateMessage(key, i.languageForText(text))
}

func translateMessage(key MsgKey, lang Language) string {
	if msg, ok := messages[key]; ok {
		if translated, ok := msg[lang]; ok {
			return translated
		}
		// Fallback: zh-TW → zh → en
		if lang == LangTraditionalChinese {
			if translated, ok := msg[LangChinese]; ok {
				return translated
			}
		}
		if msg[LangEnglish] != "" {
			return msg[LangEnglish]
		}
	}
	return string(key)
}

// RichCardCopy returns the complete lifecycle vocabulary for the active
// conversation language. Native card platforms receive this copy from the
// engine instead of embedding user-facing strings in their renderer.
func (i *I18n) RichCardCopy() RichCardCopy {
	i.mu.RLock()
	lang := i.currentLang()
	i.mu.RUnlock()
	return richCardCopyForLanguage(lang)
}

// RichCardCopyForText resolves a turn's card language from its own trigger
// instead of the engine-wide auto-detected value. This keeps concurrent
// sessions independent while still honoring an explicitly configured language.
func (i *I18n) RichCardCopyForText(text string) RichCardCopy {
	return richCardCopyForLanguage(i.languageForText(text))
}

func (i *I18n) languageForText(text string) Language {
	i.mu.RLock()
	lang := i.lang
	i.mu.RUnlock()
	if lang == LangAuto {
		lang = DetectLanguage(text)
	}
	return lang
}

func richCardCopyForLanguage(lang Language) RichCardCopy {
	t := func(key MsgKey) string { return translateMessage(key, lang) }
	return RichCardCopy{
		Thinking:             t(MsgRichCardThinking),
		CallingTools:         t(MsgRichCardCallingTools),
		Answering:            t(MsgRichCardAnswering),
		Done:                 t(MsgRichCardDone),
		Error:                t(MsgRichCardError),
		CompletedBody:        t(MsgRichCardCompletedBody),
		ErrorBody:            t(MsgRichCardErrorBody),
		PrivacyNotice:        t(MsgRichCardPrivacyNotice),
		ProgressFormat:       t(MsgRichCardProgressFormat),
		ThinkingSummary:      t(MsgRichCardThinkingSummary),
		ToolSummary:          t(MsgRichCardToolSummary),
		AnswerSummary:        t(MsgRichCardAnswerSummary),
		ErrorSummary:         t(MsgRichCardErrorSummary),
		UpstreamError:        t(MsgRichCardUpstreamError),
		UsageLimit:           t(MsgRichCardUsageLimit),
		UsageLimitBody:       t(MsgRichCardUsageLimitBody),
		UsageLimitSummary:    t(MsgRichCardUsageLimitSummary),
		ModelCapacity:        t(MsgRichCardModelCapacity),
		ModelCapacityBody:    t(MsgRichCardModelCapacityBody),
		ModelCapacitySummary: t(MsgRichCardModelCapacitySummary),
		AuthRequired:         t(MsgRichCardAuthRequired),
		AuthRequiredBody:     t(MsgRichCardAuthRequiredBody),
		AuthRequiredSummary:  t(MsgRichCardAuthRequiredSummary),
		Steering:             t(MsgRichCardSteering),
		Stopped:              t(MsgRichCardStopped),
		StoppedBody:          t(MsgRichCardStoppedBody),
		Redirected:           t(MsgRichCardRedirected),
		RedirectedBody:       t(MsgRichCardRedirectedBody),
		RedirectedSummary:    t(MsgRichCardRedirectedSummary),
		ReplyFooterDuration:  replyFooterDurationCopyForLanguage(lang),
	}
}

func replyFooterDurationCopyForLanguage(lang Language) ReplyFooterDurationCopy {
	return ReplyFooterDurationCopy{
		LessThanSecond: translateMessage(MsgReplyFooterElapsedLessThanSecond, lang),
		SecondsFormat:  translateMessage(MsgReplyFooterElapsedSeconds, lang),
		MinutesFormat:  translateMessage(MsgReplyFooterElapsedMinutes, lang),
		HoursFormat:    translateMessage(MsgReplyFooterElapsedHours, lang),
	}
}

func (i *I18n) Tf(key MsgKey, args ...interface{}) string {
	template := i.T(key)
	return fmt.Sprintf(template, args...)
}

// MacPermissionCopy supplies the native assistant with its localized labels.
// The Mac's preferred language is independent of any active chat.
func MacPermissionCopy(locale string) map[string]string {
	const prefix = "mac_setup_"
	i := NewI18n(Language(locale))
	labels := make(map[string]string)
	for key := range messages {
		if len(key) > len(prefix) && key[:len(prefix)] == prefix {
			labels[string(key[len(prefix):])] = i.T(key)
		}
	}
	return labels
}
