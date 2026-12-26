// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package archify acquires, verifies, and locates the pinned Archify skill
// release for Takt deployments.
package archify

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/catalog"
	"github.com/rou-cru/takt-ai/takt/internal/semver"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

const (
	// Version is the pinned Archify release Takt installs and expects.
	Version = "3.3.5"
	// ArchiveURL is the immutable upstream release archive for Version.
	ArchiveURL = "https://github.com/tt-a1i/archify/releases/download/v3.3.5/archify.zip"
	// ArchiveSHA256 is the expected SHA-256 digest of ArchiveURL.
	ArchiveSHA256 = "9bd02384334090925b39bd08475b08853969c123bd8d120e85eefcc11c903277"
	// ArchiveSize is the exact byte length of ArchiveURL.
	ArchiveSize int64 = 5844944

	downloadTimeout  = 2 * time.Minute
	doctorWaitDelay  = 2 * time.Second
	dirMode          = os.FileMode(0o755)
	regularFileMode  = os.FileMode(0o644)
	scriptFileMode   = os.FileMode(0o755)
	updateCheckOff   = "ARCHIFY_UPDATE_CHECK_DISABLED=1"
	archiveRootEntry = "archify/"
)

// Archify doctor probe command line.
const (
	doctorArg = "doctor"
)

// Receipt and archive path tokens.
const (
	// stagingDirPattern names the temporary directory an archive is extracted into.
	stagingDirPattern = ".takt-archify-stage-*"
	// dirSuffix marks a directory path in the receipt listing.
	dirSuffix = "/"
	// parentPrefix opens a path that escapes its root.
	parentPrefix = model.ParentDir + model.Slash
	// scriptExt marks an extracted module that keeps the script mode.
	scriptExt = ".mjs"
	// receiptFields is the field count of a receipt line: digest, mode and path.
	receiptFields = 3
	// receiptDirLineFmt renders one directory line of the receipt listing.
	receiptDirLineFmt = "- %04o %s/\n"
	// receiptFileLineFmt renders one file line of the receipt listing.
	receiptFileLineFmt = "%s %04o %s\n"
)

// packageManifest is the part of the Archify package.json acquisition reads.
type packageManifest struct {
	Version string `json:"version"`
}

var (
	// binaryRelPath and receiptFile are relative to the Archify skill directory.
	binaryRelPath = strings.TrimPrefix(model.ArchifyBinaryRelPath, model.ArchifySkillRelDir+"/")
	receiptFile   = path.Base(model.ArchifyManagedMarkerKey)
)

// Manifest pins the URL, digest, size and version acquisition verifies
// together, so a download is accepted only at the shipped release and byte
// length.
type Manifest struct {
	URL     string
	SHA256  string
	Size    int64
	Version string
}

// Pinned is the single manifest Takt ships, so acquisition, resolution and
// verification agree on one release.
func Pinned() Manifest {
	return Manifest{
		URL:     ArchiveURL,
		SHA256:  ArchiveSHA256,
		Size:    ArchiveSize,
		Version: Version,
	}
}

// InstalledVersion reports an existing install's version, letting callers
// compare it with a minimum without parsing package.json themselves.
func InstalledVersion(root string) (string, error) {
	return packageVersion(model.ArchifySkillDir(root))
}

func packageVersion(skillDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(skillDir, model.PackageJSONFile))
	if err != nil {
		return model.Empty, fmt.Errorf(texts.ArchifyReadPackageFmt, model.PackageJSONFile, err)
	}
	var pkg packageManifest
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return model.Empty, fmt.Errorf(texts.ArchifyParsePackageFmt, model.PackageJSONFile, err)
	}
	version := strings.TrimSpace(pkg.Version)
	if version == model.Empty {
		return model.Empty, fmt.Errorf(texts.ArchifyPackageNoVersionFmt, model.PackageJSONFile)
	}
	return version, nil
}

// Resolve checks the install against the pinned minimum and returns its CLI
// path, so a caller does not download over a usable tree.
func Resolve(root string) (string, bool) {
	return Pinned().Resolve(root)
}

// Resolve checks the install against m.Version and returns its CLI path, so
// acquisition only skips a tree that meets the pinned release.
func (m Manifest) Resolve(root string) (string, bool) {
	if _, found := installedVersionIn(model.ArchifySkillDir(root), m.Version); !found {
		return model.Empty, false
	}
	abs, err := filepath.Abs(model.ArchifyBinaryPath(root))
	if err != nil {
		return model.Empty, false
	}
	return abs, true
}

