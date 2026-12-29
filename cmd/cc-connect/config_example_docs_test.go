package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"

	ccconnect "github.com/timmyagentic/cc-connect-next"
	"github.com/timmyagentic/cc-connect-next/config"
	"github.com/timmyagentic/cc-connect-next/core"
)

var (
	commentedTOMLHeaderRe = regexp.MustCompile(`^#\s*(\[{1,2}[A-Za-z0-9_.-]+\]{1,2})\s*(?:#.*)?$`)
	commentedTOMLKeyRe    = regexp.MustCompile(`^#\s*([A-Za-z_][A-Za-z0-9_]*\s*=\s*.+)$`)
)

func TestConfigExampleTOML_ParsesAndMatchesCompiledContract(t *testing.T) {
	raw := ccconnect.ConfigExampleTOML
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load(config.example.toml) failed: %v", err)
	}
	annotateUnknownPluginConfigKeys(cfg)
	if len(cfg.UnknownConfigKeys) != 0 {
		t.Fatalf("config.example.toml has unknown config keys: %v", cfg.UnknownConfigKeys)
	}
	if len(cfg.Projects) != 1 {
		t.Fatalf("active project count = %d, want 1 minimal runnable project", len(cfg.Projects))
	}

	proj := cfg.Projects[0]
	if proj.Agent.Type != "codex" {
		t.Fatalf("project agent type = %q, want codex", proj.Agent.Type)
	}
	if err := core.ValidateAgentOptions(proj.Agent.Type, proj.Agent.Options); err != nil {
		t.Fatalf("ValidateAgentOptions(codex) failed: %v", err)
	}
	if len(proj.Platforms) != 1 || proj.Platforms[0].Type != "feishu" {
		t.Fatalf("project platforms = %+v, want 1 feishu platform", proj.Platforms)
	}
	plat := proj.Platforms[0]
	if err := core.ValidatePlatformOptions(plat.Type, plat.Options); err != nil {
		t.Fatalf("ValidatePlatformOptions(feishu) failed: %v", err)
	}

	if allowFrom, _ := plat.Options["allow_from"].(string); allowFrom != config.PlaceholderFeishuAllowFrom {
		t.Fatalf("allow_from = %q, want fail-closed placeholder %q", allowFrom, config.PlaceholderFeishuAllowFrom)
	}
	if got := config.FindStarterPlaceholders(cfg); len(got) != 3 {
		t.Fatalf("FindStarterPlaceholders() = %+v, want 3 placeholders (work_dir, app_id, app_secret)", got)
	}

	for _, forbidden := range []string{
		`type = "claudecode"`, `type = "cursor"`, `type = "gemini"`, `type = "opencode"`,
		`type = "acp"`, `type = "devin"`, `type = "telegram"`, `type = "slack"`,
		`type = "discord"`, `type = "dingtalk"`, `type = "wecom"`, `type = "weixin"`,
		`type = "qq"`, `type = "qqbot"`, `type = "matrix"`, `type = "weibo"`, `type = "line"`,
	} {
		if strings.Contains(raw, forbidden) {
			t.Errorf("config.example.toml still contains removed adapter %s", forbidden)
		}
	}
}

