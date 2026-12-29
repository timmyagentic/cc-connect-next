package larkcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/timmyagentic/codex-on-lark/internal/identity"
	"github.com/timmyagentic/codex-on-lark/internal/processgroup"
)

const (
	// ProfilePrefix is the default prefix for codex-on-lark managed lark-cli profiles.
	ProfilePrefix = "codex-on-lark-"

	// UnboundProfileSentinel is injected into LARKSUITE_CLI_PROFILE when the
	// receiving bot does not have a verified lark-cli profile. lark-cli treats
	// an unknown profile name as a hard config error rather than falling back
	// to the user's global default personal profile.
	UnboundProfileSentinel = "__cc_connect_next_unverified_bot_profile__"

	defaultProbeTimeout   = 10 * time.Second
	defaultInstallTimeout = 90 * time.Second
)

// Status classifies the usability of the local lark-cli binary and its
// embedded Skills interface.
type Status string

const (
	StatusReady    Status = "ready"
	StatusMissing  Status = "missing"
	StatusOutdated Status = "outdated"
	StatusBroken   Status = "broken"
	StatusTimeout  Status = "timeout"
)

// ProfileStatus classifies whether a bot's lark-cli profile is verified for
// the exact target app_id and bot identity.
type ProfileStatus string

const (
	ProfileReady     ProfileStatus = "ready"
	ProfileUnbound   ProfileStatus = "unbound"
	ProfileAmbiguous ProfileStatus = "ambiguous"
	ProfileMismatch  ProfileStatus = "mismatch"
	ProfileError     ProfileStatus = "error"
)

// ProbeResult captures the read-only health and built-in Skills capability of
// the local official lark-cli binary.
type ProbeResult struct {
	Status          Status
	BinaryPath      string
	BinDir          string
	Version         string
	SkillsSupported bool
	SkillCount      int
	Reason          string
	ReasonZH        string
	Remediation     string
	RemediationZH   string
}

// Target identifies one configured Feishu/Lark bot to bind or verify.
type Target struct {
	ProjectName   string
	PlatformType  string // "feishu" or "lark"
	PlatformIndex int    // 1-based among Feishu/Lark platforms in ProjectName
	AppID         string
	AppSecret     string
}

// SetupOptions controls EnsureProfile behavior.
type SetupOptions struct {
	InstallIfMissing  bool
	UpgradeIfOutdated bool
	PreserveDefaults  bool
	ProfileName       string
}

// SetupResult reports the outcome of EnsureProfile.
type SetupResult struct {
	Probe           ProbeResult
	ProfileName     string
	PreviousProfile string
	Installed       bool
	Upgraded        bool
	Reused          bool
}

// Profile describes one entry returned by `lark-cli profile list`.
type Profile struct {
	Name      string `json:"name"`
	AppID     string `json:"appId"`
	Brand     string `json:"brand"`
	Active    bool   `json:"active"`
	Effective bool   `json:"effective"`
}

// WhoAmI describes the effective identity returned by `lark-cli whoami --as bot`.
type WhoAmI struct {
	Profile     string `json:"profile"`
	AppID       string `json:"appId"`
	Identity    string `json:"identity"`
	Available   bool   `json:"available"`
	TokenStatus string `json:"tokenStatus"`
}

// ProfileResolution reports read-only bot profile resolution and verification.
type ProfileResolution struct {
	Status        ProfileStatus
	ProfileName   string
	AppID         string
	Reason        string
	ReasonZH      string
	Remediation   string
	RemediationZH string
}

// Process abstracts subprocess lookup and execution so callers and tests can
// inject deterministic fakes without mutating the host environment.
type Process interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, name string, args []string, stdin string, secrets ...string) (stdout, stderr string, err error)
}

// RealProcess discovers and executes real local binaries safely.
type RealProcess struct {
	// LookupDirs overrides fallback binary directories when non-nil (for tests).
	LookupDirs []string
}

// LookPath resolves name via PATH first, then searches standard user/system
// Node/npm installation directories (NVM, Homebrew, Volta, fnm, etc.) so
// launchd/systemd daemons find the same lark-cli / npm binary as login shells.
func (r RealProcess) LookPath(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	} else if !errors.Is(err, exec.ErrNotFound) || strings.ContainsAny(name, `/\`) {
		return "", err
	}
	if name != "lark-cli" && name != "npm" {
		return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	dirs := r.LookupDirs
	if dirs == nil {
		dirs = defaultBinarySearchDirs()
	}
	if found := findExecutableInDirs(name, dirs); found != "" {
		return found, nil
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// Run executes a subprocess with secret-filtered environment, disabled CLI
// update/skills banners, and the binary's own directory prepended to PATH so
// Node shebang launchers (`#!/usr/bin/env node`) work under minimal daemon PATHs.
func (r RealProcess) Run(ctx context.Context, name string, args []string, stdin string, secrets ...string) (string, string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if ctx.Done() != nil {
		processgroup.Prepare(cmd)
		cmd.Cancel = func() error { return processgroup.Kill(cmd) }
		cmd.WaitDelay = time.Second
	}
	env := FilterChildEnv(os.Environ(), secrets...)
	if filepath.IsAbs(name) {
		env = PrependPathEnv(env, filepath.Dir(name))
	}
	cmd.Env = append(env,
		"LARKSUITE_CLI_NO_UPDATE_NOTIFIER=1",
		"LARKSUITE_CLI_NO_SKILLS_NOTIFIER=1",
	)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// DiscoverBinaryDir returns the directory containing lark-cli when discoverable,
// or empty string when not found. Read-only.
func DiscoverBinaryDir(proc Process) string {
	if proc == nil {
		proc = RealProcess{}
	}
	bin, err := proc.LookPath("lark-cli")
	if err != nil || strings.TrimSpace(bin) == "" {
		return ""
	}
	if abs, err := filepath.Abs(bin); err == nil {
		bin = abs
	}
	return filepath.Dir(bin)
}

// AppendPathDir returns pathValue with dir prepended if dir is non-empty and
// not already present.
func AppendPathDir(pathValue, dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return pathValue
	}
	cleanDir := filepath.Clean(dir)
	parts := filepath.SplitList(pathValue)
	for _, entry := range parts {
		if entry != "" && filepath.Clean(entry) == cleanDir {
			return pathValue
		}
	}
	if strings.TrimSpace(pathValue) == "" {
		return cleanDir
	}
	return cleanDir + string(filepath.ListSeparator) + pathValue
}

// PrependPathEnv returns a copy of env with dir prepended to PATH (preserving
// case on Windows where the key may be Path).
func PrependPathEnv(env []string, dir string) []string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return env
	}
	out := make([]string, len(env))
	copy(out, env)
	for i, entry := range out {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		if k == "PATH" || (runtime.GOOS == "windows" && strings.EqualFold(k, "PATH")) {
			out[i] = k + "=" + AppendPathDir(v, dir)
			return out
		}
	}
	return append(out, "PATH="+filepath.Clean(dir))
}