// Intact reports whether the Archify tree under root is exactly the tree Takt
// extracted: its receipt is a regular file whose recorded listing matches every
// file and directory now in the tree. A copy installed without Takt carries no
// receipt.
func Intact(root string) bool {
	skillDir := model.ArchifySkillDir(root)
	receipt := filepath.Join(skillDir, receiptFile)
	if info, err := os.Lstat(receipt); err != nil || !info.Mode().IsRegular() {
		return false
	}
	recorded, err := os.ReadFile(receipt)
	if err != nil {
		return false
	}
	current, err := treeListing(skillDir)
	return err == nil && bytes.Equal(recorded, current)
}

// Removable reports whether the Archify tree under root still holds only what
// Takt extracted under receiptDigest: a receipt with that digest, and every
// remaining file and directory matching its line. Entries may be missing, as
// after a partial removal, but none may be added or changed. An error means the
// tree could not be inspected, which is no evidence either way.
func Removable(root, receiptDigest string) (bool, error) {
	paths, err := removablePaths(model.ArchifySkillDir(root), receiptDigest)
	return paths != nil, err
}

// RemoveExtracted removes the tree under root while Removable holds, deepest
// entry first and through an os.Root, so nothing beyond the tree or outside the
// receipt is touched. The receipt goes last, so a failure leaves a removal a
// later call can resume.
func RemoveExtracted(root, receiptDigest string) error {
	skillDir := model.ArchifySkillDir(root)
	paths, err := removablePaths(skillDir, receiptDigest)
	if err != nil {
		return fmt.Errorf(texts.ArchifyInspectTreeFmt, skillDir, err)
	}
	if paths == nil {
		return fmt.Errorf(texts.ArchifyTreeNotReceiptFmt, skillDir)
	}
	tree, err := os.OpenRoot(skillDir)
	if err != nil {
		return err
	}
	defer func() { _ = tree.Close() }()
	var dirs []string
	for _, rel := range paths {
		if strings.HasSuffix(rel, dirSuffix) {
			dirs = append(dirs, strings.TrimSuffix(rel, dirSuffix))
			continue
		}
		if err := removeIfPresent(tree, rel); err != nil {
			return err
		}
	}
	// A directory sorts after its own path's prefix, so reverse lexical order
	// removes each directory after every directory below it.
	slices.Sort(dirs)
	for _, rel := range slices.Backward(dirs) {
		if err := removeIfPresent(tree, rel); err != nil {
			return err
		}
	}
	if err := removeIfPresent(tree, receiptFile); err != nil {
		return err
	}
	if err := os.Remove(skillDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// removablePaths returns the entries now in the tree at skillDir, with a
// trailing slash for directories, when the receipt there has receiptDigest,
// every recorded path is canonical and inside the tree, and every current
// entry matches its recorded line. It returns nil when the tree does not
// qualify, and an error when it cannot be inspected.
func removablePaths(skillDir, receiptDigest string) ([]string, error) {
	receipt := filepath.Join(skillDir, receiptFile)
	info, err := os.Lstat(receipt)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil
	}
	raw, err := os.ReadFile(receipt)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != receiptDigest {
		return nil, nil
	}
	recorded := make(map[string]bool)
	for _, line := range strings.SplitAfter(string(raw), model.Newline) {
		if line == model.Empty {
			continue
		}
		if _, ok := listedPath(line); !ok {
			return nil, nil
		}
		recorded[line] = true
	}
	current, err := treeListing(skillDir)
	if errors.Is(err, errUnlistable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	paths := []string{}
	for _, line := range strings.SplitAfter(string(current), model.Newline) {
		if line == model.Empty {
			continue
		}
		if !recorded[line] {
			return nil, nil
		}
		rel, _ := listedPath(line)
		paths = append(paths, rel)
	}
	return paths, nil
}

// listedPath validates a receipt line before it is trusted, so a malformed or
// escaping path can never select an entry outside the tree.
func listedPath(line string) (string, bool) {
	fields := strings.SplitN(strings.TrimSuffix(line, model.Newline), model.Space, receiptFields)
	if len(fields) != receiptFields || !strings.HasSuffix(line, model.Newline) {
		return model.Empty, false
	}
	rel := fields[2]
	clean := strings.TrimSuffix(rel, dirSuffix)
	if clean == model.Empty || clean == receiptFile || strings.Contains(clean, model.Backslash) || path.IsAbs(clean) ||
		path.Clean(clean) != clean || clean == model.ParentDir || strings.HasPrefix(clean, parentPrefix) {
		return model.Empty, false
	}
	return rel, true
}

// removeIfPresent keeps a resumable removal idempotent: an entry already gone
// is not an error.
func removeIfPresent(tree *os.Root, rel string) error {
	if err := tree.Remove(filepath.FromSlash(rel)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Acquire installs m only when Resolve finds no compatible copy, so repeated
// runs never replace a usable tree.
func (m Manifest) Acquire(ctx context.Context, client *http.Client, root string) (binPath string, installed bool, err error) {
	if binPath, found := m.Resolve(root); found {
		return binPath, false, nil
	}
	destDir := model.ArchifySkillDir(root)
	if _, err := os.Lstat(destDir); !errors.Is(err, os.ErrNotExist) {
		if err == nil {
			return model.Empty, false, fmt.Errorf(texts.ArchifyDirUnsatisfiedFmt, destDir, m.Version)
		}
		return model.Empty, false, fmt.Errorf(texts.ArchifyInspectDirFmt, destDir, err)
	}
	body, err := downloadArchive(ctx, client, m)
	if err != nil {
		return model.Empty, false, err
	}
	if err := extractArchive(body, root, destDir, m.Version); err != nil {
		return model.Empty, false, err
	}
	abs, err := filepath.Abs(model.ArchifyBinaryPath(root))
	if err != nil {
		return model.Empty, false, err
	}
	return abs, true, nil
}

// Verify returns the version only after the install meets the pinned minimum
// and its own doctor passes, so callers can treat the tree as proven.
func Verify(ctx context.Context, root string) (string, error) {
	binPath, found := Resolve(root)
	if !found {
		return model.Empty, fmt.Errorf(texts.ArchifyNotFoundFmt, Version, model.ArchifySkillDir(root))
	}
	version, err := InstalledVersion(root)
	if err != nil {
		return model.Empty, err
	}
	cmd := exec.CommandContext(ctx, model.NodeBinary, binPath, doctorArg)
	cmd.Env = append(os.Environ(), updateCheckOff)
	// A descendant that outlives a cancelled probe must not hold its output open.
	cmd.WaitDelay = doctorWaitDelay
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == model.Empty {
			return model.Empty, fmt.Errorf(texts.ArchifyDoctorFailedFmt, err)
		}
		return model.Empty, fmt.Errorf(texts.ArchifyDoctorFailedOutputFmt, err, msg)
	}
	return version, nil
}

func downloadArchive(ctx context.Context, client *http.Client, m Manifest) (body []byte, err error) {
	dlCtx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, m.URL, nil)
	if err != nil {
		return nil, fmt.Errorf(texts.ArchifyDownloadFmt, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf(texts.ArchifyDownloadFmt, err)
	}
	defer func() { err = errors.Join(err, resp.Body.Close()) }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(texts.ArchifyDownloadHTTPFmt, m.URL, resp.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, m.Size+1))
	if err != nil {
		return nil, fmt.Errorf(texts.ArchifyReadArchiveFmt, err)
	}
	if int64(len(body)) != m.Size {
		return nil, fmt.Errorf(texts.ArchifyArchiveSizeFmt, len(body), m.Size)
	}
	sum := sha256.Sum256(body)
	if got := hex.EncodeToString(sum[:]); got != m.SHA256 {
		return nil, fmt.Errorf(texts.ArchifyArchiveChecksumFmt, got, m.SHA256)
	}
	return body, nil
}

func extractArchive(body []byte, root, destDir, minVersion string) error {
	zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
	if err != nil {
		return fmt.Errorf(texts.ArchifyOpenZipFmt, err)
	}
	skillsRoot := filepath.Join(root, filepath.FromSlash(model.OpenCodeSkillsDir))
	if err := os.MkdirAll(skillsRoot, dirMode); err != nil {
		return fmt.Errorf(texts.ArchifyPrepareSkillsDirFmt, err)
	}
	stage, err := os.MkdirTemp(skillsRoot, stagingDirPattern)
	if err != nil {
		return fmt.Errorf(texts.ArchifyCreateStagingDirFmt, err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	stageArchify := filepath.Join(stage, model.ArchifySkillID)
	if err := os.MkdirAll(stageArchify, dirMode); err != nil {
		return fmt.Errorf(texts.ArchifyPrepareStagedDirFmt, err)
	}
	for _, f := range zr.File {
		if err := extractZipEntry(f, stageArchify); err != nil {
			return err
		}
	}
	if _, found := installedVersionIn(stageArchify, minVersion); !found {
		return fmt.Errorf(texts.ArchifyArchiveNoPayloadFmt, minVersion)
	}
	// The receipt lands with the tree in the same rename, so a tree in place
	// always carries the proof that Takt wrote it.
	listing, err := treeListing(stageArchify)
	if err != nil {
		return fmt.Errorf(texts.ArchifyRecordReceiptFmt, err)
	}
	if err := os.WriteFile(filepath.Join(stageArchify, receiptFile), listing, regularFileMode); err != nil {
		return fmt.Errorf(texts.ArchifyRecordReceiptFmt, err)
	}
	if err := os.Rename(stageArchify, destDir); err != nil {
		return fmt.Errorf(texts.ArchifyInstallSkillFmt, err)
	}
	return nil
}

// extractZipEntry extracts one archive entry under stageArchify, refusing any
// entry whose path, type or target escapes the staged skill.
func extractZipEntry(f *zip.File, stageArchify string) error {
	target, err := zipEntryTarget(f, stageArchify)
	if err != nil || target == model.Empty {
		return err
	}
	if f.FileInfo().IsDir() {
		return os.MkdirAll(target, dirMode)
	}
	return writeZipFile(f, target)
}

// zipEntryTarget validates an entry's path and type and returns where it lands
// under stageArchify; an empty target means the entry is the archive root and
// has nothing to extract.
func zipEntryTarget(f *zip.File, stageArchify string) (string, error) {
	clean := path.Clean(f.Name)
	if strings.Contains(f.Name, model.Backslash) || path.IsAbs(clean) || clean == model.ParentDir || strings.HasPrefix(clean, parentPrefix) {
		return model.Empty, fmt.Errorf(texts.ArchifyArchiveUnsafePathFmt, f.Name)
	}
	if f.Mode()&os.ModeSymlink != 0 {
		return model.Empty, fmt.Errorf(texts.ArchifyArchiveSymlinkFmt, f.Name)
	}
	if clean == model.ArchifySkillID {
		return model.Empty, nil
	}
	if !strings.HasPrefix(clean, archiveRootEntry) {
		return model.Empty, fmt.Errorf(texts.ArchifyArchiveUnexpectedFmt, f.Name)
	}
	rel := strings.TrimPrefix(clean, archiveRootEntry)
	if rel == model.Empty || rel == model.CurrentDir {
		return model.Empty, nil
	}
	target := filepath.Join(stageArchify, filepath.FromSlash(rel))
	if !strings.HasPrefix(target, stageArchify+string(filepath.Separator)) {
		return model.Empty, fmt.Errorf(texts.ArchifyArchiveUnsafeTgtFmt, f.Name)
	}
	return target, nil
}

// writeZipFile writes a regular entry to target; executables and .mjs scripts
// keep the script mode, everything else the regular one.
func writeZipFile(f *zip.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), dirMode); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	mode := regularFileMode
	if f.Mode()&0o111 != 0 || strings.HasSuffix(target, scriptExt) {
		mode = scriptFileMode
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// installedVersionIn requires the entrypoint, descriptor and package.json to
// be real files at or above minVersion, so a symlinked or partial tree never
// counts as an install.
func installedVersionIn(skillDir, minVersion string) (string, bool) {
	for _, required := range []string{filepath.Join(skillDir, filepath.FromSlash(binaryRelPath)), filepath.Join(skillDir, catalog.SkillFileName), filepath.Join(skillDir, model.PackageJSONFile)} {
		info, err := os.Lstat(required)
		if err != nil || !info.Mode().IsRegular() {
			return model.Empty, false
		}
	}
	version, err := packageVersion(skillDir)
	if err != nil || !semver.AtLeast(version, minVersion) {
		return model.Empty, false
	}
	return version, true
}

// errUnlistable stops a listing at an entry no receipt can describe, so
// removablePaths refuses the tree instead of ignoring content it cannot
// account for.
var errUnlistable = errors.New(texts.ArchifyTreeEntryUnlistable)

// treeListing renders one "sha256 mode path" line per file and one "- mode
// path/" line per directory below dir, in lexical order, leaving out the root
// and the receipt. Directories are recorded so an added empty directory
// counts as a local change.
func treeListing(dir string) ([]byte, error) {
	var listing bytes.Buffer
	err := filepath.WalkDir(dir, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == model.CurrentDir || rel == receiptFile {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.IsDir() {
			fmt.Fprintf(&listing, receiptDirLineFmt, info.Mode().Perm(), rel)
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf(texts.ErrorQuotedFmt, errUnlistable, rel)
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(content)
		fmt.Fprintf(&listing, receiptFileLineFmt, hex.EncodeToString(sum[:]), info.Mode().Perm(), rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return listing.Bytes(), nil
}
