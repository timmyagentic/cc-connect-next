package appfeatures

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	featureupdater "github.com/timmyagentic/awesome-agent-app-features/updater"
	"github.com/timmyagentic/codex-on-lark/internal/processgroup"
	"github.com/timmyagentic/codex-on-lark/internal/updatechannel"

	"github.com/timmyagentic/codex-on-lark/internal/identity"
)

const ProductName = identity.Name

const releaseRepository = "timmyagentic/codex-on-lark"

// ErrUpdateInstalledUnverified means the installer finished, but its output
// did not pass verification. Callers must not report success or restart.
var ErrUpdateInstalledUnverified = errors.New("installed update could not be verified")

// ErrNPMPostinstallBlocked is returned before changing the installed package.
var ErrNPMPostinstallBlocked = errors.New("npm policy blocks postinstall")

type UpdateRelease = featureupdater.Release
type UpdateAsset = featureupdater.Asset
type UpdateEvent = featureupdater.Event
type UpdateStage = featureupdater.Stage
type UpdateResult = featureupdater.Result

const (
	StageDownloadingChecksums             = featureupdater.StageDownloadingChecksums
	StageDownloadingArchive               = featureupdater.StageDownloadingArchive
	StageChecksumVerified                 = featureupdater.StageChecksumVerified
	StageStagedVerified                   = featureupdater.StageStagedVerified
	StageInstalling                       = featureupdater.StageInstalling
	StageInstalledVerified                = featureupdater.StageInstalledVerified
	StageVerifyingInstalled   UpdateStage = "verifying_installed"
)

type InstallKind string

const (
	InstallStandalone InstallKind = "standalone"
	InstallNPM        InstallKind = "npm"
)

type Installation struct {
	Kind           InstallKind
	ExecutablePath string
	PackageDir     string
	NPMPrefix      string
}

type CommandRunner func(context.Context, io.Writer, string, ...string) error

type UpdateConfig struct {
	CurrentVersion string
	Channel        updatechannel.Channel
	ExecutablePath string
	Source         featureupdater.Source
	Verifier       featureupdater.VersionVerifier
	Runner         CommandRunner
	Progress       func(featureupdater.Event)
}

type UpdateService struct {
	config       UpdateConfig
	installation Installation
	source       featureupdater.Source
	verifier     featureupdater.VersionVerifier
	runner       CommandRunner
	standalone   *featureupdater.Updater
	platformOS   string
	platformArch string
	operation    sync.Mutex
	observer     func(UpdateEvent) // owned by operation; never shared across calls
	generation   atomic.Uint64
}

var updateTargetLocks sync.Map

type UpdatePlan struct {
	state *updatePlanState
}

type updatePlanState struct {
	owner      *UpdateService
	generation uint64
	status     atomic.Uint32
	available  bool
	release    featureupdater.Release
	asset      featureupdater.Asset
	binaryName string
	checksum   string
	foundation featureupdater.Plan
}

const (
	updatePlanReady uint32 = iota
	updatePlanApplying
	updatePlanConsumed
)

func (plan UpdatePlan) Available() bool {
	return plan.state != nil && plan.state.available
}

func (plan UpdatePlan) Release() UpdateRelease {
	if plan.state == nil {
		return UpdateRelease{}
	}
	return cloneUpdateRelease(plan.state.release)
}

func (plan UpdatePlan) ArchiveAsset() UpdateAsset {
	if plan.state == nil {
		return UpdateAsset{}
	}
	return plan.state.asset
}

func NewUpdateService(config UpdateConfig) (*UpdateService, error) {
	return newUpdateService(config, runtime.GOOS, runtime.GOARCH)
}

