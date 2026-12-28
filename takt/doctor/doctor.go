// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

// Package doctor implements the `takt-ai doctor` system health check: tool
// availability in PATH, ownership-manifest deployment state, memory service
// status, and free disk space.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/rou-cru/takt-ai/takt/agents/opencode"
	"github.com/rou-cru/takt-ai/takt/archify"
	"github.com/rou-cru/takt-ai/takt/codegraph"
	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/obs"
	"github.com/rou-cru/takt-ai/takt/setup"
	"github.com/rou-cru/takt-ai/takt/texts"
	"github.com/rou-cru/takt-ai/takt/verify"
	"github.com/rou-cru/takt-ai/takt/vfs"
)

const (
	// doctorCheckCapacity reserves the expected number of health checks.
	doctorCheckCapacity = 3
)

// Check names the report lists, and the prefixes and suffixes composing per-target ones.
const (
	controlPlaneCheckName    = "control-plane:health"
	sandboxCheckName         = "sandbox:confinement"
	toolCheckPrefix          = "tool:"
	deploymentCheckName      = "deployment:manifest"
	deploymentCheckPrefix    = "deployment:"
	binaryCheckSuffix        = ":binary"
	versionCheckSuffix       = ":version"
	codegraphCheckPrefix     = "codegraph"
	archifyCheckName         = "archify:skill"
	opencodeVersionCheckName = "opencode:version"
	vfsPluginCheckName       = "opencode:vfs-plugin"
	memoryPluginCheckName    = "opencode:memory-plugin"
	dagPluginCheckName       = "opencode:dag-plugin"
	sharedPluginCheckName    = "opencode:plugin-helpers"
)

// CheckStatus is the outcome of a single doctor check.
type CheckStatus string

// Check outcomes.
const (
	// CheckStatusPass describes a check that holds, including benign states
	// such as a workspace with no event store yet.
	CheckStatusPass CheckStatus = "pass"
	// CheckStatusWarn describes something functional but needing attention,
	// for example a store readable by other users.
	CheckStatusWarn CheckStatus = "warn"
	// CheckStatusFail describes a broken or missing capability. The report
	// may include a Remedy hint.
	CheckStatusFail CheckStatus = "fail"
)

// CheckResult is one health check outcome with an optional remediation hint.
type CheckResult struct {
	Name   string
	Status CheckStatus
	Detail string
	Remedy string
}

// DoctorReport aggregates every check executed in one doctor run.
type DoctorReport struct {
	Checks []CheckResult
}

// doctorTools are the CLI executables the Takt workflow depends on. The list
// is hardcoded because these are plain executable names; no catalog mapping
// exists for them.
var doctorTools = []string{"takt-ai", "opencode"}

// controlPlaneCheck inspects the event store of the workspace doctor runs in:
// it is the control plane's record, and the only part of it that outlives a
// session. A workspace without a store yet is healthy, not degraded.
func controlPlaneCheck(workspace string) CheckResult {
	const name = controlPlaneCheckName
	path, _ := obs.StorePath(workspace)
	health, err := obs.InspectStore(workspace)
	switch {
	case err != nil:
		return CheckResult{
			Name:   name,
			Status: CheckStatusFail,
			Detail: texts.DoctorEventStoreUnusablePrefix + err.Error(),
			Remedy: fmt.Sprintf(texts.DoctorEventStoreMoveRemedyFmt, path),
		}
	case !health.Exists:
		return CheckResult{Name: name, Status: CheckStatusPass, Detail: texts.DoctorEventStoreAbsent}
	case !health.Private:
		return CheckResult{
			Name:   name,
			Status: CheckStatusWarn,
			Detail: texts.DoctorEventStoreReadableByOthers,
			Remedy: fmt.Sprintf(texts.DoctorEventStoreChmodRemedyFmt, path),
		}
	case health.Degradations > 0:
		return CheckResult{
			Name:   name,
			Status: CheckStatusWarn,
			Detail: fmt.Sprintf(texts.DoctorControlBusDegradedFmt, health.Degradations),
			Remedy: texts.DoctorControlBusDegradedRemedy,
		}
	case health.Events == 0:
		return CheckResult{Name: name, Status: CheckStatusPass, Detail: texts.DoctorEventStoreEmpty}
	}
	return CheckResult{
		Name:   name,
		Status: CheckStatusPass,
		Detail: fmt.Sprintf(texts.DoctorEventStoreIntactFmt, health.Events, health.LastEventAt.Local().Format(time.DateTime)),
	}
}

