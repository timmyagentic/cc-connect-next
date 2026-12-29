package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/timmyagentic/codex-on-lark/core"
	"github.com/timmyagentic/codex-on-lark/internal/identity"
)

func setupDomainDisplayName(platform string) string {
	if strings.EqualFold(strings.TrimSpace(platform), "lark") {
		return "Lark"
	}
	return "Feishu"
}

func setupStepCodexCheck(lang core.Language, project, workDir string) string {
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf("[1/4] 正在检查本机 Codex 登录状态（项目：%s，目录：%s）...", project, workDir)
	case core.LangTraditionalChinese:
		return fmt.Sprintf("[1/4] 正在檢查本機 Codex 登入狀態（專案：%s，目錄：%s）...", project, workDir)
	case core.LangJapanese:
		return fmt.Sprintf("[1/4] ローカルの Codex ログイン状態を確認中（プロジェクト: %s、ディレクトリ: %s）...", project, workDir)
	case core.LangSpanish:
		return fmt.Sprintf("[1/4] Comprobando el inicio de sesión local de Codex (proyecto: %s, directorio: %s)...", project, workDir)
	default:
		return fmt.Sprintf("[1/4] Checking local Codex sign-in (project: %s, directory: %s)...", project, workDir)
	}
}

func setupCodexNextStep(lang core.Language) string {
	if runtime.GOOS == "darwin" && strings.TrimSpace(os.Getenv("CODEX_CLI_PATH")) == "" {
		return core.NewI18n(lang).Tf(core.MsgSetupDesktopCodex, identity.Command())
	}
	return core.NewI18n(lang).T(core.MsgSetupCheckCodex) + " " + setupCLISignIn(lang)
}

func setupCLISignIn(lang core.Language) string {
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf("下一步：在终端运行 `codex` 或 `codex login` 完成登录后，回到当前项目目录重新运行 `%s feishu setup`（当前未修改任何配置）。", identity.Command())
	case core.LangTraditionalChinese:
		return fmt.Sprintf("下一步：在終端執行 `codex` 或 `codex login` 完成登入後，回到目前專案目錄重新執行 `%s feishu setup`（目前未修改任何設定）。", identity.Command())
	case core.LangJapanese:
		return fmt.Sprintf("次の手順: ターミナルで `codex` または `codex login` を実行してログインした後、このプロジェクトディレクトリで `%s feishu setup` を再実行してください（設定は変更されていません）。", identity.Command())
	case core.LangSpanish:
		return fmt.Sprintf("Siguiente paso: ejecuta `codex` o `codex login` en la terminal y vuelve a ejecutar `%s feishu setup` en este directorio (no se modificó ninguna configuración).", identity.Command())
	default:
		return fmt.Sprintf("Next step: run `codex` or `codex login` to sign in, then re-run `%s feishu setup` in this project directory (no configuration was changed).", identity.Command())
	}
}