func newUpdateService(config UpdateConfig, platformOS, platformArch string) (*UpdateService, error) {
	config.CurrentVersion = strings.TrimSpace(config.CurrentVersion)
	config.Channel = config.Channel.Effective()
	if config.CurrentVersion == "" {
		return nil, fmt.Errorf("current version is required")
	}
	installation, err := DetectUpdateInstallation(config.ExecutablePath)
	if err != nil {
		return nil, err
	}
	source := config.Source
	if source == nil {
		source = newGitHubUpdateSource()
	}
	verifier := config.Verifier
	if verifier == nil {
		verifier = featureupdater.VersionVerifierFunc(func(ctx context.Context, path, tag string) error {
			return featureupdater.ExactVersionLine(identity.VersionName(path)).Verify(ctx, path, tag)
		})
	}
	runner := config.Runner
	if runner == nil {
		runner = runUpdateCommand
	}
	service := &UpdateService{
		config:       config,
		installation: installation,
		source:       source,
		verifier:     verifier,
		runner:       runner,
		platformOS:   platformOS,
		platformArch: platformArch,
	}
	if config.Channel == updatechannel.Stable && installation.Kind == InstallStandalone && (platformOS == "darwin" || platformOS == "linux") {
		standalone, err := featureupdater.New(featureupdater.Config{
			Product:           ProductName,
			CurrentVersion:    config.CurrentVersion,
			ExecutablePath:    installation.ExecutablePath,
			ArchiveBinaryName: releaseBinaryName,
			ChecksumsAsset:    "checksums.txt",
			AssetName:         releaseArchiveName,
			Source:            source,
			Verifier:          verifier,
			Progress:          service.emit,
		})
		if err != nil {
			return nil, err
		}
		service.standalone = standalone
	}
	return service, nil
}

func (service *UpdateService) Channel() updatechannel.Channel {
	if service == nil {
		return updatechannel.Stable
	}
	return service.config.Channel.Effective()
}

func (service *UpdateService) Installation() Installation {
	if service == nil {
		return Installation{}
	}
	return service.installation
}

func (service *UpdateService) Prepare(ctx context.Context) (UpdatePlan, error) {
	if service == nil {
		return UpdatePlan{}, fmt.Errorf("update service is nil")
	}
	if service.installation.Kind == InstallNPM && filepath.Base(service.installation.PackageDir) == identity.Legacy {
		return UpdatePlan{}, fmt.Errorf("CC Connect Next ended at 0.4.1. Run npm install -g codex-on-lark and follow https://github.com/timmyagentic/codex-on-lark/blob/main/INSTALL.md#upgrading-from-cc-connect-next")
	}
	if !service.operation.TryLock() {
		return UpdatePlan{}, featureupdater.ErrUpdateInProgress
	}
	defer service.operation.Unlock()

	state := &updatePlanState{owner: service}
	if service.standalone != nil {
		plan, err := service.standalone.Prepare(ctx)
		if err != nil {
			return UpdatePlan{}, err
		}
		state.foundation = plan
		state.available = plan.Available()
		state.release = plan.Release()
		state.asset = plan.ArchiveAsset()
	} else {
		service.emit(featureupdater.Event{Stage: featureupdater.StageChecking})
		release, err := latestUpdateRelease(ctx, service.source, service.config.Channel)
		if err != nil {
			return UpdatePlan{}, fmt.Errorf("resolve latest %s release: %w", service.config.Channel, err)
		}
		if err := validateUpdateReleaseForChannel(release, service.config.Channel); err != nil {
			return UpdatePlan{}, err
		}
		available, err := isNewerUpdateRelease(release.Tag, service.config.CurrentVersion, service.config.Channel)
		if err != nil {
			return UpdatePlan{}, err
		}
		state.available = available
		state.release = cloneUpdateRelease(release)
		if available && service.installation.Kind == InstallNPM {
			state.asset = featureupdater.Asset{Name: ProductName + "@" + strings.TrimPrefix(release.Tag, "v")}
		}
		if available && service.installation.Kind == InstallStandalone {
			archiveName := releaseArchiveName(release.Tag, service.platformOS, service.platformArch)
			binaryName := releaseBinaryName(release.Tag, service.platformOS, service.platformArch)
			archive, err := exactUpdateAsset(release, archiveName)
			if err != nil {
				return UpdatePlan{}, err
			}
			checksums, err := exactUpdateAsset(release, "checksums.txt")
			if err != nil {
				return UpdatePlan{}, err
			}
			service.emit(featureupdater.Event{Stage: featureupdater.StageDownloadingChecksums, TargetVersion: release.Tag, Asset: checksums.Name})
			manifest, err := service.downloadBytes(ctx, checksums, maxChecksumManifestBytes)
			if err != nil {
				return UpdatePlan{}, fmt.Errorf("download checksum manifest: %w", err)
			}
			checksum, err := parseUpdateChecksum(string(manifest), archiveName)
			if err != nil {
				return UpdatePlan{}, err
			}
			state.asset = archive
			state.binaryName = binaryName
			state.checksum = checksum
		}
		stage := featureupdater.StageUpToDate
		if available {
			stage = featureupdater.StageAvailable
		}
		service.emit(featureupdater.Event{Stage: stage, TargetVersion: release.Tag})
	}
	state.generation = service.generation.Add(1)
	return UpdatePlan{state: state}, nil
}