// Run executes every doctor check and renders the report to stdout. Failed
// checks do not affect the returned error: only internal failures (home
// resolution, write errors) are returned as errors.
func Run(stdout io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf(texts.ResolveHomeDirFmt, err)
	}
	report := DoctorReport{Checks: toolChecks()}
	workspace := workingDirOrHome(home)
	report.Checks = append(report.Checks, controlPlaneCheck(workspace))
	report.Checks = append(report.Checks, sandboxCheck(workspace))
	report.Checks = append(report.Checks, deploymentChecks(home)...)
	report.Checks = append(report.Checks, memoryServiceCheck(context.Background()))
	report.Checks = append(report.Checks, codegraphChecks(home)...)
	if archifyInstalled(home) {
		report.Checks = append(report.Checks, archifyChecks(home)...)
	}
	report.Checks = append(report.Checks, opencodeVersionCheck(), opencodeVFSPluginCheck(home), opencodeMemoryPluginCheck(home), opencodeDAGPluginCheck(home), opencodeSharedPluginCheck(home))
	report.Checks = append(report.Checks, diskCheck(home))
	return render(stdout, report)
}

func sandboxCheck(workspace string) CheckResult {
	const name = sandboxCheckName
	health := vfs.CheckSandbox(workspace)
	status := CheckStatusPass
	if !health.OK {
		status = CheckStatusFail
	}
	return CheckResult{
		Name:   name,
		Status: status,
		Detail: health.Detail,
		Remedy: health.Remedy,
	}
}

// toolChecks returns one result per tool binary in doctorTools.
func toolChecks() []CheckResult {
	results := make([]CheckResult, 0, len(doctorTools))
	for _, tool := range doctorTools {
		results = append(results, toolCheck(tool))
	}
	return results
}

// toolCheck verifies a tool resolves in PATH and flags shadowed duplicates.
func toolCheck(tool string) CheckResult {
	name := toolCheckPrefix + tool
	path, err := exec.LookPath(tool)
	if err != nil {
		return CheckResult{
			Name:   name,
			Status: CheckStatusFail,
			Detail: fmt.Sprintf(texts.DoctorToolNotFoundFmt, tool),
			Remedy: fmt.Sprintf(texts.DoctorToolInstallRemedyFmt, tool),
		}
	}
	if copies := scanToolCopies(tool); len(copies) > 1 {
		return CheckResult{
			Name:   name,
			Status: CheckStatusWarn,
			Detail: fmt.Sprintf(texts.DoctorToolDuplicatesFmt, tool, path, len(copies), strings.Join(copies, model.ListSeparator)),
			Remedy: fmt.Sprintf(texts.DoctorToolDuplicatesRemedyFmt, tool),
		}
	}
	return CheckResult{
		Name:   name,
		Status: CheckStatusPass,
		Detail: fmt.Sprintf(texts.DoctorToolFoundFmt, tool, path),
	}
}

// scanToolCopies reports the cleaned, deduplicated PATH directories that
// contain a non-directory file named tool, in PATH order.
func scanToolCopies(tool string) []string {
	seen := make(map[string]bool)
	var copies []string
	for _, dir := range filepath.SplitList(os.Getenv(model.EnvPath)) {
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		if info, err := os.Stat(filepath.Join(dir, tool)); err == nil && !info.IsDir() {
			copies = append(copies, dir)
		}
	}
	return copies
}

