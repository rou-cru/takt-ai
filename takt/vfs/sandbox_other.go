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
)

func execConfined(_ context.Context, _ string, _ SandboxPolicy, _ io.Reader, _, _ io.Writer) (int, error) {
	return ShellNotAdmitted, fmt.Errorf("%w: unsupported operating system", ErrSandboxUnavailable)
}

func syncWorkspaceView(rootDir, stageDir string, excludes map[string]bool, scope []string, overlay map[string][]byte) error {
	return syncViewTree(rootDir, stageDir, excludes, scope, overlay, copyRegularFile)
}

func checkSandbox(_ string) SandboxHealth {
	return SandboxHealth{
		OK:      false,
		Backend: "unsupported",
		Detail:  "kernel confinement requires macOS Seatbelt or Linux Landlock",
		Remedy:  "Run Takt on macOS ARM64 or Linux kernel >= 5.13",
	}
}