func (service *UpdateService) Apply(ctx context.Context, plan UpdatePlan) (UpdateResult, error) {
	return service.ApplyWithProgress(ctx, plan, nil)
}

// ApplyWithProgress reports only this operation. The installer lock also owns
// the observer, so another caller cannot steal or receive its progress.
func (service *UpdateService) ApplyWithProgress(ctx context.Context, plan UpdatePlan, progress func(UpdateEvent)) (result UpdateResult, resultErr error) {
	if service == nil {
		return result, fmt.Errorf("update service is nil")
	}
	if !service.operation.TryLock() {
		return result, featureupdater.ErrUpdateInProgress
	}
	defer service.operation.Unlock()
	service.observer = progress
	defer func() { service.observer = nil }()
	targetLockValue, _ := updateTargetLocks.LoadOrStore(service.installation.ExecutablePath, &sync.Mutex{})
	targetLock := targetLockValue.(*sync.Mutex)
	if !targetLock.TryLock() {
		return result, featureupdater.ErrUpdateInProgress
	}
	defer targetLock.Unlock()
	var hostLock hostUpdateLock
	if service.installation.Kind == InstallNPM {
		lock, err := tryHostUpdateLock(filepath.Join(service.installation.NPMPrefix, ".cc-connect-next.update.lock"))
		if err != nil {
			return result, err
		}
		defer func() {
			if err := lock.release(); resultErr == nil && err != nil {
				resultErr = err
			}
		}()
	}
	if service.standalone == nil && service.installation.Kind == InstallStandalone {
		lock, lockErr := tryHostUpdateLock(service.installation.ExecutablePath + ".update.lock")
		if lockErr != nil {
			return result, lockErr
		}
		hostLock = lock
		defer func() {
			if releaseErr := hostLock.release(); resultErr == nil && releaseErr != nil {
				resultErr = releaseErr
			}
		}()
	}
	state, err := service.validatePlan(plan)
	if err != nil {
		return result, err
	}
	if !state.status.CompareAndSwap(updatePlanReady, updatePlanApplying) {
		if state.status.Load() == updatePlanConsumed {
			return result, featureupdater.ErrPlanConsumed
		}
		return result, featureupdater.ErrUpdateInProgress
	}
	defer func() {
		if resultErr == nil {
			state.status.Store(updatePlanConsumed)
		} else {
			state.status.Store(updatePlanReady)
		}
	}()

	if service.standalone != nil {
		return service.standalone.Apply(ctx, state.foundation)
	}
	result.Release = cloneUpdateRelease(state.release)
	result.ArchiveAsset = state.asset.Name
	if !state.available {
		return result, nil
	}
	if service.installation.Kind == InstallNPM {
		if err := service.applyNPM(ctx, state.release.Tag); err != nil {
			return result, err
		}
	} else {
		backup, err := service.applyHostStandalone(ctx, state)
		result.BackupRetainedAt = backup
		if err != nil {
			return result, err
		}
	}
	result.Updated = true
	service.emit(featureupdater.Event{Stage: featureupdater.StageComplete, TargetVersion: state.release.Tag})
	return result, nil
}

func (service *UpdateService) UpdateLatest(ctx context.Context) (UpdateResult, error) {
	plan, err := service.Prepare(ctx)
	if err != nil {
		return UpdateResult{}, err
	}
	return service.Apply(ctx, plan)
}

func (service *UpdateService) validatePlan(plan UpdatePlan) (*updatePlanState, error) {
	if plan.state == nil || plan.state.owner != service {
		return nil, featureupdater.ErrInvalidPlan
	}
	if plan.state.generation != service.generation.Load() {
		return nil, featureupdater.ErrPlanSuperseded
	}
	return plan.state, nil
}