// deploymentChecks returns the global manifest check plus one
// "deployment:<target>" check per seen target, counting missing
// files per target instead of only globally.
func deploymentChecks(home string) []CheckResult {
	const name = deploymentCheckName
	manifest, err := setup.LoadOwnershipManifest(home)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []CheckResult{{
				Name:   name,
				Status: CheckStatusWarn,
				Detail: fmt.Sprintf(texts.DoctorManifestMissingFmt, home),
				Remedy: texts.DoctorManifestMissingRemedy,
			}}
		}
		return []CheckResult{{
			Name:   name,
			Status: CheckStatusFail,
			Detail: err.Error(),
			Remedy: texts.DoctorManifestRepairRemedy,
		}}
	}
	total, byTarget := inspectDeployment(home, manifest)
	targetNames := make([]string, 0, len(byTarget))
	for target := range byTarget {
		targetNames = append(targetNames, string(target))
	}
	slices.Sort(targetNames)
	global := deploymentResult(name, texts.DoctorDeploymentManagedLabel, total)
	if total.missing == 0 && len(targetNames) > 0 {
		global.Detail += fmt.Sprintf(texts.DoctorDeploymentTargetsFmt, strings.Join(targetNames, model.ListSeparator))
	}
	checks := []CheckResult{global}
	for _, target := range targetNames {
		checks = append(checks, deploymentResult(deploymentCheckPrefix+target, target, byTarget[setup.OwnershipTarget(target)]))
	}
	return checks
}

type deploymentTotals struct {
	total, missing int
}

// inspectDeployment preserves the existing classification: any stat error is missing.
func inspectDeployment(home string, manifest *setup.OwnershipManifest) (deploymentTotals, map[setup.OwnershipTarget]deploymentTotals) {
	total := deploymentTotals{}
	byTarget := make(map[setup.OwnershipTarget]deploymentTotals)
	for entryPath, entry := range manifest.Entries {
		_, err := os.Stat(filepath.Join(home, filepath.FromSlash(entryPath)))
		total.add(err != nil)
		for _, target := range entry.Targets {
			counts := byTarget[target]
			counts.add(err != nil)
			byTarget[target] = counts
		}
	}
	return total, byTarget
}

func (t *deploymentTotals) add(missing bool) {
	t.total++
	if missing {
		t.missing++
	}
}

func deploymentResult(name, label string, totals deploymentTotals) CheckResult {
	if totals.missing > 0 {
		return CheckResult{
			Name: name, Status: CheckStatusWarn,
			Detail: fmt.Sprintf(texts.DoctorDeploymentMissingFmt, totals.missing, totals.total, label),
			Remedy: texts.DoctorDeploymentRestoreRemedy,
		}
	}
	return CheckResult{Name: name, Status: CheckStatusPass, Detail: fmt.Sprintf(texts.DoctorDeploymentDeployedFmt, totals.total, label)}
}

// binaryChecks probes one managed binary: whether a compatible copy resolved
// (on PATH or under Takt's managed path) and, when it did, its version. ok is
// false when the binary is missing, so the caller skips its remaining checks.
func binaryChecks(prefix, label, expectedVersion, managedPath, missingRemedy, binary string, found bool, verifyVersion func(string) (string, error)) ([]CheckResult, bool) {
	var binaryErr error
	if !found {
		binaryErr = fmt.Errorf(texts.DoctorBinaryMissingFmt, label, expectedVersion, managedPath)
	}
	checks := make([]CheckResult, 0, doctorCheckCapacity)
	checks = append(checks, CheckResult{
		Name:   prefix + binaryCheckSuffix,
		Status: checkStatusForError(binaryErr),
		Detail: checkDetailOrRemedy(binaryErr, fmt.Sprintf(texts.DoctorToolFoundFmt, label, binary), missingRemedy),
	})
	if binaryErr != nil {
		return checks, false
	}
	version, versionErr := verifyVersion(binary)
	return append(checks, CheckResult{
		Name:   prefix + versionCheckSuffix,
		Status: checkStatusForError(versionErr),
		Detail: checkDetailOrRemedy(versionErr, fmt.Sprintf(texts.DoctorBinaryVersionFmt, label, version), fmt.Sprintf(texts.DoctorBinaryReinstallRemedyFmt, label)),
	}), true
}