// FilterChildEnv strips environment variables whose values contain any secret.
func FilterChildEnv(base []string, secrets ...string) []string {
	filtered := make([]string, 0, len(base))
	for _, entry := range base {
		_, value, _ := strings.Cut(entry, "=")
		sensitive := false
		for _, secret := range secrets {
			secret = strings.TrimSpace(secret)
			if secret != "" && strings.Contains(value, secret) {
				sensitive = true
				break
			}
		}
		if !sensitive {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func defaultBinarySearchDirs() []string {
	var dirs []string
	add := func(d string) {
		d = strings.TrimSpace(d)
		if d == "" {
			return
		}
		d = filepath.Clean(d)
		if !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	if nvmBin := strings.TrimSpace(os.Getenv("NVM_BIN")); nvmBin != "" {
		add(nvmBin)
	}
	if prefix := strings.TrimSpace(os.Getenv("NPM_CONFIG_PREFIX")); prefix != "" {
		if runtime.GOOS == "windows" {
			add(prefix)
		} else {
			add(filepath.Join(prefix, "bin"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		for _, dir := range nvmNodeBinDirs(home) {
			add(dir)
		}
		if runtime.GOOS == "windows" {
			if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
				add(filepath.Join(appData, "npm"))
			}
			if nvmSymlink := strings.TrimSpace(os.Getenv("NVM_SYMLINK")); nvmSymlink != "" {
				add(nvmSymlink)
			}
			add(filepath.Join(home, "AppData", "Roaming", "npm"))
		} else {
			add(filepath.Join(home, ".volta", "bin"))
			add(filepath.Join(home, ".fnm", "current", "bin"))
			add(filepath.Join(home, ".asdf", "shims"))
			add(filepath.Join(home, ".nodenv", "shims"))
			add(filepath.Join(home, ".npm-global", "bin"))
			add(filepath.Join(home, ".local", "bin"))
		}
	}
	if runtime.GOOS != "windows" {
		add("/opt/homebrew/bin")
		add("/usr/local/bin")
	}
	return dirs
}

// nvmNodeBinDirs returns ~/.nvm/versions/node/*/bin sorted by descending
// semantic version so the newest Node installation is checked first.
func nvmNodeBinDirs(home string) []string {
	root := filepath.Join(home, ".nvm", "versions", "node")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Slice(names, func(i, j int) bool {
		return compareSemverDesc(names[i], names[j])
	})
	dirs := make([]string, 0, len(names))
	for _, name := range names {
		dirs = append(dirs, filepath.Join(root, name, "bin"))
	}
	return dirs
}

func compareSemverDesc(a, b string) bool {
	pa := parseVersionTuple(a)
	pb := parseVersionTuple(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return a > b
}

func parseVersionTuple(raw string) [3]int {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil && n >= 0 {
			out[i] = n
		}
	}
	return out
}

func findExecutableInDirs(name string, dirs []string) string {
	candidates := []string{name}
	if runtime.GOOS == "windows" && !strings.Contains(name, ".") {
		candidates = []string{name + ".cmd", name + ".exe", name + ".bat", name}
	}
	for _, dir := range dirs {
		for _, cand := range candidates {
			full := filepath.Join(dir, cand)
			info, err := os.Stat(full)
			if err != nil || info.IsDir() {
				continue
			}
			if runtime.GOOS == "windows" || info.Mode()&0111 != 0 {
				return full
			}
		}
	}
	return ""
}

// SafeReason returns a fixed, sanitized English status description suitable
// for cross-boundary outputs (model prompts, capability manifests, chat
// /doctor, and Web UI responses) without leaking raw stderr or host paths.
func (p ProbeResult) SafeReason() string {
	switch p.Status {
	case StatusReady:
		return "official lark-cli and built-in Skills are ready"
	case StatusMissing:
		return "official lark-cli is not installed or not discoverable"
	case StatusOutdated:
		return "installed lark-cli is outdated and does not provide working built-in Skills"
	case StatusTimeout:
		return "official lark-cli health check timed out"
	default:
		return "official lark-cli failed health verification"
	}
}

// SafeReasonZH returns a fixed, sanitized Chinese status description suitable
// for cross-boundary outputs without leaking raw stderr or host paths.
func (p ProbeResult) SafeReasonZH() string {
	switch p.Status {
	case StatusReady:
		return "官方 lark-cli 与内置 Skills 已就绪"
	case StatusMissing:
		return "未检测到官方 lark-cli（或不在服务可用 PATH 中）"
	case StatusOutdated:
		return "当前官方 lark-cli 版本过旧，不支持可用的内置 Skills"
	case StatusTimeout:
		return "官方 lark-cli 健康检查超时"
	default:
		return "官方 lark-cli 健康检查未通过"
	}
}

// SafeReason returns a fixed, sanitized English profile status description
// suitable for cross-boundary outputs without leaking raw CLI stderr, local
// paths, or other bots' profile names.
func (r ProfileResolution) SafeReason() string {
	switch r.Status {
	case ProfileReady:
		return "verified lark-cli bot profile is ready"
	case ProfileUnbound:
		return "no lark-cli profile is bound for this bot"
	case ProfileAmbiguous:
		return "multiple lark-cli profiles match this bot and none is pinned in config"
	case ProfileMismatch:
		return "bound lark-cli profile failed bot identity verification"
	default:
		return "failed to verify this bot's lark-cli profile"
	}
}

// SafeReasonZH returns a fixed, sanitized Chinese profile status description
// suitable for cross-boundary outputs without leaking raw CLI stderr, local
// paths, or other bots' profile names.
func (r ProfileResolution) SafeReasonZH() string {
	switch r.Status {
	case ProfileReady:
		return "当前机器人的 lark-cli profile 已核验就绪"
	case ProfileUnbound:
		return "当前机器人尚未绑定 lark-cli profile"
	case ProfileAmbiguous:
		return "存在多个匹配当前机器人的 lark-cli profile，且未在配置中固定"
	case ProfileMismatch:
		return "当前机器人绑定的 lark-cli profile 未通过 bot 身份核验"
	default:
		return "核验当前机器人的 lark-cli profile 失败"
	}
}

func ensureTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); hasDeadline {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// Probe performs a read-only check of lark-cli availability, version, and
// built-in Skills support (`skills list` + `skills read`). It never hardcodes
// a specific CLI version or skill list and never mutates host state.
func Probe(ctx context.Context, proc Process) ProbeResult {
	cli := identity.Command()
	if proc == nil {
		return ProbeResult{
			Status:        StatusBroken,
			Reason:        "lark-cli process runner is unavailable",
			ReasonZH:      "lark-cli 进程执行器不可用",
			Remediation:   "Run `" + cli + " lark-cli doctor` to inspect your environment.",
			RemediationZH: "运行 `" + cli + " lark-cli doctor` 检查本机环境。",
		}
	}
	ctx, cancel := ensureTimeout(ctx, defaultProbeTimeout)
	defer cancel()

	bin, err := proc.LookPath("lark-cli")
	if err != nil {
		return ProbeResult{
			Status:        StatusMissing,
			Reason:        "official lark-cli is not installed or not discoverable in PATH",
			ReasonZH:      "未检测到官方 lark-cli（或不在当前 PATH / Node 常用目录中）",
			Remediation:   "Install the official CLI with `npm install -g @larksuite/cli@latest` (or run `" + cli + " lark-cli setup`), then rerun.",
			RemediationZH: "请执行 `npm install -g @larksuite/cli@latest` 安装官方 CLI（或运行 `" + cli + " lark-cli setup`）后重试。",
		}
	}
	binDir := ""
	if abs, absErr := filepath.Abs(bin); absErr == nil && strings.ContainsAny(bin, `/\`) {
		binDir = filepath.Dir(abs)
	} else if dir := filepath.Dir(bin); dir != "." && dir != "" {
		binDir = dir
	}

	verOut, verErrOut, err := proc.Run(ctx, bin, []string{"--version"}, "")
	if err != nil {
		if isTimeoutErr(ctx, err) {
			return ProbeResult{
				Status:        StatusTimeout,
				BinaryPath:    bin,
				BinDir:        binDir,
				Reason:        "lark-cli --version timed out",
				ReasonZH:      "执行 `lark-cli --version` 超时",
				Remediation:   "Verify Node.js / lark-cli responsiveness and rerun `" + cli + " lark-cli doctor`.",
				RemediationZH: "请确认本机 Node.js 与 lark-cli 可正常响应后重新运行 `" + cli + " lark-cli doctor`。",
			}
		}
		detail := firstErrorDetail(verErrOut, err)
		return ProbeResult{
			Status:        StatusBroken,
			BinaryPath:    bin,
			BinDir:        binDir,
			Reason:        fmt.Sprintf("lark-cli failed to run (%s)", detail),
			ReasonZH:      fmt.Sprintf("lark-cli 无法正常运行（%s）", detail),
			Remediation:   "Reinstall official lark-cli with `npm install -g @larksuite/cli@latest` and verify with `" + cli + " lark-cli doctor`.",
			RemediationZH: "请执行 `npm install -g @larksuite/cli@latest` 重新安装官方 lark-cli，再运行 `" + cli + " lark-cli doctor` 验证。",
		}
	}
	version := parseCLIVersion(verOut)

	listOut, listErrOut, err := proc.Run(ctx, bin, []string{"skills", "list", "--json"}, "")
	if err == nil && !json.Valid([]byte(strings.TrimSpace(listOut))) {
		// Postinstall banner can prefix the very first JSON output after npm install.
		listOut, listErrOut, err = proc.Run(ctx, bin, []string{"skills", "list", "--json"}, "")
	}
	if err != nil {
		if isTimeoutErr(ctx, err) {
			return ProbeResult{
				Status:        StatusTimeout,
				BinaryPath:    bin,
				BinDir:        binDir,
				Version:       version,
				Reason:        "lark-cli skills list timed out",
				ReasonZH:      "执行 `lark-cli skills list` 超时",
				Remediation:   "Verify lark-cli responsiveness and rerun `" + cli + " lark-cli doctor`.",
				RemediationZH: "请确认 lark-cli 可正常响应后重试 `" + cli + " lark-cli doctor`。",
			}
		}
		detail := firstErrorDetail(listErrOut, err)
		return ProbeResult{
			Status:        StatusOutdated,
			BinaryPath:    bin,
			BinDir:        binDir,
			Version:       version,
			Reason:        fmt.Sprintf("installed lark-cli (%s) does not support built-in `skills list` (%s)", versionLabel(version), detail),
			ReasonZH:      fmt.Sprintf("当前 lark-cli（%s）不支持内置 `skills list` 能力（%s）", versionLabel(version), detail),
			Remediation:   "Upgrade official lark-cli with `npm install -g @larksuite/cli@latest` (or run `" + cli + " lark-cli setup`), then rerun.",
			RemediationZH: "请执行 `npm install -g @larksuite/cli@latest` 升级官方 lark-cli（或运行 `" + cli + " lark-cli setup`）后重试。",
		}
	}

	skills, err := DecodeSkillsList(listOut)
	if err != nil || len(skills) == 0 {
		reasonDetail := "no built-in skills returned"
		if err != nil {
			reasonDetail = err.Error()
		}
		return ProbeResult{
			Status:        StatusOutdated,
			BinaryPath:    bin,
			BinDir:        binDir,
			Version:       version,
			Reason:        fmt.Sprintf("installed lark-cli (%s) returned unusable built-in skills metadata (%s)", versionLabel(version), reasonDetail),
			ReasonZH:      fmt.Sprintf("当前 lark-cli（%s）返回的内置 Skills 元数据不可用（%s）", versionLabel(version), reasonDetail),
			Remediation:   "Upgrade official lark-cli with `npm install -g @larksuite/cli@latest` and verify with `" + cli + " lark-cli doctor`.",
			RemediationZH: "请执行 `npm install -g @larksuite/cli@latest` 升级官方 lark-cli，再运行 `" + cli + " lark-cli doctor` 验证。",
		}
	}

	sampleSkill := skills[0].Name
	readOut, readErrOut, err := proc.Run(ctx, bin, []string{"skills", "read", sampleSkill, "--json"}, "")
	if err != nil {
		if isTimeoutErr(ctx, err) {
			return ProbeResult{
				Status:        StatusTimeout,
				BinaryPath:    bin,
				BinDir:        binDir,
				Version:       version,
				Reason:        "lark-cli skills read timed out",
				ReasonZH:      "执行 `lark-cli skills read` 超时",
				Remediation:   "Verify lark-cli responsiveness and rerun `" + cli + " lark-cli doctor`.",
				RemediationZH: "请确认 lark-cli 可正常响应后重试 `" + cli + " lark-cli doctor`。",
			}
		}
		detail := firstErrorDetail(readErrOut, err)
		return ProbeResult{
			Status:        StatusOutdated,
			BinaryPath:    bin,
			BinDir:        binDir,
			Version:       version,
			Reason:        fmt.Sprintf("installed lark-cli (%s) failed built-in `skills read` (%s)", versionLabel(version), detail),
			ReasonZH:      fmt.Sprintf("当前 lark-cli（%s）无法读取内置 Skill（%s）", versionLabel(version), detail),
			Remediation:   "Upgrade official lark-cli with `npm install -g @larksuite/cli@latest` and verify with `" + cli + " lark-cli doctor`.",
			RemediationZH: "请执行 `npm install -g @larksuite/cli@latest` 升级官方 lark-cli，再运行 `" + cli + " lark-cli doctor` 验证。",
		}
	}
	if err := VerifySkillReadJSON(readOut, sampleSkill); err != nil {
		return ProbeResult{
			Status:        StatusBroken,
			BinaryPath:    bin,
			BinDir:        binDir,
			Version:       version,
			Reason:        fmt.Sprintf("lark-cli skills read returned invalid content (%v)", err),
			ReasonZH:      fmt.Sprintf("lark-cli skills read 返回了无效内容（%v）", err),
			Remediation:   "Reinstall official lark-cli with `npm install -g @larksuite/cli@latest` and verify with `" + cli + " lark-cli doctor`.",
			RemediationZH: "请执行 `npm install -g @larksuite/cli@latest` 重装官方 lark-cli，再运行 `" + cli + " lark-cli doctor` 验证。",
		}
	}

	return ProbeResult{
		Status:          StatusReady,
		BinaryPath:      bin,
		BinDir:          binDir,
		Version:         version,
		SkillsSupported: true,
		SkillCount:      len(skills),
	}
}

// SkillSummary is the minimal metadata read from `lark-cli skills list --json`.
type SkillSummary struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Version     string `json:"version"`
}

// DecodeSkillsList parses the JSON output of `lark-cli skills list --json`.
func DecodeSkillsList(raw string) ([]SkillSummary, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty output")
	}
	var envelope struct {
		OK     bool           `json:"ok"`
		Skills []SkillSummary `json:"skills"`
		Data   struct {
			Skills []SkillSummary `json:"skills"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(trimmed), &envelope); err == nil {
		skills := envelope.Skills
		if len(skills) == 0 {
			skills = envelope.Data.Skills
		}
		if envelope.OK && len(skills) > 0 {
			return validSkillSummaries(skills)
		}
		if !envelope.OK {
			return nil, errors.New("skills list returned ok=false")
		}
	}
	var direct []SkillSummary
	if err := json.Unmarshal([]byte(trimmed), &direct); err == nil && len(direct) > 0 {
		return validSkillSummaries(direct)
	}
	return nil, errors.New("unexpected skills list JSON")
}

func validSkillSummaries(skills []SkillSummary) ([]SkillSummary, error) {
	out := make([]SkillSummary, 0, len(skills))
	for _, s := range skills {
		name := strings.TrimSpace(s.Name)
		if name == "" || strings.ContainsAny(name, " \t\r\n/\\") {
			continue
		}
		s.Name = name
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("no valid skill entries found")
	}
	return out, nil
}

// VerifySkillReadJSON validates that `lark-cli skills read <name> --json`
// returned non-empty markdown content for the requested skill.
func VerifySkillReadJSON(raw, expectedSkill string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return errors.New("empty output")
	}
	var payload struct {
		Skill   string `json:"skill"`
		Path    string `json:"path"`
		Content string `json:"content"`
		OK      *bool  `json:"ok"`
		Data    struct {
			Skill   string `json:"skill"`
			Content string `json:"content"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return errors.New("unexpected JSON")
	}
	if payload.OK != nil && !*payload.OK {
		return errors.New("returned ok=false")
	}
	skill := payload.Skill
	content := payload.Content
	if content == "" && payload.Data.Content != "" {
		skill = payload.Data.Skill
		content = payload.Data.Content
	}
	if strings.TrimSpace(content) == "" {
		return errors.New("empty skill content")
	}
	if skill != "" && expectedSkill != "" && skill != expectedSkill {
		return fmt.Errorf("skill mismatch: got %q want %q", skill, expectedSkill)
	}
	return nil
}

// InstallOrUpgrade installs or updates the official `@larksuite/cli` npm
// package ONLY — never running global Skills installers (`npx skills add`)
// that pollute the user's global agent environment.
func InstallOrUpgrade(ctx context.Context, proc Process, secrets ...string) (ProbeResult, error) {
	if proc == nil {
		return ProbeResult{}, errors.New("lark-cli process runner is unavailable")
	}
	ctx, cancel := ensureTimeout(ctx, defaultInstallTimeout)
	defer cancel()
	npmBin, err := proc.LookPath("npm")
	if err != nil {
		return ProbeResult{}, errors.New("npm is not found in PATH; install Node.js/npm or install `@larksuite/cli` manually (`npm install -g @larksuite/cli@latest`), then rerun `" + identity.Command() + " lark-cli setup`")
	}
	_, stderr, installErr := proc.Run(ctx, npmBin, []string{"install", "-g", "--no-audit", "--no-fund", "@larksuite/cli@latest"}, "", secrets...)
	if installErr != nil {
		return ProbeResult{}, classifyInstallError(ctx, stderr, installErr, secrets...)
	}
	probe := Probe(ctx, proc)
	if probe.Status != StatusReady {
		if probe.Status == StatusMissing {
			return probe, errors.New("official `@larksuite/cli` installation completed, but `lark-cli` is still not discoverable on PATH; open a new terminal or add your npm global bin directory to PATH, then rerun `" + identity.Command() + " lark-cli setup`")
		}
		return probe, fmt.Errorf("official `@larksuite/cli` installed, but verification failed: %s (%s)", probe.Reason, probe.Remediation)
	}
	return probe, nil
}

func classifyInstallError(ctx context.Context, stderr string, err error, secrets ...string) error {
	base := CommandError("install", stderr, err, secrets...)
	lower := strings.ToLower(base.Error())
	switch {
	case isTimeoutErr(ctx, err) || strings.Contains(lower, "etimedout") || strings.Contains(lower, "timeout"):
		return fmt.Errorf("%w (timed out; check network access or install manually with `npm install -g @larksuite/cli@latest`, then rerun without re-scanning your bot)", base)
	case strings.Contains(lower, "eacces") || strings.Contains(lower, "eperm") || strings.Contains(lower, "permission denied"):
		return fmt.Errorf("%w (permission denied installing global npm package; fix npm global prefix or use nvm/user prefix, run `npm install -g @larksuite/cli@latest`, then rerun without re-scanning your bot)", base)
	case strings.Contains(lower, "enotfound") || strings.Contains(lower, "eai_again") || strings.Contains(lower, "econnrefused") || strings.Contains(lower, "network"):
		return fmt.Errorf("%w (network unavailable; connect to the network or install `@larksuite/cli` offline/manually, then rerun without re-scanning your bot)", base)
	default:
		return base
	}
}

// ListProfiles reads configured lark-cli profiles without modifying any state.
func ListProfiles(ctx context.Context, proc Process, binary string, secrets ...string) ([]Profile, error) {
	ctx, cancel := ensureTimeout(ctx, defaultProbeTimeout)
	defer cancel()
	listArgs := []string{"profile", "list"}
	stdout, stderr, err := proc.Run(ctx, binary, listArgs, "", secrets...)
	if err == nil && !json.Valid([]byte(strings.TrimSpace(stdout))) {
		stdout, stderr, err = proc.Run(ctx, binary, listArgs, "", secrets...)
	}
	if err != nil {
		if isTimeoutErr(ctx, err) {
			return nil, fmt.Errorf("lark-cli profile list timed out: %w", context.DeadlineExceeded)
		}
		return nil, CommandError("profile list", stderr, err, secrets...)
	}
	profiles, err := DecodeProfiles(stdout)
	if err != nil {
		return nil, fmt.Errorf("decode lark-cli profiles: %w", err)
	}
	return profiles, nil
}

// VerifyBotProfile runs `lark-cli --profile <name> whoami --as bot` and verifies
// exact profile name, app_id, bot identity, and token availability.
func VerifyBotProfile(ctx context.Context, proc Process, binary, profileName, expectedAppID string, secrets ...string) error {
	if strings.TrimSpace(profileName) == "" || strings.TrimSpace(expectedAppID) == "" {
		return errors.New("profile name and expected app_id are required")
	}
	ctx, cancel := ensureTimeout(ctx, defaultProbeTimeout)
	defer cancel()
	stdout, stderr, err := proc.Run(ctx, binary, []string{"--profile", profileName, "whoami", "--as", "bot"}, "", secrets...)
	if err != nil {
		if isTimeoutErr(ctx, err) {
			return fmt.Errorf("lark-cli verify bot identity timed out: %w", context.DeadlineExceeded)
		}
		return CommandError("verify bot identity", stderr, err, secrets...)
	}
	return VerifyWhoAmIJSON(stdout, profileName, expectedAppID)
}

// ResolveVerifiedProfile performs read-only profile resolution and bot-identity
// verification for one bot (appID). If configuredProfile is non-empty, ONLY that
// profile is verified. Otherwise, it checks `lark-cli profile list` for an exact,
// unambiguous single profile matching appID. It NEVER falls back to global
// default profiles or other apps.
func ResolveVerifiedProfile(ctx context.Context, proc Process, binary, projectName string, platformIndex, platformCount int, appID, configuredProfile string) ProfileResolution {
	ctx, cancel := ensureTimeout(ctx, defaultProbeTimeout)
	defer cancel()
	appID = strings.TrimSpace(appID)
	configuredProfile = strings.TrimSpace(configuredProfile)
	repairCmd := RepairSetupCommand(projectName, platformIndex, platformCount)
	if appID == "" {
		return ProfileResolution{
			Status:        ProfileError,
			Reason:        "target bot app_id is empty; refusing lark-cli tool access",
			ReasonZH:      "目标机器人的 app_id 为空，拒绝调用 lark-cli 工具",
			Remediation:   "Configure a valid Feishu/Lark bot and run `" + repairCmd + "`.",
			RemediationZH: "请先配置有效的飞书/Lark 机器人，再运行 `" + repairCmd + "`。",
		}
	}

	if configuredProfile != "" {
		if err := VerifyBotProfile(ctx, proc, binary, configuredProfile, appID); err != nil {
			return ProfileResolution{
				Status:        ProfileMismatch,
				ProfileName:   configuredProfile,
				AppID:         appID,
				Reason:        fmt.Sprintf("configured lark-cli profile %q failed bot verification for app %s (%v)", configuredProfile, appID, err),
				ReasonZH:      fmt.Sprintf("已配置的 lark-cli profile %q 未通过应用 %s 的 bot 身份核验（%v）", configuredProfile, appID, err),
				Remediation:   "Repair the bot profile binding with `" + repairCmd + "`.",
				RemediationZH: "请运行 `" + repairCmd + "` 修复该机器人的 profile 绑定。",
			}
		}
		return ProfileResolution{
			Status:      ProfileReady,
			ProfileName: configuredProfile,
			AppID:       appID,
		}
	}

	profiles, err := ListProfiles(ctx, proc, binary)
	if err != nil {
		return ProfileResolution{
			Status:        ProfileError,
			AppID:         appID,
			Reason:        fmt.Sprintf("failed to inspect lark-cli profiles (%v)", err),
			ReasonZH:      fmt.Sprintf("无法读取 lark-cli profile 列表（%v）", err),
			Remediation:   "Run `" + repairCmd + "` to bind and verify this bot's lark-cli profile.",
			RemediationZH: "请运行 `" + repairCmd + "` 绑定并核验该机器人的 lark-cli profile。",
		}
	}

	var matched []Profile
	for _, p := range profiles {
		if p.AppID == appID && strings.TrimSpace(p.Name) != "" {
			matched = append(matched, p)
		}
	}
	switch len(matched) {
	case 0:
		return ProfileResolution{
			Status:        ProfileUnbound,
			AppID:         appID,
			Reason:        fmt.Sprintf("no lark-cli profile is bound to bot app %s", appID),
			ReasonZH:      fmt.Sprintf("尚未为机器人应用 %s 绑定 lark-cli profile", appID),
			Remediation:   "Bind this bot without switching your personal default using `" + repairCmd + "`.",
			RemediationZH: "请运行 `" + repairCmd + "` 为该机器人绑定独立 profile（不改动个人默认配置）。",
		}
	case 1:
		name := matched[0].Name
		if err := VerifyBotProfile(ctx, proc, binary, name, appID); err != nil {
			return ProfileResolution{
				Status:        ProfileMismatch,
				ProfileName:   name,
				AppID:         appID,
				Reason:        fmt.Sprintf("lark-cli profile %q matched app %s but failed bot verification (%v)", name, appID, err),
				ReasonZH:      fmt.Sprintf("lark-cli profile %q 虽对应应用 %s，但未通过 bot 身份核验（%v）", name, appID, err),
				Remediation:   "Repair the profile with `" + repairCmd + "`.",
				RemediationZH: "请运行 `" + repairCmd + "` 修复该 profile。",
			}
		}
		return ProfileResolution{
			Status:      ProfileReady,
			ProfileName: name,
			AppID:       appID,
		}
	default:
		names := make([]string, 0, len(matched))
		for _, m := range matched {
			names = append(names, m.Name)
		}
		return ProfileResolution{
			Status:        ProfileAmbiguous,
			AppID:         appID,
			Reason:        fmt.Sprintf("multiple lark-cli profiles (%s) match bot app %s and none is pinned in config.toml", strings.Join(names, ", "), appID),
			ReasonZH:      fmt.Sprintf("多个 lark-cli profile（%s）匹配机器人应用 %s，且 config.toml 未指定具体 profile", strings.Join(names, ", "), appID),
			Remediation:   "Pin one profile with `" + repairCmd + " --profile <name>`.",
			RemediationZH: "请运行 `" + repairCmd + " --profile <名称>` 明确绑定其中一个 profile。",
		}
	}
}

// RepairSetupCommand returns the canonical CLI repair command for a bot.
// When a project configures multiple Feishu/Lark platforms, --platform-index is
// always included (including slot 1) so `resolveLarkCLITarget` accepts it directly.
func RepairSetupCommand(projectName string, platformIndex, platformCount int) string {
	cmd := identity.Command() + " lark-cli setup"
	if strings.TrimSpace(projectName) != "" {
		cmd += " --project " + projectName
	}
	if platformIndex > 1 || (platformCount > 1 && platformIndex > 0) {
		cmd += " --platform-index " + strconv.Itoa(platformIndex)
	}
	return cmd
}

// EnsureProfile verifies (and when explicitly allowed, installs/upgrades)
// official lark-cli, ensures an isolated bot profile exists for target.AppID
// (passing AppSecret only on stdin), and verifies `whoami --as bot`.
func EnsureProfile(ctx context.Context, target Target, opts SetupOptions, proc Process) (SetupResult, error) {
	if proc == nil {
		return SetupResult{}, errors.New("lark-cli process runner is unavailable")
	}
	if strings.TrimSpace(target.AppID) == "" || strings.TrimSpace(target.AppSecret) == "" {
		return SetupResult{}, errors.New("app_id/app_secret are required")
	}
	ctx, cancel := ensureTimeout(ctx, defaultInstallTimeout)
	defer cancel()

	probe := Probe(ctx, proc)
	installed := false
	upgraded := false
	switch probe.Status {
	case StatusReady:
		// reuse as-is
	case StatusMissing:
		if !opts.InstallIfMissing {
			return SetupResult{Probe: probe}, errors.New(probe.Reason + "; " + probe.Remediation)
		}
		var err error
		probe, err = InstallOrUpgrade(ctx, proc, target.AppSecret)
		if err != nil {
			return SetupResult{Probe: probe}, err
		}
		installed = true
	case StatusOutdated:
		if !opts.UpgradeIfOutdated {
			return SetupResult{Probe: probe}, errors.New(probe.Reason + "; " + probe.Remediation)
		}
		var err error
		probe, err = InstallOrUpgrade(ctx, proc, target.AppSecret)
		if err != nil {
			return SetupResult{Probe: probe}, err
		}
		upgraded = true
	default:
		return SetupResult{Probe: probe}, errors.New(probe.Reason + "; " + probe.Remediation)
	}

	binary := probe.BinaryPath
	profiles, err := ListProfiles(ctx, proc, binary, target.AppSecret)
	if err != nil {
		return SetupResult{Probe: probe, Installed: installed, Upgraded: upgraded}, err
	}

	profileName, reused := ChooseProfileName(profiles, target, opts.ProfileName)
	previousProfile := ActiveProfileName(profiles)
	if previousProfile == profileName {
		previousProfile = ""
	}

	if !reused {
		args := []string{
			"profile", "add",
			"--name", profileName,
			"--app-id", target.AppID,
			"--app-secret-stdin",
			"--brand", target.PlatformType,
		}
		if !opts.PreserveDefaults {
			args = append(args, "--use")
		}
		_, stderr, err := proc.Run(ctx, binary, args, target.AppSecret+"\n", target.AppSecret)
		if err != nil {
			return SetupResult{Probe: probe, Installed: installed, Upgraded: upgraded}, CommandError("profile add", stderr, err, target.AppSecret)
		}
	} else if !opts.PreserveDefaults && !ProfileIsActive(profiles, profileName) {
		_, stderr, err := proc.Run(ctx, binary, []string{"profile", "use", profileName}, "", target.AppSecret)
		if err != nil {
			return SetupResult{Probe: probe, Installed: installed, Upgraded: upgraded}, CommandError("profile use", stderr, err, target.AppSecret)
		}
	}

	if !opts.PreserveDefaults {
		_, stderr, err := proc.Run(ctx, binary, []string{"--profile", profileName, "config", "default-as", "bot"}, "", target.AppSecret)
		if err != nil {
			return SetupResult{Probe: probe, Installed: installed, Upgraded: upgraded}, CommandError("set default identity", stderr, err, target.AppSecret)
		}
	}

	if err := VerifyBotProfile(ctx, proc, binary, profileName, target.AppID, target.AppSecret); err != nil {
		return SetupResult{Probe: probe, Installed: installed, Upgraded: upgraded}, err
	}

	return SetupResult{
		Probe:           probe,
		ProfileName:     profileName,
		PreviousProfile: previousProfile,
		Installed:       installed,
		Upgraded:        upgraded,
		Reused:          reused,
	}, nil
}

// DecodeProfiles decodes `lark-cli profile list` JSON output.
func DecodeProfiles(raw string) ([]Profile, error) {
	raw = strings.TrimSpace(raw)
	var profiles []Profile
	if err := json.Unmarshal([]byte(raw), &profiles); err == nil && profiles != nil {
		return profiles, nil
	}

	var envelope struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(raw), &envelope); err != nil || !envelope.OK {
		return nil, errors.New("unexpected JSON output")
	}
	if err := json.Unmarshal(envelope.Data, &profiles); err == nil && profiles != nil {
		return profiles, nil
	}
	var data struct {
		Profiles []Profile `json:"profiles"`
	}
	if err := json.Unmarshal(envelope.Data, &data); err != nil || data.Profiles == nil {
		return nil, errors.New("success output did not contain profiles")
	}
	return data.Profiles, nil
}

// ChooseProfileName reuses an existing profile for target.AppID (honoring
// requested when it already matches target.AppID) or derives an isolated name.
func ChooseProfileName(profiles []Profile, target Target, requested string) (string, bool) {
	requested = strings.TrimSpace(requested)
	if requested != "" {
		for _, profile := range profiles {
			if profile.Name == requested && profile.AppID == target.AppID {
				return profile.Name, true
			}
		}
	} else {
		for _, profile := range profiles {
			if profile.AppID == target.AppID && (profile.Active || profile.Effective) {
				return profile.Name, true
			}
		}
		for _, profile := range profiles {
			if profile.AppID == target.AppID {
				return profile.Name, true
			}
		}
	}

	name := requested
	if name == "" {
		projectSlug := ProfileSlug(target.ProjectName)
		if projectSlug == "" {
			projectSlug = "bot"
		}
		name = ProfilePrefix + projectSlug
		if target.PlatformIndex > 1 {
			name += "-" + strconv.Itoa(target.PlatformIndex)
		}
	}
	if !ProfileNameExists(profiles, name) {
		return name, false
	}

	suffix := ProfileSlug(target.AppID)
	if suffix == "" {
		suffix = "bot"
	}
	candidate := name + "-" + suffix
	for i := 2; ProfileNameExists(profiles, candidate); i++ {
		candidate = name + "-" + suffix + "-" + strconv.Itoa(i)
	}
	return candidate, false
}

// ProfileSlug converts a project or app identifier into a safe ASCII profile slug.
func ProfileSlug(raw string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.TrimSpace(raw) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(unicode.ToLower(r))
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// ProfileNameExists reports whether any profile uses name.
func ProfileNameExists(profiles []Profile, name string) bool {
	for _, profile := range profiles {
		if profile.Name == name {
			return true
		}
	}
	return false
}

// ActiveProfileName returns the active/effective profile name, if any.
func ActiveProfileName(profiles []Profile) string {
	for _, profile := range profiles {
		if profile.Effective {
			return profile.Name
		}
	}
	for _, profile := range profiles {
		if profile.Active {
			return profile.Name
		}
	}
	return ""
}

// ProfileIsActive reports whether name is currently active or effective.
func ProfileIsActive(profiles []Profile, name string) bool {
	for _, profile := range profiles {
		if profile.Name == name {
			return profile.Active || profile.Effective
		}
	}
	return false
}

// VerifyWhoAmIJSON checks `lark-cli whoami --as bot` JSON output against the
// expected profile name, app_id, bot identity, and availability.
func VerifyWhoAmIJSON(raw, profileName, appID string) error {
	var identity WhoAmI
	trimmed := []byte(strings.TrimSpace(raw))
	if err := json.Unmarshal(trimmed, &identity); err != nil {
		return errors.New("lark-cli whoami returned unexpected JSON")
	}
	if identity.Profile == "" && identity.AppID == "" {
		var envelope struct {
			OK   bool            `json:"ok"`
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(trimmed, &envelope); err != nil || !envelope.OK {
			return errors.New("lark-cli whoami returned unexpected JSON")
		}
		if err := json.Unmarshal(envelope.Data, &identity); err != nil {
			return errors.New("lark-cli whoami success output did not contain identity")
		}
	}
	if identity.Profile != profileName || identity.AppID != appID || identity.Identity != "bot" || !identity.Available {
		return fmt.Errorf("lark-cli bot verification mismatch: profile=%q app_id=%q identity=%q available=%t", identity.Profile, identity.AppID, identity.Identity, identity.Available)
	}
	return nil
}

// CommandError formats a subprocess error while redacting all secrets.
func CommandError(operation, stderr string, err error, secrets ...string) error {
	detail := strings.TrimSpace(stderr)
	if detail == "" && err != nil {
		detail = err.Error()
	}
	for _, secret := range secrets {
		if secret != "" {
			detail = strings.ReplaceAll(detail, secret, "<redacted>")
		}
	}
	if detail == "" {
		detail = "command failed"
	}
	return fmt.Errorf("lark-cli %s: %s", operation, detail)
}

func parseCLIVersion(raw string) string {
	line := strings.TrimSpace(raw)
	if idx := strings.IndexAny(line, "\r\n"); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ""
	}
	last := fields[len(fields)-1]
	return strings.TrimPrefix(last, "v")
}

func versionLabel(version string) string {
	if strings.TrimSpace(version) == "" {
		return "unknown version"
	}
	return version
}

func firstErrorDetail(stderr string, err error) string {
	detail := strings.TrimSpace(stderr)
	if idx := strings.IndexAny(detail, "\r\n"); idx >= 0 {
		detail = strings.TrimSpace(detail[:idx])
	}
	if detail == "" && err != nil {
		detail = err.Error()
	}
	if len(detail) > 160 {
		detail = detail[:160] + "..."
	}
	if detail == "" {
		return "command failed"
	}
	return detail
}

func isTimeoutErr(ctx context.Context, err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded)
}