func (service *UpdateService) applyNPM(ctx context.Context, tag string) error {
	installation := service.installation
	if installation.Kind != InstallNPM || installation.PackageDir == "" || installation.NPMPrefix == "" {
		return fmt.Errorf("invalid npm installation metadata")
	}
	targetVersion := strings.TrimPrefix(tag, "v")
	packageSpec := ProductName + "@" + targetVersion
	args, err := service.npmInstallArgs(ctx, installation.NPMPrefix, packageSpec)
	if err != nil {
		return err
	}
	service.emit(featureupdater.Event{Stage: featureupdater.StageInstalling, TargetVersion: tag, Asset: packageSpec})
	if err := service.runner(ctx, os.Stdout, npmExecutableName(), args...); err != nil {
		return fmt.Errorf("npm install %s: %w", packageSpec, err)
	}
	verificationFailed := func(err error) error {
		return fmt.Errorf("%w: npm install %s completed, but verification failed: %w", ErrUpdateInstalledUnverified, packageSpec, err)
	}

	service.emit(UpdateEvent{Stage: StageVerifyingInstalled, TargetVersion: tag, Asset: packageSpec})
	metadata, err := readPackageMetadata(filepath.Join(installation.PackageDir, "package.json"))
	if err != nil {
		return verificationFailed(fmt.Errorf("verify updated npm package: %w", err))
	}
	if metadata.Name != ProductName || strings.TrimPrefix(metadata.Version, "v") != targetVersion {
		return verificationFailed(fmt.Errorf("npm package metadata did not update to %s", targetVersion))
	}
	if err := service.verifier.Verify(ctx, installation.ExecutablePath, tag); err != nil {
		return verificationFailed(fmt.Errorf("verify updated npm binary: %w", err))
	}
	service.emit(featureupdater.Event{Stage: featureupdater.StageInstalledVerified, TargetVersion: tag, Asset: packageSpec})
	return nil
}

func (service *UpdateService) npmInstallArgs(ctx context.Context, prefix, packageSpec string) ([]string, error) {
	// npm can replace the package and exit successfully without running the
	// postinstall that supplies our executable. Read the effective global
	// settings for this prefix before giving npm the live installation.
	npm := npmExecutableName()
	var setting strings.Builder
	if err := service.runner(ctx, &setting, npm, "config", "get", "--global", "--prefix", prefix, "ignore-scripts"); err != nil {
		return nil, fmt.Errorf("read npm ignore-scripts: %w", err)
	}
	switch strings.TrimSpace(setting.String()) {
	case "false":
	case "true":
		return nil, fmt.Errorf("%w: ignore-scripts is enabled for this prefix", ErrNPMPostinstallBlocked)
	default:
		return nil, fmt.Errorf("unexpected value for npm ignore-scripts")
	}
	setting.Reset()
	if err := service.runner(ctx, &setting, npm, "--version"); err != nil {
		return nil, fmt.Errorf("read npm version: %w", err)
	}
	major, _, _ := strings.Cut(strings.TrimSpace(setting.String()), ".")
	npmMajor, err := strconv.Atoi(major)
	if err != nil || npmMajor < 1 {
		return nil, fmt.Errorf("unexpected npm version")
	}
	args := []string{"install", "--global", "--prefix", prefix}
	// npm 12 blocks unapproved scripts by default. Strict mode asks npm to
	// reject the install before it replaces the old package. Earlier npm
	// releases retain their configured lifecycle behavior.
	if npmMajor >= 12 {
		args = append(args, "--strict-allow-scripts")
		// A dry run gives chat callers npm's structured rejection while the
		// plan is still safe to retry. Keep strict mode on the real install too.
		var report strings.Builder
		if err := service.runner(ctx, &report, npm, append(args, "--dry-run", "--json", packageSpec)...); err != nil {
			var result struct{ Error struct{ Code string } }
			if json.Unmarshal([]byte(report.String()), &result) == nil && result.Error.Code == "ESTRICTALLOWSCRIPTS" {
				return nil, fmt.Errorf("%w: check allow-scripts for %s in this prefix and retry", ErrNPMPostinstallBlocked, packageSpec)
			}
			return nil, fmt.Errorf("npm install preflight: %w", err)
		}
	}
	return append(args, packageSpec), nil
}

const (
	maxChecksumManifestBytes = 1024 * 1024
	maxHostArchiveBytes      = 256 * 1024 * 1024
	maxHostBinaryBytes       = 128 * 1024 * 1024
)