func setupStepScanIntro(lang core.Language, project, workDir string) string {
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf(
			"[2/4] 准备扫码接入飞书 / Lark（自动识别双域）\n"+
				"   项目：%s\n"+
				"   工作目录：%s\n"+
				"   执行范围：Codex Full Access (yolo) — 无逐步确认与沙箱限制，以该目录为起点可能读写项目目录之外的文件、执行命令并访问网络（仍受操作系统权限与隐私规则约束）；接入后可随时用 /mode 或 config.toml 调低权限。\n"+
				"   访问范围：默认仅绑定当前扫码人身份；若该应用在飞书/Lark 中仅对你本人可见，将同时允许在可信群里被 @ 触发。",
			project, workDir,
		)
	case core.LangTraditionalChinese:
		return fmt.Sprintf(
			"[2/4] 準備掃碼接入飛書 / Lark（自動識別雙網域）\n"+
				"   專案：%s\n"+
				"   工作目錄：%s\n"+
				"   執行範圍：Codex Full Access (yolo) — 無逐步確認與沙箱限制，以該目錄為起點可能讀寫專案目錄之外的檔案、執行命令並存取網路（仍受作業系統權限與隱私規則約束）；接入後可隨時透過 /mode 或 config.toml 調整權限。\n"+
				"   存取範圍：預設僅綁定目前掃碼者身分；若該應用僅對你本人可見，將同時允許在可信群組中被 @ 觸發。",
			project, workDir,
		)
	case core.LangJapanese:
		return fmt.Sprintf(
			"[2/4] Feishu / Lark の QR 連携を開始します（ドメイン自動判別）\n"+
				"   プロジェクト: %s\n"+
				"   作業ディレクトリ: %s\n"+
				"   実行権限: Codex Full Access (yolo) — 確認やサンドボックス制限なしで動作し、このディレクトリを起点にプロジェクト外のファイル読み書き・コマンド実行・ネットワークアクセスを行う可能性があります（OS の権限とプライバシー設定の範囲で制限されます。後から /mode または config.toml で変更可能）。\n"+
				"   アクセス範囲: 既定では確認済みのスキャン本人のみ利用可能です（アプリが本人のみに公開されている場合は信頼できるグループでの @ メンションも有効になります）。",
			project, workDir,
		)
	case core.LangSpanish:
		return fmt.Sprintf(
			"[2/4] Listo para escanear en Feishu / Lark (detección automática de dominio)\n"+
				"   Proyecto: %s\n"+
				"   Directorio de trabajo: %s\n"+
				"   Ejecución: Codex Full Access (yolo) — sin confirmación por paso ni aislamiento de sandbox; partiendo de este directorio puede leer/editar archivos fuera del proyecto, ejecutar comandos y acceder a la red dentro de los permisos y reglas de privacidad del sistema (puedes cambiarlo después con /mode o config.toml).\n"+
				"   Acceso: restringido inicialmente a tu identidad verificada al escanear.",
			project, workDir,
		)
	default:
		return fmt.Sprintf(
			"[2/4] Ready to scan with Feishu / Lark (auto-detects domain)\n"+
				"   Project:   %s\n"+
				"   Work dir:  %s\n"+
				"   Execution: Codex Full Access (yolo) — runs without per-step confirmation or sandbox limits; starting from this directory it may read/edit files outside the project, run shell commands, and access the network subject to OS permissions and privacy rules (adjustable later via /mode or config.toml).\n"+
				"   Access:    Scoped to your verified scanner identity; if the app is visible only to you in Feishu/Lark, trusted group @mentions with recent context are also enabled.",
			project, workDir,
		)
	}
}

func setupStepSavedConfig(lang core.Language, project, platform, configPath string) string {
	domain := setupDomainDisplayName(platform)
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf("[3/4] 已保存项目 %q 的 %s 机器人配置到 %s（尚未确认上线）。正在核验权限与后台连接...", project, domain, configPath)
	case core.LangTraditionalChinese:
		return fmt.Sprintf("[3/4] 已儲存專案 %q 的 %s 機器人設定到 %s（尚未確認上線）。正在核驗權限與背景連線...", project, domain, configPath)
	case core.LangJapanese:
		return fmt.Sprintf("[3/4] プロジェクト %q の %s ボット設定を %s に保存しました（まだオンライン未確認）。権限とバックグラウンド接続を確認します...", project, domain, configPath)
	case core.LangSpanish:
		return fmt.Sprintf("[3/4] Configuración del bot %s guardada para %q en %s (aún no verificado en línea). Verificando servicio...", domain, project, configPath)
	default:
		return fmt.Sprintf("[3/4] Saved %s bot configuration for project %q in %s (saved only, not online yet). Preparing background connection...", domain, project, configPath)
	}
}

func setupStepStartingService(lang core.Language, project, platform string) string {
	domain := setupDomainDisplayName(platform)
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf("[4/4] 正在启动后台服务并核验项目 %q 的 %s 目标机器人上线状态...", project, domain)
	case core.LangTraditionalChinese:
		return fmt.Sprintf("[4/4] 正在啟動背景服務並核驗專案 %q 的 %s 目標機器人上線狀態...", project, domain)
	case core.LangJapanese:
		return fmt.Sprintf("[4/4] バックグラウンドサービスを起動し、プロジェクト %q の %s ボットの接続を確認中...", project, domain)
	case core.LangSpanish:
		return fmt.Sprintf("[4/4] Iniciando el servicio en segundo plano y verificando el bot %s para %q...", domain, project)
	default:
		return fmt.Sprintf("[4/4] Starting background service and verifying %s target bot for project %q...", domain, project)
	}
}

