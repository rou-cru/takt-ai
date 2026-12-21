// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rou-cru/takt-ai/takt/internal/opencodeapi"
)

func TestDelegationJobs(t *testing.T) {
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	const (
		list      = "GET /api/experimental/job?status=running"
		tree      = list + "&sessionID=child&descendants=true"
		interrupt = "POST /api/session/child/interrupt?resume=false"
		empty     = `{"data":[]}`
	)
	info := fmt.Sprintf(`{"version":"2.6.5","hostname":%q,"pid":42}`, host)
	routes := map[string]stubResponse{
		"GET /api/info": {stdout: info},
		list: {stdout: `{"data":[
   {"id":"child","kind":"subagent","sessionID":"caller","childSessionID":"child","status":"running"},
   {"id":"sibling","kind":"subagent","sessionID":"caller","childSessionID":"other","status":"running"},
   {"id":"own","kind":"shell","sessionID":"child","status":"running"},
   {"id":"foreign","kind":"shell","sessionID":"other","status":"running"}]}`},
		tree: {stdout: `{"data":[
   {"id":"own","kind":"shell","sessionID":"child","status":"running"},
   {"id":"nested","kind":"codemode","sessionID":"descendant","status":"running"}]}`},
		interrupt: {stdout: `{"interrupted":false}`},
	}
	for _, id := range []string{"child", "own", "nested"} {
		routes["POST /api/experimental/job/"+id+"/cancel?quiet=true"] = stubResponse{}
	}
	c, stub := stubClient(routes)
	check := func(stop, absent, want bool) {
		t.Helper()
		running, err := c.DelegationJobs(t.Context(), 42, "caller", "child", absent, stop)
		if err != nil || running != want {
			t.Fatalf("stop=%v absent=%v: running=%v err=%v", stop, absent, running, err)
		}
	}
	check(false, false, true)
	check(true, false, true)
	var posts []string
	for _, args := range stub.calls {
		if args[len(args)-2] == "POST" {
			posts = append(posts, args[len(args)-1])
		}
	}
	slices.Sort(posts)
	if !slices.Equal(posts, []string{"/api/experimental/job/child/cancel?quiet=true", "/api/experimental/job/nested/cancel?quiet=true", "/api/experimental/job/own/cancel?quiet=true", "/api/session/child/interrupt?resume=false"}) {
		t.Fatalf("native mutations: %v", posts)
	}
	// A successful interrupt or a completed subagent does not clear an idle
	// child's retained job. Only the later empty observation does.
	routes[list] = stubResponse{stdout: empty}
	check(false, false, true)
	routes[tree] = stubResponse{stdout: empty}
	check(false, false, false)

	// ServerInfo.hostname is optional in OpenCode v2.6.5; concurrent child
	// deletion (HTTP 404 on child-scoped endpoints) degrades cleanly to absent.
	routes["GET /api/info"] = stubResponse{stdout: `{"version":"2.6.5","pid":42}`}
	routes[tree] = stubResponse{stderr: "HTTP 404 Not Found\n", err: errors.New("exit status 1")}
	check(true, false, false)
	routes[tree] = stubResponse{stdout: empty}
	routes[interrupt] = stubResponse{stderr: "HTTP 404 Not Found\n", err: errors.New("exit status 1")}
	check(true, false, false)
	delete(routes, tree)
	check(false, true, false)

	for _, invalid := range []string{`{}`, `{"data":null}`, `{"data":[{"id":"x"}]}`} {
		routes[list] = stubResponse{stdout: invalid}
		if _, err := c.DelegationJobs(t.Context(), 42, "caller", "child", true, false); !errors.Is(err, opencodeapi.ErrInvalidResponse) {
			t.Errorf("invalid jobs %s: %v", invalid, err)
		}
	}
}

func TestDelegationJobsHonorsExplicitServerEnvAndRefusesAnotherServer(t *testing.T) {
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	var seenFirst []string
	explicit := opencodeapi.New(
		opencodeapi.WithEnv([]string{"TAKT_OPENCODE_URL=http://127.0.0.1:4096"}),
		opencodeapi.WithRunner(func(_ context.Context, args []string) ([]byte, []byte, error) {
			if seenFirst == nil {
				seenFirst = slices.Clone(args)
			}
			if args[len(args)-1] == "/api/info" {
				return fmt.Appendf(nil, `{"version":"2.6.5","pid":42}`), nil, nil
			}
			return []byte(`{"data":[]}`), nil, nil
		}),
	)
	if running, err := explicit.DelegationJobs(t.Context(), 42, "caller", "child", true, false); err != nil || running {
		t.Fatalf("explicit server DelegationJobs: running=%v err=%v", running, err)
	}
	if want := []string{"api", "--server", "http://127.0.0.1:4096", "GET", "/api/info"}; !reflect.DeepEqual(seenFirst, want) {
		t.Fatalf("explicit server args = %v, want %v", seenFirst, want)
	}

	for _, changeAt := range []int{1, 2} {
		reads := 0
		c := opencodeapi.New(opencodeapi.WithRunner(func(_ context.Context, args []string) ([]byte, []byte, error) {
			if args[len(args)-2] == "POST" {
				t.Fatalf("mutated another server: %v", args)
			}
			if args[len(args)-1] == "/api/info" {
				reads++
				pid := 42
				if reads >= changeAt {
					pid++
				}
				return fmt.Appendf(nil, `{"version":"2.6.5","pid":%d,"hostname":%q}`, pid, host), nil, nil
			}
			if strings.HasPrefix(args[len(args)-1], "/api/experimental/job?") {
				return []byte(`{"data":[]}`), nil, nil
			}
			t.Fatalf("unexpected call: %v", args)
			return nil, nil, nil
		}))
		if _, err := c.DelegationJobs(t.Context(), 42, "caller", "child", false, true); !errors.Is(err, opencodeapi.ErrUnavailable) {
			t.Fatalf("server change at %d: %v", changeAt, err)
		}
	}
}