// applyHostStandalone is the channel-aware host adapter. Stable Darwin/Linux
// continues to use the Foundation implementation; this path supplies the same
// exact-plan/checksum/probe/backup/rollback boundaries for explicit Beta and
// for Windows, where Foundation v0.1.1 has no replacement adapter.
func (service *UpdateService) applyHostStandalone(ctx context.Context, state *updatePlanState) (string, error) {
	target := service.installation.ExecutablePath
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("current executable is missing or unsafe")
	}
	backup := target + ".old"
	if err := service.removeVerifiedStaleBackup(ctx, target, backup); err != nil {
		return backup, err
	}

	service.emit(featureupdater.Event{Stage: featureupdater.StageDownloadingArchive, TargetVersion: state.release.Tag, Asset: state.asset.Name})
	archivePath, archiveBytes, err := service.downloadFile(ctx, state.asset, maxHostArchiveBytes, filepath.Dir(target))
	if err != nil {
		return "", fmt.Errorf("download release archive: %w", err)
	}
	defer func() { _ = os.Remove(archivePath) }()
	if err := verifyUpdateChecksum(archivePath, state.checksum); err != nil {
		return "", err
	}
	service.emit(featureupdater.Event{Stage: featureupdater.StageChecksumVerified, TargetVersion: state.release.Tag, Asset: state.asset.Name, Bytes: archiveBytes})

	staged, err := extractExactReleaseBinary(archivePath, state.asset.Name, state.binaryName, filepath.Dir(target), maxHostBinaryBytes)
	if err != nil {
		return "", err
	}
	defer func() { _ = os.Remove(staged) }()
	if err := prepareHostStagedExecutable(staged, info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("prepare staged binary: %w", err)
	}
	stagedHash, err := updateFileSHA256(staged)
	if err != nil {
		return "", err
	}
	if err := service.verifier.Verify(ctx, staged, state.release.Tag); err != nil {
		return "", fmt.Errorf("verify staged binary: %w", err)
	}
	if err := requireUpdateFileHash(staged, stagedHash, "staged version probe modified the binary"); err != nil {
		return "", err
	}
	service.emit(featureupdater.Event{Stage: featureupdater.StageStagedVerified, TargetVersion: state.release.Tag, Asset: state.asset.Name})

	if _, err := os.Lstat(backup); err == nil {
		return backup, fmt.Errorf("refusing to overwrite existing update backup %s", backup)
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("inspect update backup: %w", err)
	}
	service.emit(featureupdater.Event{Stage: featureupdater.StageInstalling, TargetVersion: state.release.Tag, Asset: state.asset.Name})
	if err := createHostUpdateBackup(target, backup); err != nil {
		return "", fmt.Errorf("backup current executable: %w", err)
	}
	rollback := func(cause error) (string, error) {
		if removeErr := os.Remove(target); removeErr != nil && !os.IsNotExist(removeErr) {
			return backup, fmt.Errorf("%w; rollback cannot remove target: %v", cause, removeErr)
		}
		if restoreErr := os.Rename(backup, target); restoreErr != nil {
			return backup, fmt.Errorf("%w; rollback failed: %v", cause, restoreErr)
		}
		if syncErr := syncHostUpdateDirectory(filepath.Dir(target)); syncErr != nil {
			return "", fmt.Errorf("%w; restored executable but directory sync failed: %v", cause, syncErr)
		}
		return "", cause
	}
	if err := syncHostUpdateDirectory(filepath.Dir(target)); err != nil {
		return rollback(fmt.Errorf("sync update backup: %w", err))
	}
	if err := os.Rename(staged, target); err != nil {
		return rollback(fmt.Errorf("install staged executable: %w", err))
	}
	if err := syncHostUpdateDirectory(filepath.Dir(target)); err != nil {
		return rollback(fmt.Errorf("sync installed executable: %w", err))
	}
	if err := requireUpdateFileHash(target, stagedHash, "installed binary changed before version verification"); err != nil {
		return rollback(err)
	}
	if err := service.verifier.Verify(ctx, target, state.release.Tag); err != nil {
		return rollback(fmt.Errorf("verify installed binary: %w", err))
	}
	if err := requireUpdateFileHash(target, stagedHash, "installed version probe modified the binary"); err != nil {
		return rollback(err)
	}
	service.emit(featureupdater.Event{Stage: featureupdater.StageInstalledVerified, TargetVersion: state.release.Tag, Asset: state.asset.Name})
	if err := os.Remove(backup); err != nil && !os.IsNotExist(err) {
		return backup, nil
	}
	_ = syncHostUpdateDirectory(filepath.Dir(target))
	return "", nil
}