// codegraphChecks verifies a compatible codegraph binary (on PATH or Takt's
// managed copy) exists and answers its version, the two things its MCP entry needs.
func codegraphChecks(home string) []CheckResult {
	binary, found := codegraph.Resolve(home)
	checks, _ := binaryChecks(codegraphCheckPrefix, texts.CodeGraphLabel, codegraph.CodegraphVersion, codegraph.ManagedBinaryPath(home),
		texts.DoctorCodeGraphMissingRemedy,
		binary, found, codegraph.VerifyVersion)
	return checks
}

func archifyInstalled(home string) bool {
	cfg, err := setup.LoadInstalledConfig(home)
	if err != nil {
		return false
	}
	return slices.Contains(cfg.Components, string(model.ComponentArchify))
}

// archifyProbeTimeout bounds `node bin/archify.mjs doctor`, so a hung reused
// installation fails its check instead of keeping Run from rendering. Tests
// shorten it (export_test.go).
var archifyProbeTimeout = 30 * time.Second

// archifyChecks verifies, when ComponentArchify is selected, that the installed
// skill meets the pinned minimum version and passes `node bin/archify.mjs
// doctor`. The remedy follows what would repair the copy: sync for a managed
// tree missing or off its receipt, the user for a copy installed outside Takt,
// the manifest first when it is unreadable, and Node.js when the managed tree
// still matches.
func archifyChecks(home string) []CheckResult {
	const name = archifyCheckName
	fail := func(detail, remedy string) []CheckResult {
		return []CheckResult{{Name: name, Status: CheckStatusFail, Detail: detail, Remedy: remedy}}
	}
	managed, manifestErr := archifyManaged(home)
	repair := texts.DoctorArchifySyncRemedy
	switch {
	case manifestErr != nil:
		repair = fmt.Sprintf(texts.DoctorArchifyManifestRemedyFmt,
			filepath.Join(home, setup.OwnershipManifestFilename), manifestErr)
	case !managed:
		repair = fmt.Sprintf(texts.DoctorArchifyUnmanagedRemedyFmt, model.ArchifySkillDir(home))
	}
	if _, found := archify.Resolve(home); !found {
		return fail(fmt.Sprintf(texts.DoctorArchifyMissingFmt, archify.Version, model.ArchifySkillDir(home)), repair)
	}
	ctx, cancel := context.WithTimeout(context.Background(), archifyProbeTimeout)
	defer cancel()
	version, err := archify.Verify(ctx, home)
	if err == nil {
		return []CheckResult{{
			Name:   name,
			Status: CheckStatusPass,
			Detail: fmt.Sprintf(texts.DoctorArchifyReadyFmt, version, model.ArchifySkillDir(home)),
		}}
	}
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	detail := err.Error()
	if timedOut {
		detail = fmt.Sprintf(texts.DoctorArchifyTimeoutFmt, archifyProbeTimeout)
	}
	if manifestErr == nil && managed && archify.Intact(home) {
		if timedOut {
			return fail(detail, texts.DoctorArchifyStallRemedy+texts.DoctorArchifyUnchangedSuffix)
		}
		return fail(detail, texts.DoctorArchifyNodeRemedy+texts.DoctorArchifyUnchangedSuffix)
	}
	switch {
	case timedOut && manifestErr != nil:
		// The stall says nothing about the copy, while the unreadable manifest
		// already keeps Takt from telling who owns it: both steps stand.
		return fail(detail, fmt.Sprintf(texts.DoctorArchifyStallManifestFmt, filepath.Join(home, setup.OwnershipManifestFilename), manifestErr))
	case timedOut && !managed:
		// Takt cannot tell whether the runtime or the copy stalls, so both are named.
		return fail(detail, fmt.Sprintf(texts.DoctorArchifyStallUnmanagedFmt, model.ArchifySkillDir(home)))
	case timedOut:
		return fail(detail, repair)
	}
	return fail(detail, fmt.Sprintf(texts.DoctorArchifyNodePrefixFmt, repair))
}

