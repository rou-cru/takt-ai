// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package verify collects functional evidence without invoking agent tools or authentication.
package verify

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// State distinguishes evidence from an inability to obtain evidence.
type State string

// Check states: verified means evidence was obtained, not verified means the
// check ran and found nothing to confirm, not verifiable means no evidence
// could be collected at all.
const (
	Verified      State = "verified"
	NotVerified   State = "not verified"
	NotVerifiable State = "not verifiable"
)

// CheckResult pairs a capability ID with the evidence obtained, so a report
// distinguishes proof from an inability to check.
type CheckResult struct {
	ID          string
	State       State
	Explanation string
}

// Report states functional availability separately from installation success,
// because installed files can still fail to load.
type Report struct {
	Checks    []CheckResult
	Ready     bool
	FinalNote string
}

// ReloadStatus carries the reload attempt and its error, since a successful
// deployment can still leave the running server unreloaded.
type ReloadStatus struct {
	Attempted bool
	Err       error
}

// Collect gathers evidence from installed configuration and native inventory
// only; it installs nothing and needs no credentials, so it is safe on a live
// setup.
func Collect(ctx context.Context, rootDir string) Report {
	return CollectWithReload(ctx, rootDir, ReloadStatus{})
}

// CollectWithReload extends Collect with the result of the post-deployment
// OpenCode reload. It keeps the existing no-reload API for diagnostics.
func CollectWithReload(ctx context.Context, rootDir string, reload ReloadStatus) Report {
	manifest, err := setup.LoadOwnershipManifest(rootDir)
	if err != nil {
		return summarize([]CheckResult{{installationCheckID, NotVerifiable, fmt.Sprintf(texts.VerifyInstallationUnknownFmt, err)}})
	}
	produce := func() []CheckResult { return produceChecks(ctx, rootDir, openCodeInstalled(manifest)) }
	var checks []CheckResult
	if reload.Attempted && reload.Err == nil {
		// Reload's POST /api/location/reload returns as soon as the HTTP
		// response arrives, before OpenCode finishes connecting managed MCP
		// servers or evaluating plugins, so a single sample here races those
		// async effects. Give it a bounded window to settle instead.
		checks = settleAfterReload(ctx, produce)
	} else {
		checks = produce()
	}
	checks = append(checks, reloadCheck(reload)...)
	return summarize(checks)
}

// openCodeInstalled reports whether the ownership manifest records an
// OpenCode-owned file.
func openCodeInstalled(manifest *setup.OwnershipManifest) bool {
	for _, entry := range manifest.Entries {
		if slices.Contains(entry.Targets, setup.TargetOpenCode) {
			return true
		}
	}
	return false
}

// produceChecks runs the managed-MCP and native-orchestrator checks when
// OpenCode is installed, in place of an unbuilt one.
func produceChecks(ctx context.Context, rootDir string, openCode bool) []CheckResult {
	var checks []CheckResult
	if openCode {
		checks = append(checks, managedMCPChecks(ctx, rootDir, setup.TargetOpenCode)...)
		checks = append(checks, nativeOpenCodeChecks(ctx, rootDir)...)
	} else {
		checks = append(checks, CheckResult{orchestratorUnbuiltCheckID, NotVerifiable, texts.VerifyOrchestratorRequiresOpenCode})
	}
	return checks
}

// reloadCheck turns the reload attempt into one check, or none when no reload
// was attempted.
func reloadCheck(reload ReloadStatus) []CheckResult {
	if !reload.Attempted {
		return nil
	}
	if reload.Err != nil {
		return []CheckResult{{reloadCheckID, NotVerified, fmt.Sprintf(texts.VerifyReloadFailedFmt, reload.Err)}}
	}
	return []CheckResult{{reloadCheckID, Verified, texts.VerifyReloadOK}}
}

// reloadSettleTimeout and reloadSettleInterval bound settleAfterReload's wait
// for OpenCode to connect managed MCP servers and evaluate plugins after a
// reload, at the same order of magnitude as takt/memory/client.go's availability
// polls.
const (
	reloadSettleTimeout  = 5 * time.Second
	reloadSettleInterval = 250 * time.Millisecond
)

// settleAfterReload retries produce on a bounded schedule until no check
// comes back NotVerified or the settle window elapses, then returns the last
// checks observed. It never blocks past reloadSettleTimeout and never errors.
func settleAfterReload(ctx context.Context, produce func() []CheckResult) []CheckResult {
	checks := produce()
	if !anyNotVerified(checks) {
		return checks
	}
	deadline, cancel := context.WithTimeout(ctx, reloadSettleTimeout)
	defer cancel()
	ticker := time.NewTicker(reloadSettleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-deadline.Done():
			return checks
		case <-ticker.C:
			// A sample taken while ctx was cancelled reflects the cancellation,
			// not OpenCode: the last real sample stands.
			next := produce()
			if ctx.Err() != nil {
				return checks
			}
			checks = next
			if !anyNotVerified(checks) {
				return checks
			}
		}
	}
}

// anyNotVerified reports whether any check is NotVerified, the transient
// state settleAfterReload retries. NotVerifiable is a hard query error that a
// fast retry will not fix, so it is left alone.
func anyNotVerified(checks []CheckResult) bool {
	for _, check := range checks {
		if check.State == NotVerified {
			return true
		}
	}
	return false
}

func summarize(checks []CheckResult) Report {
	slices.SortFunc(checks, func(a, b CheckResult) int { return strings.Compare(a.ID, b.ID) })
	report := Report{Checks: checks, Ready: len(checks) > 0}
	for _, check := range checks {
		report.Ready = report.Ready && check.State == Verified
	}
	// Only a ready report needs a note: it states the scope the checks do not
	// cover. Otherwise the verdict line and the failed checks say it all.
	if report.Ready {
		report.FinalNote = texts.VerifyFinalNote
	}
	return report
}

// Failed reports whether any capability failed its check. A check that could
// not run (NotVerifiable) leaves its capability unconfirmed, not failed.
func (r Report) Failed() bool {
	for _, check := range r.Checks {
		if check.State == NotVerified {
			return true
		}
	}
	return false
}
