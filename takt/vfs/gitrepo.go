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
	"bytes"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
)

// Git binary, arguments and environment of the harness's own git runs.
const (
	gitFlagConfig       = "-c"
	gitEnvPrefix        = "GIT_"
	gitOptionalLocksOff = "GIT_OPTIONAL_LOCKS=0"
	gitAbsolutePaths    = "--path-format=absolute"
	gitCommonDirFlag    = "--git-common-dir"
	gitConfig           = "config"
	gitIncludes         = "--includes"
	gitShowScope        = "--show-scope"
	gitShowOrigin       = "--show-origin"
	gitNulTerminated    = "-z"
	gitList             = "--list"
	gitFileFlag         = "--file"
	gitStdinFile        = "-"
	gitCheckIgnore      = "check-ignore"
	gitNoIndex          = "--no-index"
	gitStdinFlag        = "--stdin"
	gitNoExcludesFile   = "core.excludesFile=/dev/null"
	gitInit             = "init"
	gitQuiet            = "-q"
	gitNoTemplate       = "--template="
	ignoreTempPattern   = "ignore-"
)

// Repository layout under the common git directory.
const (
	gitInfoDir     = "info"
	gitExcludeFile = "exclude"
	gitConfigFile  = "config"
)

// Git config scopes, origins and keys the credential scan reads.
const (
	gitScopeLocal        = "local"
	gitScopeWorktree     = "worktree"
	gitOriginFilePrefix  = "file:"
	gitKeySeparator      = "."
	gitSectionCredential = "credential"
	gitSectionCore       = "core"
	gitSectionHTTP       = "http"
	gitKeyHelper         = "helper"
	gitKeyAskpass        = "askpass"
	gitKeyExtraHeader    = "extraheader"
	gitKeyCookieFile     = "cookiefile"
	// urlUserMarker separates URL user information from the host.
	urlUserMarker = "@"
	schemeHTTP    = "http"
	schemeHTTPS   = "https"
)

// hostGit runs git for the harness itself, outside any confinement, against
// the repository at dir. Inherited GIT_* variables are dropped so a
// repository, index, or config chosen by the harness's own environment (for
// example GIT_DIR from a git hook) can never redirect these commands; extraEnv
// adds the variables a call needs.
func hostGit(dir string, stdin []byte, extraEnv []string, args ...string) ([]byte, error) {
	cmd := exec.Command(model.GitBinary, append([]string{model.GitFlagDir, dir}, args...)...)
	env := make([]string, 0, len(os.Environ())+len(extraEnv)+1)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, gitEnvPrefix) {
			env = append(env, kv)
		}
	}
	cmd.Env = append(append(env, gitOptionalLocksOff), extraEnv...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	return cmd.Output()
}

// gitCommonDir returns the repository's common git directory for the
// workspace root, or "" when root is not a git checkout.
func gitCommonDir(root string) string {
	gitPath := filepath.Join(root, gitDirName)
	info, err := os.Lstat(gitPath)
	if err != nil {
		return model.Empty
	}
	if info.IsDir() {
		return gitPath
	}
	out, err := hostGit(root, nil, nil, model.GitRevParse, gitAbsolutePaths, gitCommonDirFlag)
	if err != nil {
		return model.Empty
	}
	return strings.TrimSpace(string(out))
}

// repoCredentialConfigFiles returns the repository-scoped git config files
// (local, worktree, and the files they include) that carry transport
// credentials: a credential helper, an askpass program, an extra HTTP header
// or cookie file, or an http(s) URL with user information. Confined shells
// already run without the system and global layers (BuildSafeEnv); denying
// these files too leaves git in the shell without any way to authenticate to
// a remote, so publishing stays with the orchestrator (PR-HAR-10, PR-HAR-11).
// Git then fails closed in that shell instead of running with credentials.
// The scan reads the configuration with the same layers the shell sees; when
// it cannot be read, the repository config is withheld rather than trusted.
func repoCredentialConfigFiles(root string) []string {
	common := gitCommonDir(root)
	if common == model.Empty {
		return nil
	}
	out, err := hostGit(root, nil, shellGitConfigEnv, gitConfig, gitIncludes, gitShowScope, gitShowOrigin, gitNulTerminated, gitList)
	if err != nil {
		return []string{filepath.Join(common, gitConfigFile)}
	}
	seen := make(map[string]bool)
	var files []string
	fields := bytes.Split(out, []byte{0})
	for i := 0; i+2 < len(fields); i += 3 {
		scope, origin := string(fields[i]), string(fields[i+1])
		if scope != gitScopeLocal && scope != gitScopeWorktree {
			continue
		}
		file, ok := strings.CutPrefix(origin, gitOriginFilePrefix)
		if !ok || !configEntryCarriesCredentials(fields[i+2]) {
			continue
		}
		if !filepath.IsAbs(file) {
			file = filepath.Join(root, file)
		}
		if !seen[file] {
			seen[file] = true
			files = append(files, file)
		}
	}
	return files
}

