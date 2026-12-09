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

//go:build !darwin && !linux

package vfs

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"time"
)

func execConfined(_ context.Context, _ string, _ SandboxPolicy, _ io.Reader, _, _ io.Writer) (int, error) {
	return ShellNotAdmitted, fmt.Errorf("%w: unsupported operating system", ErrSandboxUnavailable)
}

func syncWorkspaceView(rootDir, stageDir, baseDir string, excludes map[string]bool, scope []string, overlay map[string][]byte) (viewBaseline, error) {
	return syncViewTree(rootDir, stageDir, baseDir, excludes, scope, overlay, func(src, dst, _ string, mode fs.FileMode, modTime time.Time) (uint32, bool, error) {
		crc, err := copyRegularFile(src, dst, mode, modTime)
		return crc, err == nil, err
	})
}

func statInoCtime(info fs.FileInfo) (uint64, int64) {
	return 0, info.ModTime().UnixNano()
}

func checkSandbox(_ string) SandboxHealth {
	return SandboxHealth{
		OK:      false,
		Backend: "unsupported",
		Detail:  "kernel confinement requires macOS Seatbelt or Linux Landlock",
		Remedy:  "Run Takt on macOS ARM64 or Linux kernel >= 6.2 with Landlock ABI >= 3",
	}
}
