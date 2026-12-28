// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi_test

import (
	"encoding/json"
	"os"
	"regexp"
	"testing"
)

func TestImageOpenCodeVersionMatchesPluginSDK(t *testing.T) {
	const script = "../../../deploy/images/install-opencode.sh"
	const manifest = "../../agents/opencode/assets/package.json"
	source, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`(?m)^OPENCODE_VERSION=(.+)$`).FindSubmatch(source)
	if match == nil {
		t.Fatalf("%s sets no OPENCODE_VERSION", script)
	}
	content, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(content, &pkg); err != nil {
		t.Fatalf("%s: %v", manifest, err)
	}
	for _, name := range []string{"@opencode/client", "@opencode/plugin", "@opencode/theme"} {
		if got, want := pkg.DevDependencies[name], string(match[1]); got != want {
			t.Errorf("%s pins %s %q but %s installs OpenCode %q; change one of them to match", manifest, name, got, script, want)
		}
	}
}