func setupStepResuming(lang core.Language, project, platform string) string {
	domain := setupDomainDisplayName(platform)
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf("继续完成未结束的首次接入（项目：%s，平台：%s，复用已保存机器人，无需重新扫码）...", project, domain)
	case core.LangTraditionalChinese:
		return fmt.Sprintf("繼續完成未結束的首次接入（專案：%s，平台：%s，沿用已儲存機器人，無須重新掃碼）...", project, domain)
	case core.LangJapanese:
		return fmt.Sprintf("中断した初回セットアップを再開します（プロジェクト: %s、プラットフォーム: %s、保存済みボットを再利用）...", project, domain)
	case core.LangSpanish:
		return fmt.Sprintf("Reanudando la configuración inicial pendiente (proyecto: %s, plataforma: %s, reutilizando el bot guardado sin volver a escanear)...", project, domain)
	default:
		return fmt.Sprintf("Resuming unfinished setup for project %q (%s, reusing saved bot without scanning again)...", project, domain)
	}
}

func setupServiceFailureNextStep(lang core.Language, configPath string) string {
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf("下一步：运行 `%[1]s daemon status` 查看服务状态，处理异常后回到当前项目目录重跑 `%[1]s feishu setup` 继续（无需重新扫码）；也可前台排查：`%[1]s --config %[2]q`。", identity.Command(), configPath)
	case core.LangTraditionalChinese:
		return fmt.Sprintf("下一步：執行 `%[1]s daemon status` 檢視服務狀態，排除問題後回到目前專案目錄重跑 `%[1]s feishu setup` 繼續（無須重新掃碼）；也可前景排查：`%[1]s --config %[2]q`。", identity.Command(), configPath)
	case core.LangJapanese:
		return fmt.Sprintf("次の手順: `%[1]s daemon status` でサービス状態を確認し、解決後にこのディレクトリで `%[1]s feishu setup` を再実行してください（再スキャン不要）。フォアグラウンド確認: `%[1]s --config %[2]q`。", identity.Command(), configPath)
	case core.LangSpanish:
		return fmt.Sprintf("Siguiente paso: ejecuta `%[1]s daemon status`, corrige el problema y vuelve a ejecutar `%[1]s feishu setup` en este directorio sin volver a escanear (o prueba en primer plano: `%[1]s --config %[2]q`).", identity.Command(), configPath)
	default:
		return fmt.Sprintf("Next step: run `%[1]s daemon status`, resolve the issue, and re-run `%[1]s feishu setup` in this directory without scanning again (or test in foreground: `%[1]s --config %[2]q`).", identity.Command(), configPath)
	}
}