// archifyManaged reports whether the ownership manifest records the Archify
// receipt, the evidence that Takt extracted the tree at the skill path. Only a
// missing manifest means no record; a manifest that cannot be read or parsed
// leaves ownership unknown and is returned as an error.
func archifyManaged(home string) (bool, error) {
	manifest, err := setup.LoadOwnershipManifest(home)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, owned := manifest.Entries[model.ArchifyManagedMarkerKey]
	return owned, nil
}

// workingDirOrHome resolves the directory doctor should report a project
// for. os.Getwd() failing is rare and not worth failing Run() over.
func workingDirOrHome(home string) string {
	if dir, err := os.Getwd(); err == nil {
		return dir
	}
	return home
}

// memoryServiceCheck probes the memory service's status and never starts it (PR-MSV-33): ready, not
// ready with its reason, unreachable, and malformed response are each their own outcome.
// A ready service with entries lacking a semantic vector is a coverage gap, reported as a warning.
func memoryServiceCheck(ctx context.Context) CheckResult {
	const name = verify.MemoryServiceCheckID
	dir, err := memory.ResolveDir()
	if err != nil {
		return CheckResult{Name: name, Status: CheckStatusFail, Detail: fmt.Sprintf(texts.MemoryDirResolveFailedFmt, err)}
	}
	status, health, err := memory.Assess(ctx, dir)
	switch health {
	case memory.HealthUnreachable:
		return CheckResult{Name: name, Status: CheckStatusFail, Detail: fmt.Sprintf(texts.MemoryServiceUnreachableFmt, dir), Remedy: texts.DoctorMemoryStartInitRemedy}
	case memory.HealthMalformed:
		return CheckResult{Name: name, Status: CheckStatusFail, Detail: fmt.Sprintf(texts.MemoryServiceMalformedFmt, dir, err),
			Remedy: fmt.Sprintf(texts.DoctorMemorySocketRemedyFmt, filepath.Join(dir, memory.SocketFile))}
	case memory.HealthNotReady:
		result := CheckResult{Name: name, Status: CheckStatusFail, Detail: fmt.Sprintf(texts.MemoryServiceNotReadyFmt, status.Version, status.State, status.Reason)}
		if status.State == memory.StateNoStore {
			result.Remedy = texts.DoctorMemoryStartInitRemedy
		}
		return result
	case memory.HealthReady, memory.HealthUncovered:
		// Reachable and ready: judged below by embedding state and vector coverage.
	}
	if health == memory.HealthReady {
		return CheckResult{Name: name, Status: CheckStatusPass, Detail: fmt.Sprintf(texts.MemoryServiceReadyFmt, status.Version, status.Total)}
	}
	return memoryCoverageWarning(name, status)
}

// memoryCoverageWarning reports entries without a semantic vector and, when the service gives one, the
// embedding failure behind them, with the way to restore the model.
func memoryCoverageWarning(name string, status memory.StatusOutput) CheckResult {
	var details []string
	if status.Covered < status.Total {
		details = append(details, fmt.Sprintf(texts.MemoryServiceUncoveredFmt, status.Version, status.Total-status.Covered, status.Total))
	}
	result := CheckResult{Name: name, Status: CheckStatusWarn}
	if status.EmbeddingError != model.Empty {
		details = append(details, fmt.Sprintf(texts.MemoryServiceEmbeddingFailedFmt, status.Version, status.EmbeddingError))
		result.Remedy = texts.DoctorMemoryEmbeddingRemedy
	}
	result.Detail = strings.Join(details, model.Space)
	return result
}

func checkStatusForError(err error) CheckStatus {
	if err != nil {
		return CheckStatusFail
	}
	return CheckStatusPass
}