// configCarriesCredentials reports whether content, read as git config,
// carries transport credentials. It judges the bytes a view would expose, so a
// captured copy stays protected after its physical file changes. The token
// check is a superset of what configEntryCarriesCredentials accepts (every
// credential key name, or the "@" of URL user information), so content
// without any of them needs no git run.
func configCarriesCredentials(content []byte) bool {
	lower := bytes.ToLower(content)
	if !slices.ContainsFunc([]string{gitKeyHelper, gitKeyAskpass, gitKeyExtraHeader, gitKeyCookieFile, urlUserMarker}, func(token string) bool {
		return bytes.Contains(lower, []byte(token))
	}) {
		return false
	}
	out, err := hostGit(model.Empty, content, shellGitConfigEnv, gitConfig, gitFileFlag, gitStdinFile, gitNulTerminated, gitList)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(bytes.Split(out, []byte{0}), configEntryCarriesCredentials)
}

// configEntryCarriesCredentials reports whether one "key\nvalue" entry of
// git config -z --list output carries transport credentials.
func configEntryCarriesCredentials(entry []byte) bool {
	key, value, _ := strings.Cut(string(entry), model.Newline)
	section, rest, _ := strings.Cut(key, gitKeySeparator)
	subsection, name := model.Empty, rest
	if i := strings.LastIndexByte(rest, '.'); i >= 0 {
		subsection, name = rest[:i], rest[i+1:]
	}
	switch {
	case section == gitSectionCredential && name == gitKeyHelper,
		section == gitSectionCore && name == gitKeyAskpass,
		section == gitSectionHTTP && (name == gitKeyExtraHeader || name == gitKeyCookieFile):
		return true
	}
	return urlCarriesCredentials(subsection) || urlCarriesCredentials(value)
}

func urlCarriesCredentials(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == schemeHTTP || u.Scheme == schemeHTTPS) && u.User != nil
}

// ignoreRules is the prepare-time snapshot of the repository's ignore inputs:
// each .gitignore the staged view projects, by slash path, and the
// repository's info/exclude. Harvest classifies a command's new paths against
// this snapshot, never against the live checkout, so a rule edited while the
// command ran cannot reclassify its output.
type ignoreRules struct {
	Files   map[string]string `json:"files,omitempty"`
	Exclude string            `json:"exclude,omitempty"`
}

func newIgnoreRules(root string) *ignoreRules {
	rules := &ignoreRules{Files: make(map[string]string)}
	if common := gitCommonDir(root); common != model.Empty {
		if data, err := os.ReadFile(filepath.Join(common, gitInfoDir, gitExcludeFile)); err == nil {
			rules.Exclude = string(data)
		}
	}
	return rules
}

// ignoreClassifier answers which paths the snapshot ignores. It materializes
// the snapshot once, on first use, as a private repository under parent.
type ignoreClassifier struct {
	rules  *ignoreRules
	parent string
	repo   string
	failed bool
}

// ignored reports the subset of rels the snapshot ignores; a rel ending in
// "/" is classified as a directory. A snapshot that
// cannot be evaluated ignores nothing, so unclassified output is reported as
// out of scope rather than dropped.
func (c *ignoreClassifier) ignored(rels []string) map[string]bool {
	ignored := make(map[string]bool)
	if c.rules == nil || (len(c.rules.Files) == 0 && c.rules.Exclude == model.Empty) || len(rels) == 0 || c.failed {
		return ignored
	}
	if c.repo == model.Empty {
		repo, err := c.rules.materialize(c.parent)
		if err != nil {
			c.failed = true
			return ignored
		}
		c.repo = repo
	}
	var stdin bytes.Buffer
	for _, rel := range rels {
		stdin.WriteString(rel)
		stdin.WriteByte(0)
	}
	out, err := hostGit(c.repo, stdin.Bytes(), shellGitConfigEnv, gitFlagConfig, gitNoExcludesFile, gitCheckIgnore, gitNoIndex, gitStdinFlag, gitNulTerminated)
	if err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
			return ignored
		}
	}
	for _, entry := range bytes.Split(out, []byte{0}) {
		if len(entry) > 0 {
			ignored[string(entry)] = true
		}
	}
	return ignored
}

func (c *ignoreClassifier) close() {
	if c.repo != model.Empty {
		_ = os.RemoveAll(c.repo)
	}
}

func (r *ignoreRules) materialize(parent string) (dir string, err error) {
	dir, err = os.MkdirTemp(parent, ignoreTempPattern)
	if err != nil {
		return model.Empty, err
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(dir)
		}
	}()
	if _, err = hostGit(dir, nil, shellGitConfigEnv, gitInit, gitQuiet, gitNoTemplate); err != nil {
		return model.Empty, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return model.Empty, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	if err = root.MkdirAll(filepath.Join(gitDirName, gitInfoDir), shellDirMode); err != nil {
		return model.Empty, err
	}
	if err = root.WriteFile(filepath.Join(gitDirName, gitInfoDir, gitExcludeFile), []byte(r.Exclude), shellFileMode); err != nil {
		return model.Empty, err
	}
	for rel, content := range r.Files {
		native := filepath.FromSlash(rel)
		if parentDir := filepath.Dir(native); parentDir != model.CurrentDir {
			if err = root.MkdirAll(parentDir, shellDirMode); err != nil {
				return model.Empty, err
			}
		}
		if err = root.WriteFile(native, []byte(content), shellFileMode); err != nil {
			return model.Empty, err
		}
	}
	return dir, nil
}
