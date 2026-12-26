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

package model

// Shared text tokens: the empty value and the separators every package joins or splits text with.
const (
	// Empty is the empty string, the zero value callers compare against or return.
	Empty = ""
	// Slash separates slash-delimited segments: forward-slash paths, URLs, provider/model IDs.
	Slash = "/"
	// URLSchemeSeparator separates a URL's scheme from the rest of the URL.
	URLSchemeSeparator = "://"
	// CurrentDir names the current directory in a relative path.
	CurrentDir = "."
	// ParentDir names the parent directory in a relative path.
	ParentDir = ".."
	// Newline ends a line.
	Newline = "\n"
	// Space separates words.
	Space = " "
	// ListSeparator joins items of a human-readable list.
	ListSeparator = ", "
	// JSONIndent is the per-level indent of every JSON file Takt writes.
	JSONIndent = "  "
	// HomePrefix starts a home-relative path written for a shell or a harness to expand.
	HomePrefix = "~/"
)

// CLI flags shared by takt-ai commands.
const (
	// FlagWorkspace names the flag that selects the workspace a command acts on.
	FlagWorkspace = "workspace"
)

// Glob syntax shared by path and permission patterns.
const (
	// GlobAny matches any run of characters.
	GlobAny = "*"
	// GlobDescendants suffixes a path glob to cover the whole tree below it.
	GlobDescendants = "/**"
)

// File formats: extensions, well-known file names and literal values.
const (
	// JSONNull is the JSON null literal.
	JSONNull = "null"
	// MarkdownExt is the Markdown file extension.
	MarkdownExt = ".md"
	// JSONExt is the JSON file extension.
	JSONExt = ".json"
	// PackageJSONFile is the Node.js package manifest file name.
	PackageJSONFile = "package.json"
)

// External executables, looked up on PATH.
const (
	// NodeBinary is the Node.js runtime's executable name.
	NodeBinary = "node"
)
