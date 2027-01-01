// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package opencodeapi is Takt's single adapter to the experimental OpenCode v2
// HTTP API, so model listing, setup verification and configuration reload move
// in one place when that API changes. It shells out to the installed "opencode"
// binary to reuse OpenCode's own server discovery, authentication and startup.
//
// Errors are typed so consumers fail visibly and differently (PR-ART-2: never
// mutate on a broken foundation): a missing binary, an unavailable API, a
// version too old to proceed, and a response that no longer matches the
// documented shape.
package opencodeapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// runner executes the opencode binary and returns its output streams. Only
// export_test.go injects another one, so tests can stub the CLI without
// shipping a fake binary.
type runner func(ctx context.Context, args []string) (stdout []byte, stderr []byte, err error)

// Typed failures of the adapter. Consumers branch on these with errors.Is;
// the wrapped causes only matter for humans reading the message.
var (
	// ErrBinaryMissing means no opencode binary could be located.
	ErrBinaryMissing = errors.New(texts.OpenCodeAPIBinaryMissing)

	// ErrUnavailable means the binary exists but the OpenCode API did not
	// answer as expected: server down, unreachable, call failed or timed out.
	ErrUnavailable = errors.New(texts.OpenCodeAPIUnavailable)

	// ErrVersion means the server answered but its version predates
	// MinimumVersion. Consumers must abort before mutating.
	ErrVersion = errors.New(texts.OpenCodeAPIVersionTooOld)

	// ErrInvalidResponse means the API answered but the body could not be
	// interpreted as the documented V2 shape. This signals drift between
	// OpenCode and this adapter, not a broken installation.
	ErrInvalidResponse = errors.New(texts.OpenCodeAPIInvalidResponse)
)

// DefaultTimeout bounds every single CLI call, mirroring the 10s budget used
// for "opencode models" in takt/agents/opencode.
const DefaultTimeout = 10 * time.Second

// OpenCode CLI tokens: its api subcommand and server flag, and the service
// restart command.
const (
	apiCommand     = "api"
	serverFlag     = "--server"
	serviceCommand = "service"
	restartCommand = "restart"
	restartLabel   = serviceCommand + model.Space + restartCommand
)

// stdoutCapturePattern names the temp file a CLI call's stdout is captured in.
const stdoutCapturePattern = "takt-opencode-api-*"

// opencodeArgumentCapacity reserves the usual method/path argument slots, so
// building a call does not reallocate for its flags and method/path pair.
const opencodeArgumentCapacity = 8

const otelEnvPrefix = "OTEL_"

// commandEnv strips ambient OTEL_* settings before appending explicit overrides:
// short-lived opencode api calls must not wait on a slow or misconfigured
// collector and exhaust the delegation reconciliation deadline.
func commandEnv(base, overrides []string) []string {
	filtered := make([]string, 0, len(base)+len(overrides))
	for _, entry := range base {
		if strings.HasPrefix(entry, otelEnvPrefix) {
			continue
		}
		filtered = append(filtered, entry)
	}
	return append(filtered, overrides...)
}

// Client is the entry point of the adapter. It is safe to create once and
// share: it holds no mutable state, only configuration.
type Client struct {
	run     runner
	timeout time.Duration
	env     []string
	dir     string
}

// Option customises a Client at construction time, so applying options only
// while building keeps the client immutable and safe to share.
type Option func(*Client)

// WithEnv adds environment overrides to every CLI call. The adapter keeps the
// caller's environment and replaces only variables named here.
func WithEnv(env []string) Option {
	return func(c *Client) { c.env = append([]string(nil), env...) }
}

// WithDir runs the CLI from dir so workspace-local OpenCode locations are
// discovered alongside the environment overrides.
func WithDir(dir string) Option {
	return func(c *Client) { c.dir = dir }
}