// opencodeVersionCheck reports whether the installed OpenCode meets the minimum
// release Takt supports (opencodeapi.MinimumVersion). An older install skips
// Takt's plugins or lacks the session identity the memory tools rely on, without
// an error of its own.
func opencodeVersionCheck() CheckResult {
	const name = opencodeVersionCheckName
	handshake, err := opencode.Handshake(context.Background())
	if errors.Is(err, opencodeapi.ErrVersion) {
		return CheckResult{
			Name:   name,
			Status: CheckStatusFail,
			Detail: opencodeapi.RedactError(err).Error(),
			Remedy: texts.DoctorOpenCodeUpgradeRemedy,
		}
	}
	if err != nil {
		return CheckResult{
			Name:   name,
			Status: CheckStatusWarn,
			Detail: texts.DoctorOpenCodeHandshakeFailedPrefix + opencodeapi.RedactError(err).Error(),
			Remedy: texts.DoctorOpenCodeHandshakeRemedy,
		}
	}
	return CheckResult{Name: name, Status: CheckStatusPass, Detail: fmt.Sprintf(texts.DoctorOpenCodeReadyFmt, handshake.Version)}
}

// opencodeVFSPluginCheck reports whether the governed VFS plugin is deployed
// with the native write tools denied, so OpenCode mutations go through the
// durable core instead of the workspace.
func opencodeVFSPluginCheck(home string) CheckResult {
	return opencodePluginCheck(home, vfsPluginCheckName, model.VFSPluginFile, texts.DoctorPluginVFSLabel, texts.DoctorPluginVFSDeploys)
}

// opencodeMemoryPluginCheck reports whether the memory plugin is deployed.
// Without it nothing binds each crew call to its session and agent, so the
// memory tools refuse every call.
func opencodeMemoryPluginCheck(home string) CheckResult {
	return opencodePluginCheck(home, memoryPluginCheckName, opencode.MemoryPluginFile, texts.DoctorPluginMemoryLabel, texts.DoctorPluginMemoryDeploys)
}

// opencodeDAGPluginCheck reports whether the DAG view plugin is deployed at its
// TUI discovery path, so the execution DAG is not silently missing from OpenCode.
func opencodeDAGPluginCheck(home string) CheckResult {
	return opencodePluginCheck(home, dagPluginCheckName, opencode.DagPluginFile, texts.DoctorPluginDAGLabel, texts.DoctorPluginDAGDeploys)
}

// opencodeSharedPluginCheck reports whether the helper module the plugins
// import is deployed: without it none of them loads.
func opencodeSharedPluginCheck(home string) CheckResult {
	return opencodePluginCheck(home, sharedPluginCheckName, opencode.SharedPluginFile, texts.DoctorPluginSharedLabel, texts.DoctorPluginSharedDeploys)
}

// opencodePluginCheck verifies one Takt-deployed OpenCode plugin is a regular file, so a
// missing or replaced plugin is reported instead of silently disabling its behavior.
func opencodePluginCheck(home, name, file, label, deploys string) CheckResult {
	plugin := model.OpenCodePluginPath(home, file)
	info, err := os.Stat(plugin)
	if err != nil {
		return CheckResult{
			Name:   name,
			Status: CheckStatusWarn,
			Detail: fmt.Sprintf(texts.DoctorPluginNotInstalledFmt, label),
			Remedy: fmt.Sprintf(texts.DoctorPluginDeployRemedyFmt, deploys),
		}
	}
	if !info.Mode().IsRegular() {
		return CheckResult{
			Name:   name,
			Status: CheckStatusFail,
			Detail: fmt.Sprintf(texts.DoctorPluginNotRegularFmt, plugin),
			Remedy: texts.DoctorPluginRemoveRemedy,
		}
	}
	return CheckResult{Name: name, Status: CheckStatusPass, Detail: fmt.Sprintf(texts.DoctorPluginInstalledFmt, plugin)}
}