func TestConfigExampleTOML_UncommentedInPlaceMatchesSchemaAndTables(t *testing.T) {
	// Uncomment every commented TOML header/key in place without reordering any line.
	// This guarantees top-level scalars stay before the first [table] and every
	// optional sub-table/array lands under its real parent in config.example.toml.
	t.Setenv("OPENAI_API_KEY", "fixture-openai-key")
	t.Setenv("CC_MANAGEMENT_TOKEN", "fixture-mgmt-token")
	t.Setenv("CC_BRIDGE_TOKEN", "fixture-bridge-token")

	var lines []string
	for _, line := range strings.Split(ccconnect.ConfigExampleTOML, "\n") {
		if m := commentedTOMLHeaderRe.FindStringSubmatch(line); m != nil {
			lines = append(lines, m[1])
			continue
		}
		if m := commentedTOMLKeyRe.FindStringSubmatch(line); m != nil {
			lines = append(lines, m[1])
			continue
		}
		lines = append(lines, line)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "uncommented.toml")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("uncommenting config.example.toml in place failed config.Load: %v", err)
	}
	annotateUnknownPluginConfigKeys(cfg)
	if len(cfg.UnknownConfigKeys) != 0 {
		t.Fatalf("uncommented config.example.toml has misplaced/unknown keys: %v", cfg.UnknownConfigKeys)
	}

	// Confirm top-level scalars landed at root (not inside a project/platform table).
	if cfg.Language != "zh" || cfg.UpdateChannel != "stable" || cfg.AttachmentSend != "on" {
		t.Fatalf("top-level scalars misplaced: language=%q update_channel=%q attachment_send=%q",
			cfg.Language, cfg.UpdateChannel, cfg.AttachmentSend)
	}
	if len(cfg.Providers) != 1 || cfg.Providers[0].Name != "openai" {
		t.Fatalf("global [[providers]] = %+v, want 1 openai provider", cfg.Providers)
	}
	if len(cfg.Projects) != 2 {
		t.Fatalf("uncommented projects = %d, want 2 (my-project + workspace-hub)", len(cfg.Projects))
	}
	if len(cfg.Projects[0].Platforms) != 2 || cfg.Projects[0].Platforms[0].Type != "feishu" || cfg.Projects[0].Platforms[1].Type != "lark" {
		t.Fatalf("projects[0] platforms = %+v, want [feishu lark]", cfg.Projects[0].Platforms)
	}
	if cfg.Projects[1].Mode != "multi-workspace" || cfg.Projects[1].Agent.Options["backend"] != "exec" {
		t.Fatalf("projects[1] = mode:%q backend:%v, want multi-workspace + exec",
			cfg.Projects[1].Mode, cfg.Projects[1].Agent.Options["backend"])
	}

	for _, proj := range cfg.Projects {
		if err := core.ValidateAgentOptions(proj.Agent.Type, proj.Agent.Options); err != nil {
			t.Fatalf("project %q ValidateAgentOptions failed: %v", proj.Name, err)
		}
		for _, plat := range proj.Platforms {
			if err := core.ValidatePlatformOptions(plat.Type, plat.Options); err != nil {
				t.Fatalf("project %q platform %q ValidatePlatformOptions failed: %v", proj.Name, plat.Type, err)
			}
		}
	}
}

func TestDocsLinksAndAnchorsAreValid(t *testing.T) {
	root := filepath.Join("..", "..")
	files := []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "README.en.md"),
		filepath.Join(root, "README.zh-CN.md"),
		filepath.Join(root, "INSTALL.md"),
		filepath.Join(root, "AGENTS.md"),
		filepath.Join(root, "CONTRIBUTING.md"),
		filepath.Join(root, "npm", "README.md"),
	}
	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
			files = append(files, filepath.Join(root, "docs", entry.Name()))
		}
	}

	anchorCache := make(map[string]map[string]bool)
	mdLinkRe := regexp.MustCompile(`!?\[[^\]]*\]\(([^)]+)\)`)
	htmlHrefRe := regexp.MustCompile(`<a\s+[^>]*href="([^"]+)"`)

	for _, filePath := range files {
		data, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("read %s: %v", filePath, err)
		}
		stripped := stripCodeBlocksAndInlineCode(string(data))
		var targets []string
		for _, m := range mdLinkRe.FindAllStringSubmatch(stripped, -1) {
			targets = append(targets, m[1])
		}
		for _, m := range htmlHrefRe.FindAllStringSubmatch(stripped, -1) {
			targets = append(targets, m[1])
		}
		for _, rawTarget := range targets {
			target := strings.TrimSpace(rawTarget)
			if fields := strings.Fields(target); len(fields) > 0 {
				target = fields[0]
			}
			target = strings.Trim(target, "<>")
			if target == "" || strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") {
				continue
			}

			pathPart, fragment, hasFragment := strings.Cut(target, "#")
			targetFile := filePath
			if pathPart != "" {
				targetFile = filepath.Clean(filepath.Join(filepath.Dir(filePath), pathPart))
				info, statErr := os.Stat(targetFile)
				if statErr != nil {
					t.Errorf("%s: broken relative link %q", relToRoot(root, filePath), rawTarget)
					continue
				}
				if info.IsDir() {
					continue
				}
			}
			if hasFragment && strings.HasSuffix(targetFile, ".md") {
				if decoded, decErr := url.PathUnescape(fragment); decErr == nil {
					fragment = decoded
				}
				anchors, ok := anchorCache[targetFile]
				if !ok {
					rawTargetDoc, readErr := os.ReadFile(targetFile)
					if readErr != nil {
						t.Fatalf("read %s: %v", targetFile, readErr)
					}
					anchors = extractMarkdownAnchors(string(rawTargetDoc))
					anchorCache[targetFile] = anchors
				}
				if !anchors[fragment] && !anchors[strings.ToLower(fragment)] {
					t.Errorf("%s: broken anchor %q in %s", relToRoot(root, filePath), rawTarget, relToRoot(root, targetFile))
				}
			}
		}
	}
}