func prepareHostStagedExecutable(path string, mode os.FileMode) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	return file.Close()
}

func (service *UpdateService) removeVerifiedStaleBackup(ctx context.Context, target, backup string) error {
	info, err := os.Lstat(backup)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect stale update backup: %w", err)
	}
	// Only Windows leaves a previously running image behind after a successful
	// replacement. A Unix recovery copy must never be removed implicitly.
	if service.platformOS != "windows" {
		return fmt.Errorf("refusing to overwrite existing update backup %s", backup)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("existing update backup is unsafe: %s", backup)
	}
	targetHash, err := updateFileSHA256(target)
	if err != nil {
		return fmt.Errorf("hash current executable before removing stale update backup: %w", err)
	}
	if err := service.verifier.Verify(ctx, target, service.config.CurrentVersion); err != nil {
		return fmt.Errorf("verify current executable before removing stale update backup: %w", err)
	}
	if err := requireUpdateFileHash(target, targetHash, "current version probe modified the binary before stale backup cleanup"); err != nil {
		return err
	}
	if err := os.Remove(backup); err != nil {
		return fmt.Errorf("remove verified stale update backup: %w", err)
	}
	return nil
}

func exactUpdateAsset(release featureupdater.Release, name string) (featureupdater.Asset, error) {
	var match featureupdater.Asset
	found := false
	for _, asset := range release.Assets {
		if asset.Name != name {
			continue
		}
		if found {
			return featureupdater.Asset{}, fmt.Errorf("release %s contains duplicate asset %s", release.Tag, name)
		}
		match = asset
		found = true
	}
	if !found {
		return featureupdater.Asset{}, fmt.Errorf("release %s does not contain %s", release.Tag, name)
	}
	return match, nil
}

func (service *UpdateService) downloadBytes(ctx context.Context, asset featureupdater.Asset, maximum int64) ([]byte, error) {
	var buffer strings.Builder
	writer := &boundedUpdateWriter{destination: &buffer, remaining: maximum}
	if err := service.source.Download(ctx, asset, writer); err != nil {
		return nil, err
	}
	return []byte(buffer.String()), nil
}

func (service *UpdateService) downloadFile(ctx context.Context, asset featureupdater.Asset, maximum int64, directory string) (string, int64, error) {
	file, err := os.CreateTemp(directory, ".codex-on-lark-update-*")
	if err != nil {
		return "", 0, err
	}
	path := file.Name()
	writer := &boundedUpdateWriter{destination: file, remaining: maximum}
	if err := service.source.Download(ctx, asset, writer); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", writer.written, err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", writer.written, err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", writer.written, err
	}
	return path, writer.written, nil
}

type boundedUpdateWriter struct {
	destination io.Writer
	remaining   int64
	written     int64
}

func (writer *boundedUpdateWriter) Write(data []byte) (int, error) {
	if int64(len(data)) > writer.remaining {
		allowed := int(writer.remaining)
		if allowed > 0 {
			written, err := writer.destination.Write(data[:allowed])
			writer.written += int64(written)
			writer.remaining -= int64(written)
			if err != nil {
				return written, err
			}
			return written, fmt.Errorf("asset exceeds configured size limit")
		}
		return 0, fmt.Errorf("asset exceeds configured size limit")
	}
	written, err := writer.destination.Write(data)
	writer.written += int64(written)
	writer.remaining -= int64(written)
	return written, err
}

func parseUpdateChecksum(manifest, assetName string) (string, error) {
	var checksum string
	for _, line := range strings.Split(manifest, "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != assetName {
			continue
		}
		if checksum != "" {
			return "", fmt.Errorf("checksum manifest contains more than one entry for %s", assetName)
		}
		candidate := strings.ToLower(fields[0])
		decoded, err := hex.DecodeString(candidate)
		if err != nil || len(decoded) != sha256.Size {
			return "", fmt.Errorf("checksum manifest contains an invalid SHA-256 for %s", assetName)
		}
		checksum = candidate
	}
	if checksum == "" {
		return "", fmt.Errorf("checksum manifest does not contain %s", assetName)
	}
	return checksum, nil
}

func verifyUpdateChecksum(path, expected string) error {
	actual, err := updateFileSHA256(path)
	if err != nil {
		return err
	}
	if actual != strings.ToLower(strings.TrimSpace(expected)) {
		return fmt.Errorf("checksum mismatch for release archive; refusing to install")
	}
	return nil
}

func updateFileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = file.Close() }()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func requireUpdateFileHash(path, expected, message string) error {
	actual, err := updateFileSHA256(path)
	if err != nil {
		return err
	}
	if actual != expected {
		return fmt.Errorf("%s", message)
	}
	return nil
}

func extractExactZipBinary(archivePath, binaryName, directory string, maximum int64) (string, error) {
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("open zip archive: %w", err)
	}
	defer func() { _ = archive.Close() }()
	var match *zip.File
	for _, entry := range archive.File {
		if entry.Name != binaryName {
			continue
		}
		if match != nil {
			return "", fmt.Errorf("archive contains duplicate binary %s", binaryName)
		}
		if entry.FileInfo().IsDir() || entry.Mode()&os.ModeSymlink != 0 || !entry.Mode().IsRegular() {
			return "", fmt.Errorf("archive binary is not a regular file")
		}
		if int64(entry.UncompressedSize64) > maximum {
			return "", fmt.Errorf("archive binary exceeds configured size limit")
		}
		match = entry
	}
	if match == nil {
		return "", fmt.Errorf("archive does not contain exact binary %s", binaryName)
	}
	reader, err := match.Open()
	if err != nil {
		return "", err
	}
	defer func() { _ = reader.Close() }()
	file, err := os.CreateTemp(directory, ".codex-on-lark-staged-*")
	if err != nil {
		return "", err
	}
	path := file.Name()
	writer := &boundedUpdateWriter{destination: file, remaining: maximum}
	if _, err := io.Copy(writer, reader); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

func extractExactReleaseBinary(archivePath, archiveName, binaryName, directory string, maximum int64) (string, error) {
	switch {
	case strings.HasSuffix(archiveName, ".zip"):
		return extractExactZipBinary(archivePath, binaryName, directory, maximum)
	case strings.HasSuffix(archiveName, ".tar.gz"):
		return extractExactTarGzBinary(archivePath, binaryName, directory, maximum)
	default:
		return "", fmt.Errorf("unsupported release archive %s", archiveName)
	}
}

func extractExactTarGzBinary(archivePath, binaryName, directory string, maximum int64) (string, error) {
	archive, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = archive.Close() }()
	gzipReader, err := gzip.NewReader(archive)
	if err != nil {
		return "", fmt.Errorf("open gzip stream: %w", err)
	}
	defer func() { _ = gzipReader.Close() }()
	reader := tar.NewReader(gzipReader)
	var staged string
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			_ = os.Remove(staged)
			return "", fmt.Errorf("read tar archive: %w", err)
		}
		if header.Name != binaryName {
			continue
		}
		if staged != "" {
			_ = os.Remove(staged)
			return "", fmt.Errorf("archive contains duplicate binary %s", binaryName)
		}
		if header.Typeflag != tar.TypeReg || header.Size < 0 || header.Size > maximum {
			return "", fmt.Errorf("archive binary is not a bounded regular file")
		}
		file, err := os.CreateTemp(directory, ".codex-on-lark-staged-*")
		if err != nil {
			return "", err
		}
		staged = file.Name()
		writer := &boundedUpdateWriter{destination: file, remaining: maximum}
		if _, err := io.Copy(writer, reader); err != nil {
			_ = file.Close()
			_ = os.Remove(staged)
			return "", err
		}
		if err := file.Sync(); err != nil {
			_ = file.Close()
			_ = os.Remove(staged)
			return "", err
		}
		if err := file.Close(); err != nil {
			_ = os.Remove(staged)
			return "", err
		}
	}
	if staged == "" {
		return "", fmt.Errorf("archive does not contain exact binary %s", binaryName)
	}
	return staged, nil
}

func (service *UpdateService) emit(event featureupdater.Event) {
	if service.observer != nil {
		service.observer(event)
	}
	if service.config.Progress == nil {
		return
	}
	if event.Product == "" {
		event.Product = ProductName
	}
	if event.CurrentVersion == "" {
		event.CurrentVersion = service.config.CurrentVersion
	}
	service.config.Progress(event)
}

// CheckForUpdate performs discovery only. Interactive installation must still
// call UpdateService.Prepare and render that exact Plan before approval.
func CheckForUpdate(ctx context.Context, currentVersion string, source featureupdater.Source) (*UpdateRelease, error) {
	return CheckForUpdateChannel(ctx, currentVersion, updatechannel.Stable, source)
}

