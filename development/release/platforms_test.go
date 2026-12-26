// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package release_test

import (
	"os"
	"regexp"
	"slices"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestInstallerPlatformsMatchGoReleaser(t *testing.T) {
	const installer = "../../install.sh"
	const release = "../../.goreleaser.yaml"
	script, err := os.ReadFile(installer)
	if err != nil {
		t.Fatal(err)
	}
	body := regexp.MustCompile(`(?s)detect_platform\(\) \{.*?\n\}`).Find(script)
	if body == nil {
		t.Fatalf("%s has no detect_platform()", installer)
	}
	content, err := os.ReadFile(release)
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Builds []struct {
			Goos   []string `yaml:"goos"`
			Goarch []string `yaml:"goarch"`
		} `yaml:"builds"`
	}
	if err := yaml.Load(content, &config); err != nil {
		t.Fatalf("%s: %v", release, err)
	}
	var goos, goarch []string
	for _, build := range config.Builds {
		goos = append(goos, build.Goos...)
		goarch = append(goarch, build.Goarch...)
	}
	for _, axis := range []struct {
		name      string
		pattern   string
		published []string
	}{{"goos", `\bOS="([^"]+)"`, goos}, {"goarch", `\bARCH="([^"]+)"`, goarch}} {
		var accepted []string
		for _, match := range regexp.MustCompile(axis.pattern).FindAllSubmatch(body, -1) {
			accepted = append(accepted, string(match[1]))
		}
		slices.Sort(accepted)
		slices.Sort(axis.published)
		if !slices.Equal(accepted, axis.published) {
			t.Errorf("%s publishes %s %v but detect_platform() in %s accepts %v; change one of them to match", release, axis.name, axis.published, installer, accepted)
		}
	}
}