func TestUserDocsAndMetadataStayAlignedWithCodexFeishuScope(t *testing.T) {
	root := filepath.Join("..", "..")

	for _, rel := range []string{
		"docs/dingtalk.md", "docs/discord.md", "docs/matrix.md", "docs/matrix.zh-CN.md",
		"docs/max-webhook.md", "docs/qq.md", "docs/qqbot.md", "docs/slack.md",
		"docs/slack-app-manifest.json", "docs/slack-feature-inventory.md",
		"docs/telegram.md", "docs/wecom.md", "docs/weibo.md", "docs/weixin.md",
		"docs/wps-xiezuo.md", ".github/ISSUE_TEMPLATE/platform_agent_request.yml",
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); err == nil {
			t.Errorf("obsolete file still exists: %s", rel)
		}
	}

	pkgRaw, err := os.ReadFile(filepath.Join(root, "npm", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Name     string            `json:"name"`
		Keywords []string          `json:"keywords"`
		Bin      map[string]string `json:"bin"`
	}
	if err := json.Unmarshal(pkgRaw, &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Name == "" || pkg.Bin[pkg.Name] != "run.js" {
		t.Errorf("npm/package.json must declare a package name with matching run.js bin: name=%q bin=%v", pkg.Name, pkg.Bin)
	}
	for _, docRel := range []string{"README.md", "README.en.md", "INSTALL.md"} {
		docRaw, readErr := os.ReadFile(filepath.Join(root, docRel))
		if readErr != nil {
			t.Fatal(readErr)
		}
		docText := string(docRaw)
		if !strings.Contains(docText, "npm install -g "+pkg.Name) || !strings.Contains(docText, pkg.Name+" feishu setup") {
			t.Errorf("%s install/setup commands do not match npm/package.json package/bin %q", docRel, pkg.Name)
		}
	}
	for _, want := range []string{"codex", "feishu", "lark"} {
		if !slices.Contains(pkg.Keywords, want) {
			t.Errorf("npm/package.json keywords %v missing %q", pkg.Keywords, want)
		}
	}
	for _, removed := range []string{"claude-code", "dingtalk", "slack", "telegram", "discord", "line", "wechat-work"} {
		if slices.Contains(pkg.Keywords, removed) {
			t.Errorf("npm/package.json keywords %v still contains removed keyword %q", pkg.Keywords, removed)
		}
	}

	for _, tpl := range []string{
		".github/ISSUE_TEMPLATE/bug_report.yml",
		".github/ISSUE_TEMPLATE/feature_request.yml",
	} {
		raw, err := os.ReadFile(filepath.Join(root, tpl))
		if err != nil {
			t.Fatal(err)
		}
		for _, stale := range []string{"Claude Code", "Cursor Agent", "Gemini CLI", "DingTalk", "Telegram", "Slack", "Discord", "WeChat Work"} {
			if strings.Contains(string(raw), stale) {
				t.Errorf("%s still mentions removed adapter %q", tpl, stale)
			}
		}
	}

	for _, rel := range []string{
		"README.md", "README.en.md", "INSTALL.md", "npm/README.md",
		"docs/getting-started.zh-CN.md", "docs/getting-started.md",
		"docs/feishu.md", "docs/usage.zh-CN.md", "docs/usage.md",
	} {
		raw, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		for _, stale := range []string{
			`type = "claudecode"`, `type = "weixin"`, `type = "telegram"`,
			`cc-connect-next weixin`, `docs/weixin.md`, `docs/telegram.md`,
			`docs/slack.md`, `docs/discord.md`, `docs/dingtalk.md`, `docs/wecom.md`,
		} {
			if strings.Contains(string(raw), stale) {
				t.Errorf("%s still contains obsolete snippet/link %q", rel, stale)
			}
		}
	}
}

func relToRoot(root, p string) string {
	if rel, err := filepath.Rel(root, p); err == nil {
		return filepath.ToSlash(rel)
	}
	return p
}

func scanNonFencedLines(md string, fn func(line string)) {
	inFence := false
	fenceChar := byte(0)
	fenceLen := 0
	for _, line := range strings.Split(md, "\n") {
		trimmed := strings.TrimLeft(line, " \t")
		if len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			ch := trimmed[0]
			n := 0
			for n < len(trimmed) && trimmed[n] == ch {
				n++
			}
			if n >= 3 {
				if !inFence {
					inFence, fenceChar, fenceLen = true, ch, n
					continue
				}
				if ch == fenceChar && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
					inFence = false
					continue
				}
			}
		}
		if !inFence {
			fn(line)
		}
	}
}