func CheckForUpdateChannel(ctx context.Context, currentVersion string, channel updatechannel.Channel, source featureupdater.Source) (*UpdateRelease, error) {
	channel = channel.Effective()
	if source == nil {
		source = newGitHubUpdateSource()
	}
	release, err := latestUpdateRelease(ctx, source, channel)
	if errors.Is(err, errNoPrerelease) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := validateUpdateReleaseForChannel(release, channel); err != nil {
		return nil, err
	}
	newer, err := isNewerUpdateRelease(release.Tag, currentVersion, channel)
	if err != nil {
		return nil, err
	}
	if !newer {
		return nil, nil
	}
	copy := cloneUpdateRelease(release)
	return &copy, nil
}

func IsNewerStable(candidate, current string) (bool, error) {
	return featureupdater.IsNewerStable(candidate, current)
}

func IsTerminalUpdatePlanError(err error) bool {
	return errors.Is(err, featureupdater.ErrInvalidPlan) ||
		errors.Is(err, featureupdater.ErrPlanSuperseded) ||
		errors.Is(err, featureupdater.ErrPlanConsumed)
}

func DetectUpdateInstallation(executablePath string) (Installation, error) {
	if strings.TrimSpace(executablePath) == "" {
		path, err := os.Executable()
		if err != nil {
			return Installation{}, fmt.Errorf("locate current binary: %w", err)
		}
		executablePath = path
	}
	resolved := executablePath
	if path, err := filepath.EvalSymlinks(executablePath); err == nil {
		resolved = path
	}
	absolute, err := filepath.Abs(resolved)
	if err != nil {
		return Installation{}, fmt.Errorf("resolve current binary: %w", err)
	}
	installation := Installation{Kind: InstallStandalone, ExecutablePath: absolute}
	binDir := filepath.Dir(absolute)
	if filepath.Base(binDir) != "bin" {
		return installation, nil
	}
	packageDir := filepath.Dir(binDir)
	metadata, err := readPackageMetadata(filepath.Join(packageDir, "package.json"))
	if os.IsNotExist(err) {
		return installation, nil
	}
	if err != nil {
		return Installation{}, fmt.Errorf("inspect possible npm installation: %w", err)
	}
	if metadata.Name != ProductName && metadata.Name != identity.Legacy {
		return installation, nil
	}
	nodeModulesDir := filepath.Dir(packageDir)
	if filepath.Base(nodeModulesDir) != "node_modules" {
		return Installation{}, fmt.Errorf("npm package %s is not directly inside node_modules", packageDir)
	}
	prefixParent := filepath.Dir(nodeModulesDir)
	npmPrefix := prefixParent
	if filepath.Base(prefixParent) == "lib" {
		npmPrefix = filepath.Dir(prefixParent)
	}
	installation.Kind = InstallNPM
	installation.PackageDir = packageDir
	installation.NPMPrefix = npmPrefix
	return installation, nil
}

type packageMetadata struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

func readPackageMetadata(path string) (packageMetadata, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return packageMetadata{}, err
	}
	var metadata packageMetadata
	if err := json.Unmarshal(data, &metadata); err != nil {
		return packageMetadata{}, err
	}
	return metadata, nil
}

func runUpdateCommand(ctx context.Context, stdout io.Writer, name string, args ...string) error {
	command := exec.CommandContext(ctx, name, args...)
	processgroup.Prepare(command)
	command.Cancel = func() error { return processgroup.Kill(command) }
	command.Stdin = os.Stdin
	command.Stdout = stdout
	command.Stderr = os.Stderr
	return command.Run()
}

func npmExecutableName() string {
	if runtime.GOOS == "windows" {
		return "npm.cmd"
	}
	return "npm"
}

func releaseArchiveName(tag, goos, goarch string) string {
	return featureupdater.ReleaseArchiveName(ProductName)(tag, goos, goarch)
}

func releaseBinaryName(tag, goos, goarch string) string {
	name := fmt.Sprintf("%s-%s-%s-%s", ProductName, tag, goos, goarch)
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

func cloneUpdateRelease(release featureupdater.Release) featureupdater.Release {
	copy := release
	copy.Assets = append([]featureupdater.Asset(nil), release.Assets...)
	return copy
}