// New builds a Client that delegates to the "opencode" binary in PATH with
// the default per-call timeout.
func New(options ...Option) *Client {
	c := &Client{
		timeout: DefaultTimeout,
	}
	for _, option := range options {
		option(c)
	}
	if c.run == nil {
		c.run = execRunner(model.OpenCodeBinary, c.env, c.dir)
	}
	return c
}

// execRunner runs the real binary. It performs the PATH lookup itself so the
// not-found case surfaces as exec.ErrNotFound and gets mapped to
// ErrBinaryMissing like any other lookup failure.
func execRunner(binary string, env []string, dir string) runner {
	return func(ctx context.Context, args []string) ([]byte, []byte, error) {
		if _, err := exec.LookPath(binary); err != nil {
			return nil, nil, fmt.Errorf(texts.OpenCodeAPILookupFmt, binary, err)
		}
		// stdout goes to a file, not a pipe: opencode exits before draining a
		// pipe, truncating large bodies at a 64 KiB boundary (GET /api/skill
		// returns ~1 MiB), which surfaced as "unexpected end of JSON input".
		stdout, err := os.CreateTemp(model.Empty, stdoutCapturePattern)
		if err != nil {
			return nil, nil, fmt.Errorf(texts.OpenCodeAPICreateCaptureFmt, err)
		}
		defer func() {
			_ = stdout.Close()
			_ = os.Remove(stdout.Name())
		}()
		cmd := exec.CommandContext(ctx, binary, args...)
		cmd.Env = commandEnv(os.Environ(), env)
		cmd.Dir = dir
		var stderr bytes.Buffer
		cmd.Stdout = stdout
		cmd.Stderr = &stderr
		runErr := cmd.Run()
		body, err := os.ReadFile(stdout.Name())
		if err != nil {
			return nil, stderr.Bytes(), fmt.Errorf(texts.OpenCodeAPIReadCaptureFmt, err)
		}
		return body, stderr.Bytes(), runErr
	}
}

// serverURLEnv points opencode api at an explicit local server (such as the
// container entrypoint's opencode serve instance) instead of autostarting a
// separate background service.
const serverURLEnv = "TAKT_OPENCODE_URL"

func (c *Client) serverURL() string {
	prefix := serverURLEnv + model.EnvAssign
	for i := len(c.env) - 1; i >= 0; i-- {
		if strings.HasPrefix(c.env[i], prefix) {
			return strings.TrimSpace(strings.TrimPrefix(c.env[i], prefix))
		}
	}
	return strings.TrimSpace(os.Getenv(serverURLEnv))
}

// do executes one "opencode api" invocation and returns its raw body. A
// non-zero exit or timeout means no answer and collapses into ErrUnavailable;
// a missing binary stays distinct because it describes a different
// installation state.
func (c *Client) do(ctx context.Context, method, path string) ([]byte, error) {
	// Flag order mirrors the CLI's own help: connection flags, then the
	// "METHOD path" pair. The CLI accepts raw "METHOD /path" input,
	// so no OpenAPI operation lookup is involved.
	args := make([]string, 0, opencodeArgumentCapacity)
	args = append(args, apiCommand)
	if server := c.serverURL(); server != model.Empty {
		args = append(args, serverFlag, server)
	}
	args = append(args, method, path)
	return c.invoke(ctx, method+model.Space+path, args)
}

// invoke runs one opencode CLI command under the per-call timeout, mapping
// its failures onto the adapter's typed errors; every call passes through
// here, so a new endpoint cannot bypass the timeout or the typed failures.
func (c *Client) invoke(ctx context.Context, label string, args []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	stdout, stderr, err := c.run(ctx, args)
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf(texts.ErrorWrapFmt, ErrBinaryMissing, err)
		}
		stderrText := redactSensitiveText(string(stderr))
		if stderrText == model.Empty {
			stderrText = redactSensitiveText(err.Error())
		}
		return nil, fmt.Errorf(texts.OpenCodeAPICallFailedFmt, ErrUnavailable, label, stderrText)
	}
	return stdout, nil
}