func setupReadyFirstTaskCue(lang core.Language, project, platform, allowFrom string) string {
	domain := setupDomainDisplayName(platform)
	accessLine := ""
	switch lang {
	case core.LangChinese:
		if allowFrom != "*" && allowFrom != "" {
			accessLine = fmt.Sprintf("   访问范围：私聊仅限配置的 allow_from（%s）。\n", allowFrom)
		}
		return fmt.Sprintf("   项目：%s（%s）· 执行权限：Codex Full Access (yolo)\n%s   提示：本工具不会代你发送测试消息；请在上方打开机器人私聊并亲自发送第一条真实任务，收到回复即代表完整链路已跑通。", project, domain, accessLine)
	case core.LangTraditionalChinese:
		if allowFrom != "*" && allowFrom != "" {
			accessLine = fmt.Sprintf("   存取範圍：私訊僅限設定的 allow_from（%s）。\n", allowFrom)
		}
		return fmt.Sprintf("   專案：%s（%s）· 執行權限：Codex Full Access (yolo)\n%s   提示：本工具不會代你發送測試訊息；請在上方開啟機器人私訊並親自發送第一個真實任務，收到回覆即代表完整鏈路已跑通。", project, domain, accessLine)
	case core.LangJapanese:
		if allowFrom != "*" && allowFrom != "" {
			accessLine = fmt.Sprintf("   アクセス範囲: 個別チャットは設定済み allow_from（%s）のみ。\n", allowFrom)
		}
		return fmt.Sprintf("   プロジェクト: %s（%s）・実行権限: Codex Full Access (yolo)\n%s   メモ: テストメッセージは自動送信しません。上のリンクからボットとの個別チャットを開き、最初の実際の依頼を送って返信を確認してください。", project, domain, accessLine)
	case core.LangSpanish:
		if allowFrom != "*" && allowFrom != "" {
			accessLine = fmt.Sprintf("   Acceso: chat privado limitado al allow_from configurado (%s).\n", allowFrom)
		}
		return fmt.Sprintf("   Proyecto: %s (%s) · Ejecución: Codex Full Access (yolo)\n%s   Nota: no enviamos tareas en tu nombre; abre el chat privado arriba y envía tu primera tarea real para confirmar la respuesta.", project, domain, accessLine)
	default:
		if allowFrom != "*" && allowFrom != "" {
			accessLine = fmt.Sprintf("   Access: private chat limited to configured allow_from (%s).\n", allowFrom)
		}
		return fmt.Sprintf("   Project: %s (%s) · Execution: Codex Full Access (yolo)\n%s   Note: we do not send a test task on your behalf — open the bot DM above and send your first real task to confirm a live reply.", project, domain, accessLine)
	}
}

func setupReadyGroupOnlyCue(lang core.Language, project, platform, botName, allowFrom string) string {
	domain := setupDomainDisplayName(platform)
	switch lang {
	case core.LangChinese:
		return fmt.Sprintf(
			"后台已连接（仅允许群聊，group_only = true）。机器人「%s」已就绪，但当前配置禁用了私聊，因此不提供私聊入口。\n"+
				"   项目：%s（%s）· allow_from：%s\n"+
				"   提示：请在允许的群聊中 @ 该机器人亲自发送第一条真实任务（如需开启私聊，请在 config.toml 中关闭 group_only 后重启服务）。",
			botName, project, domain, allowFrom,
		)
	case core.LangTraditionalChinese:
		return fmt.Sprintf(
			"背景服務已連接（僅允許群組，group_only = true）。機器人「%s」已就緒，但目前設定停用了私訊，因此不提供私訊入口。\n"+
				"   專案：%s（%s）· allow_from：%s\n"+
				"   提示：請在允許的群組中 @ 該機器人親自發送第一個真實任務（如需開啟私訊，請於 config.toml 關閉 group_only 後重啟服務）。",
			botName, project, domain, allowFrom,
		)
	case core.LangJapanese:
		return fmt.Sprintf(
			"バックグラウンド接続完了（グループ専用: group_only = true）。ボット「%s」は稼働中ですが、個別チャットは無効のため DM リンクは表示しません。\n"+
				"   プロジェクト: %s（%s）・allow_from: %s\n"+
				"   メモ: 許可されたグループで @ メンションして最初の依頼を送ってください（個別チャットを使う場合は config.toml で group_only を無効にして再起動してください）。",
			botName, project, domain, allowFrom,
		)
	case core.LangSpanish:
		return fmt.Sprintf(
			"Conectado en segundo plano (solo grupos, group_only = true). El bot %s está en línea, pero los mensajes privados están deshabilitados, por lo que no se muestra enlace de chat privado.\n"+
				"   Proyecto: %s (%s) · allow_from: %s\n"+
				"   Nota: menciona al bot en un grupo permitido para enviar tu primera tarea real (o desactiva group_only en config.toml y reinicia).",
			botName, project, domain, allowFrom,
		)
	default:
		return fmt.Sprintf(
			"Connected in the background (group-only mode, group_only = true). Bot %s is online, but private chats are disabled so no DM link is shown.\n"+
				"   Project: %s (%s) · allow_from: %s\n"+
				"   Note: mention the bot in an allowed group to send your first real task (or disable group_only in config.toml and restart for DM access).",
			botName, project, domain, allowFrom,
		)
	}
}
