package lifecycle

import (
	"context"
	"fmt"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/verify"
)

// InstalledPreview resolves the installed record's plans so drift judges what was installed.
func InstalledPreview(rootDir string) (InstallPreview, error) {
	installed, err := setup.LoadInstalledConfig(rootDir)
	if err != nil {
		return InstallPreview{}, err
	}
	// DefaultPlanRequest never populates OpenCode, so this always resets the
	// recorded fallback model/prompt to defaults, keeping the rest of the
	// recorded selection.
	defaults, err := setup.DefaultPlanRequest()
	if err != nil {
		return InstallPreview{}, err
	}
	installed.OpenCode = defaults.OpenCode
	preview, err := PreviewLifecycle(ActionInstall, rootDir, installed)
	if err != nil {
		return InstallPreview{}, err
	}
	installPreview, ok := preview.(InstallPreview)
	if !ok {
		return InstallPreview{}, fmt.Errorf(texts.LifecyclePreviewNotInstallFmt, preview)
	}
	return installPreview, nil
}

// PreviewUninstall computes what uninstalling would remove or preserve without
// touching disk.
func PreviewUninstall(rootDir string) (setup.UninstallResult, error) {
	preview, err := PreviewLifecycle(ActionUninstall, rootDir, setup.PlanRequest{})
	if err != nil {
		return setup.UninstallResult{}, err
	}
	result, ok := preview.(setup.UninstallResult)
	if !ok {
		return setup.UninstallResult{}, fmt.Errorf(texts.LifecyclePreviewNotUninstallFmt, preview)
	}
	return result, nil
}

// VerifyDeployment reports readiness after a completed install or sync,
// including how the OpenCode reload went.
func VerifyDeployment(ctx context.Context, rootDir string, result LifecycleResult) verify.Report {
	return verify.CollectWithReload(ctx, rootDir, verify.ReloadStatus{
		Attempted: result.ReloadAttempted,
		Err:       result.ReloadError,
	})
}

// applyRetention carries out the user's keep/remove choices after a completed
// uninstall, still under its operation lock, and folds the outcome into
// result. Kept files share the retained directory the memory backup reserved.
func (runtime Runtime) applyRetention(ctx context.Context, rootDir string, result LifecycleResult) (LifecycleResult, error) {
	choices := runtime.Retention
	choices.RetainedDir = result.RetainedDir
	retention, err := setup.ApplyUninstallRetention(ctx, rootDir, choices, time.Now())
	result.Uninstall.Removed = append(result.Uninstall.Removed, retention.Removed...)
	result.Retained, result.Uninstall.NotApplied = retention.Retained, retention.NotApplied
	if retention.RetainedDir != model.Empty {
		result.RetainedDir = retention.RetainedDir
	}
	result.Uninstall.Incomplete = append(result.Uninstall.Incomplete, retention.Incomplete...)
	if Cancelled(ctx, err) {
		result.Outcome = CancelledOutcome(len(result.Uninstall.Removed) + len(result.Uninstall.Restored) + len(result.Retained))
		return result, nil
	}
	return result, err
}
