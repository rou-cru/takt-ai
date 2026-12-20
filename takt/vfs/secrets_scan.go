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

package vfs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/zricethezav/gitleaks/v8/detect"
	"golang.org/x/sys/unix"

	"github.com/rou-cru/takt-ai/takt/internal/filemerge"
)

const (
	// scannedSecretsFile stores the workspace-relative slash paths detected by
	// the startup secret scan inside the workspace private state directory.
	scannedSecretsFile = "secrets.json"
	// scannedSecretsVersion identifies the on-disk schema of scannedSecretsFile.
	scannedSecretsVersion = 1
	// maxSecretScanBytes bounds the size of any single file scanned at startup.
	maxSecretScanBytes int64 = 1 << 20
)

type scannedSecretsStore struct {
	Version int      `json:"version"`
	Paths   []string `json:"paths"`
}

// defaultSecretDetector compiles the default Gitleaks ruleset once per process.
// NewDetectorDefaultConfig mutates global viper state, so OnceValues keeps
// initialization goroutine-safe across concurrent scans.
var defaultSecretDetector = sync.OnceValues(detect.NewDetectorDefaultConfig)

// ScanWorkspaceSecrets scans preexisting regular files in rootDir using
// Gitleaks's default ruleset and atomically persists the sorted workspace-
// relative slash paths in stateDir as the single owner store. Files created
// after this startup scan are never added to the store.
func ScanWorkspaceSecrets(rootDir, stateDir string) ([]string, error) {
	canonRoot, err := canonicalWorkspaceDir(rootDir)
	if err != nil {
		return nil, err
	}
	resolvedStateDir, err := resolveStateDir(stateDir, canonRoot)
	if err != nil {
		return nil, err
	}
	detector, err := defaultSecretDetector()
	if err != nil {
		return nil, fmt.Errorf("vfs: initialize secret detector: %w", err)
	}

	type scanCandidate struct {
		abs string
		rel string
	}
	var candidates []scanCandidate
	walkErr := filepath.WalkDir(canonRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if p == canonRoot {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || heavyIgnoredDirs[name] || privateStateName(name) {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || info.Size() <= 0 || info.Size() > maxSecretScanBytes {
			return nil
		}
		relPath, relErr := filepath.Rel(canonRoot, p)
		if relErr != nil {
			return nil
		}
		candidates = append(candidates, scanCandidate{
			abs: p,
			rel: filepath.ToSlash(relPath),
		})
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("vfs: walk workspace for secrets: %w", walkErr)
	}

	detected := make([]string, 0)
	if len(candidates) > 0 {
		workers := max(1, runtime.GOMAXPROCS(0))
		if workers > len(candidates) {
			workers = len(candidates)
		}
		jobs := make(chan scanCandidate, workers*2)
		var mu sync.Mutex
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for cand := range jobs {
					data, ok := readRegularBounded(cand.abs, maxSecretScanBytes)
					if !ok || len(data) == 0 {
						continue
					}
					if len(detector.DetectBytes(data)) > 0 {
						mu.Lock()
						detected = append(detected, cand.rel)
						mu.Unlock()
					}
				}
			}()
		}
		for _, cand := range candidates {
			jobs <- cand
		}
		close(jobs)
		wg.Wait()
	}

	slices.Sort(detected)
	detected = slices.Compact(detected)

	payload, err := json.Marshal(scannedSecretsStore{
		Version: scannedSecretsVersion,
		Paths:   detected,
	})
	if err != nil {
		return nil, fmt.Errorf("vfs: encode scanned secrets: %w", err)
	}
	payload = append(payload, '\n')
	storePath := filepath.Join(resolvedStateDir, scannedSecretsFile)
	if _, err := filemerge.WriteFileAtomic(storePath, payload, stateFileMode); err != nil {
		return nil, fmt.Errorf("vfs: persist scanned secrets: %w", err)
	}
	return detected, nil
}

func canonicalWorkspaceDir(rootDir string) (string, error) {
	abs, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("vfs: resolve workspace root: %w", err)
	}
	canon, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("vfs: workspace root does not exist: %w", err)
	}
	info, err := os.Stat(canon)
	if err != nil {
		return "", fmt.Errorf("vfs: stat workspace root: %w", err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%w: workspace root %q is not a directory", ErrInvalidPath, rootDir)
	}
	return canon, nil
}

func readRegularBounded(abs string, limit int64) ([]byte, bool) {
	file, err := os.OpenFile(abs, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer func() { _ = file.Close() }()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false
	}
	return data, true
}

func loadScannedSecrets(stateDir string) (map[string]bool, error) {
	out := make(map[string]bool)
	if stateDir == "" {
		return out, nil
	}
	storePath := filepath.Join(stateDir, scannedSecretsFile)
	data, err := filemerge.ReadRegularFile(storePath)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, fmt.Errorf("vfs: read scanned secrets store: %w", err)
	}
	var store scannedSecretsStore
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("vfs: parse scanned secrets store: %w", err)
	}
	if store.Version != scannedSecretsVersion {
		return nil, fmt.Errorf("vfs: unsupported scanned secrets store version %d", store.Version)
	}
	for _, raw := range store.Paths {
		cleaned := path.Clean(filepath.ToSlash(raw))
		if cleaned == "" || cleaned == "." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
			continue
		}
		out[strings.ToLower(cleaned)] = true
	}
	return out, nil
}