func stripCodeBlocksAndInlineCode(md string) string {
	var out strings.Builder
	inlineCodeRe := regexp.MustCompile("`+[^`]*`+")
	scanNonFencedLines(md, func(line string) {
		out.WriteString(inlineCodeRe.ReplaceAllString(line, ""))
		out.WriteByte('\n')
	})
	return out.String()
}

var (
	htmlIDAnchorRe = regexp.MustCompile(`<a\s+[^>]*(?:id|name)="([^"]+)"`)
	mdInlineLinkRe = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
)

func extractMarkdownAnchors(md string) map[string]bool {
	anchors := make(map[string]bool)
	counts := make(map[string]int)
	scanNonFencedLines(md, func(line string) {
		for _, m := range htmlIDAnchorRe.FindAllStringSubmatch(line, -1) {
			anchors[m[1]] = true
		}
		trimmed := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trimmed, "#") {
			return
		}
		level := 0
		for level < len(trimmed) && trimmed[level] == '#' {
			level++
		}
		if level > 6 || level >= len(trimmed) || (trimmed[level] != ' ' && trimmed[level] != '\t') {
			return
		}
		heading := strings.TrimRight(strings.TrimSpace(trimmed[level:]), "# \t")
		heading = mdInlineLinkRe.ReplaceAllString(heading, "$1")
		heading = strings.NewReplacer("`", "", "*", "").Replace(strings.ToLower(strings.TrimSpace(heading)))
		var slug strings.Builder
		for _, r := range heading {
			switch {
			case r == ' ':
				slug.WriteByte('-')
			case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r):
				slug.WriteRune(r)
			}
		}
		if s := slug.String(); s != "" {
			if n := counts[s]; n == 0 {
				anchors[s] = true
			} else {
				anchors[s+"-"+strconv.Itoa(n)] = true
			}
			counts[s]++
		}
	})
	return anchors
}
