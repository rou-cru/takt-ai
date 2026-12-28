// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.

package setup

// OpenCode config keys and directory names setup reads in deployed artifacts.
const (
	// openCodeAgentsKey is the opencode.json object holding one entry per agent.
	openCodeAgentsKey = "agents"
	// openCodeModelKey is an agent entry's model assignment field.
	openCodeModelKey = "model"
	// openCodeAgentsDir is the directory name OpenCode loads agent files from.
	openCodeAgentsDir = "agents"
)

// JSON Pointer (RFC 6901) escape tokens of a conflicting field path.
const (
	jsonPointerEscapedSlash = "~1"
	jsonPointerEscapedTilde = "~0"
	jsonPointerTilde        = "~"
)

// Catalog prefixes that pick how an artifact is deployed.
const (
	catalogSkillsPath = "skills/"
)

// Names of the copies, staging files and directories setup creates beside managed files.
const (
	// copySuffixSeparator joins a set-aside or backup path to its disambiguating suffix.
	copySuffixSeparator = "."
	// copyStampLayout timestamps set-aside copies and retention directories.
	copyStampLayout = "20060102T150405Z"
	// retentionCollisionFmt numbers a retention directory whose stamped name is taken.
	retentionCollisionFmt = "%s-%d"
	// stageFilePattern names the temporary files staged before a rename into place.
	stageFilePattern = ".takt-setup-*"
)

// operationStartedLayout renders when an interrupted operation started.
const operationStartedLayout = "2006-01-02 15:04"
