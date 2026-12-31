// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
)

// fakeOpenCode puts an "opencode" shell script first on PATH.
func fakeOpenCode(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// version runs Info against the fake binary; its script reports its findings
// as the version.
func version(t *testing.T, client *opencodeapi.Client) string {
	t.Helper()
	info, err := client.Info(context.Background())
	if err != nil {
		t.Fatalf("Info() error = %v", err)
	}
	return info.Version
}

func TestWithEnvCopiesOverridesAndWithDirSetsWorkingDirectory(t *testing.T) {
	dir := t.TempDir()
	physicalDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENCODE_TEST_VALUE", "ambient")
	env := []string{"OPENCODE_TEST_VALUE=first"}
	client := opencodeapi.New(opencodeapi.WithEnv(env), opencodeapi.WithDir(dir))
	env[0] = "OPENCODE_TEST_VALUE=changed"

	fakeOpenCode(t, `printf '{"version":"%s|%s"}' "$PWD" "$OPENCODE_TEST_VALUE"`+"\n")
	got := version(t, client)
	if want := physicalDir + "|first"; got != want {
		t.Fatalf("opencode saw %q, want the working directory and the copied override %q", got, want)
	}
}

// opencode truncates bodies written to a pipe, so the runner must hand it a
// regular file as stdout.
func TestExecRunnerGivesStdoutAsRegularFile(t *testing.T) {
	fakeOpenCode(t, `if [ -p /dev/stdout ]; then v=pipe; else v=file; fi
printf '{"version":"%s"}' "$v"
`)
	got := version(t, opencodeapi.New())
	if got != "file" {
		t.Fatalf("opencode stdout is a %q, want a regular file", got)
	}
}

func TestMissingOpenCodeOnPathMapsToErrBinaryMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := opencodeapi.New().Info(context.Background())
	if !errors.Is(err, opencodeapi.ErrBinaryMissing) {
		t.Fatalf("Info() error = %v, want ErrBinaryMissing", err)
	}
	if !strings.Contains(err.Error(), `looking up "opencode"`) {
		t.Fatalf("lookup error = %v", err)
	}
}

func TestExecRunnerStripsAmbientOTELAndPreservesExplicitOverrides(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4317")
	t.Setenv("OTEL_EXPORTER_OTLP_PROTOCOL", "grpc")
	t.Setenv("OTEL_SERVICE_NAME", "ambient-service")
	t.Setenv("KEEP_AMBIENT", "yes")

	fakeOpenCode(t, `printf '{"version":"%s|%s|%s|%s"}' "${OTEL_EXPORTER_OTLP_ENDPOINT-<unset>}" "${OTEL_EXPORTER_OTLP_PROTOCOL-<unset>}" "${OTEL_SERVICE_NAME-<unset>}" "$KEEP_AMBIENT"`+"\n")
	client := opencodeapi.New(opencodeapi.WithEnv([]string{"OTEL_EXPORTER_OTLP_PROTOCOL=http/protobuf"}))
	got := version(t, client)
	if want := "<unset>|http/protobuf|<unset>|yes"; got != want {
		t.Fatalf("opencode saw %q, want %q", got, want)
	}
}