func checkDetailOrRemedy(err error, okDetail, remedy string) string {
	if err == nil {
		return okDetail
	}
	return err.Error() + texts.DoctorDetailRemedySep + remedy
}

// diskCheck reports free space on the filesystem holding ~/.takt-ai.
func diskCheck(home string) CheckResult {
	dir := filepath.Join(home, model.StateDirName)
	free, err := statfsFreeBytes(dir)
	if err != nil {
		return CheckResult{
			Name:   diskCheckName,
			Status: CheckStatusWarn,
			Detail: fmt.Sprintf(texts.DoctorDiskUnknownFmt, dir),
		}
	}
	return ClassifyFreeSpace(dir, free)
}

// diskCheckName names the free-space check in the report.
const diskCheckName = "disk:space"

// ClassifyFreeSpace turns the bytes free on the filesystem holding dir into a
// check result: a failure under 10 MB, a warning under 100 MB, a pass above.
func ClassifyFreeSpace(dir string, free uint64) CheckResult {
	const mb = 1024 * 1024
	megabytes := free / mb
	switch {
	case free < 10*mb:
		return CheckResult{
			Name:   diskCheckName,
			Status: CheckStatusFail,
			Detail: fmt.Sprintf(texts.DoctorDiskCriticalFmt, megabytes, dir),
		}
	case free < 100*mb:
		return CheckResult{
			Name:   diskCheckName,
			Status: CheckStatusWarn,
			Detail: fmt.Sprintf(texts.DoctorDiskLowFmt, megabytes),
		}
	default:
		return CheckResult{
			Name:   diskCheckName,
			Status: CheckStatusPass,
			Detail: fmt.Sprintf(texts.DoctorDiskOKFmt, megabytes, dir),
		}
	}
}

// statfsFreeBytes reports bytes available to unprivileged users on dir's
// filesystem (f_bsize * f_bavail).
func statfsFreeBytes(dir string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bsize) * stat.Bavail, nil
}

// checkIcons renders the fixed-width status markers.
var checkIcons = map[CheckStatus]string{
	CheckStatusPass: texts.DoctorIconPass,
	CheckStatusWarn: texts.DoctorIconWarn,
	CheckStatusFail: texts.DoctorIconFail,
}

// terminalText escapes control characters, line breaks included, in text a
// check carries from outside (memory service responses, error bodies), so it can
// neither drive the terminal nor forge report lines.
func terminalText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			quoted := strconv.QuoteRuneToASCII(r)
			b.WriteString(quoted[1 : len(quoted)-1])
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// render writes the report in the format established by the validation
// branch: header, per-check lines with optional remedy lines, summary,
// and overall status.
func render(w io.Writer, report DoctorReport) error {
	var out strings.Builder
	out.WriteString(texts.DoctorHeader)

	var passed, failed, warnings int
	for _, check := range report.Checks {
		switch check.Status {
		case CheckStatusPass:
			passed++
		case CheckStatusWarn:
			warnings++
		case CheckStatusFail:
			failed++
		}
		fmt.Fprintf(&out, texts.DoctorCheckLineFmt, checkIcons[check.Status], check.Name, terminalText(check.Detail))
		if check.Remedy != model.Empty {
			fmt.Fprintf(&out, texts.DoctorRemedyLineFmt, terminalText(check.Remedy))
		}
	}

	fmt.Fprintf(&out, texts.DoctorSummaryFmt, passed, failed, warnings)
	status := texts.DoctorStatusHealthy
	if failed > 0 {
		status = texts.DoctorStatusUnhealthy
	} else if warnings > 0 {
		status = texts.DoctorStatusDegraded
	}
	fmt.Fprintf(&out, texts.DoctorStatusLineFmt, status)

	if _, err := io.WriteString(w, out.String()); err != nil {
		return err
	}
	if failed > 0 {
		return ErrUnhealthy
	}
	return nil
}

// ErrUnhealthy reports that at least one check failed, so scripts can act on
// the exit status; the report itself was already written.
var ErrUnhealthy = errors.New(texts.DoctorUnhealthy)
