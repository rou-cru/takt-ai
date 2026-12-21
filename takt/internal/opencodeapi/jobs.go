// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// The plugin runs inside OpenCode. The CLI discovers its server afresh on
// each invocation; never use another service's empty list as proof of idle.
func (c *Client) sameServer(ctx context.Context, pid int) error {
	info, err := c.Info(ctx)
	if err != nil {
		return err
	}
	if pid <= 1 || info.PID != pid {
		return fmt.Errorf("%w: cannot confirm OpenCode server identity (plugin pid %d, API pid %d)", ErrUnavailable, pid, info.PID)
	}
	if info.Hostname != "" {
		if host, herr := os.Hostname(); herr != nil || host == "" || info.Hostname != host {
			return fmt.Errorf("%w: cannot confirm OpenCode server host %q", ErrUnavailable, info.Hostname)
		}
	}
	return nil
}

type nativeJob struct {
	ID             string
	Kind           string
	SessionID      string
	ChildSessionID string
	Status         string
}

func validRunningJob(j nativeJob) bool {
	return j.Status == "running" && j.SessionID != "" && j.ID != "" && j.Kind != "" && (j.Kind != "subagent" || j.ChildSessionID != "")
}

func (c *Client) runningJobs(ctx context.Context, query string) ([]nativeJob, error) {
	raw, err := c.do(ctx, "GET", "/api/experimental/job?status=running"+query, nil)
	if err != nil {
		return nil, err
	}
	var jobs envelope[[]nativeJob]
	if err := decodeJSON(raw, &jobs); err != nil {
		return nil, err
	}
	if jobs.Data == nil {
		return nil, fmt.Errorf("%w: missing OpenCode job list", ErrInvalidResponse)
	}
	for _, j := range jobs.Data {
		if !validRunningJob(j) {
			return nil, fmt.Errorf("%w: incomplete OpenCode running job", ErrInvalidResponse)
		}
	}
	return jobs.Data, nil
}

func isSessionNotFound(err error) bool {
	return errors.Is(err, ErrUnavailable) && (strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "SessionNotFoundError"))
}

func matchesDirectJob(j nativeJob, caller, child string) bool {
	return j.SessionID == child || (j.Kind == "subagent" && j.SessionID == caller && j.ChildSessionID == child)
}

func (c *Client) collectDelegationJobs(ctx context.Context, caller, child string, absent bool) (map[string]bool, bool, error) {
	jobs, err := c.runningJobs(ctx, "")
	if err != nil {
		return nil, false, err
	}
	ids := map[string]bool{}
	for _, j := range jobs {
		if matchesDirectJob(j, caller, child) {
			ids[j.ID] = true
		}
	}
	if absent {
		// Specialists have subagent denied in projected permissions, so every
		// job a deleted child could have started is owned directly by child or caller.
		return ids, true, nil
	}
	// OpenCode cannot traverse a deleted session; a 404 here means child vanished
	// after the plugin checked it, while its direct jobs stay visible above.
	tree, err := c.runningJobs(ctx, "&sessionID="+url.QueryEscape(child)+"&descendants=true")
	if isSessionNotFound(err) {
		return ids, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	for _, j := range tree {
		ids[j.ID] = true
	}
	return ids, false, nil
}

func (c *Client) stopDelegationJobs(ctx context.Context, pid int, child string, ids map[string]bool, absent bool) error {
	for id := range ids {
		if err := c.sameServer(ctx, pid); err != nil {
			return err
		}
		if _, err := c.do(ctx, "POST", "/api/experimental/job/"+url.PathEscape(id)+"/cancel?quiet=true", nil); err != nil {
			return err
		}
	}
	if absent {
		return nil
	}
	if err := c.sameServer(ctx, pid); err != nil {
		return err
	}
	_, err := c.do(ctx, "POST", "/api/session/"+url.PathEscape(child)+"/interrupt?resume=false", nil)
	if isSessionNotFound(err) {
		return nil
	}
	return err
}

// DelegationJobs checks both halves of native execution: the caller owns
// the subagent job, but the child tree owns jobs that can outlive it. A
// stop only requests cancellation; a later observation must prove quiescence.
func (c *Client) DelegationJobs(ctx context.Context, pid int, caller, child string, absent, stop bool) (bool, error) {
	if child == "" || caller == "" || child == caller {
		return false, fmt.Errorf("%w: missing distinct delegation sessions", ErrInvalidResponse)
	}
	if err := c.sameServer(ctx, pid); err != nil {
		return false, err
	}
	ids, childAbsent, err := c.collectDelegationJobs(ctx, caller, child, absent)
	if err != nil {
		return false, err
	}
	if stop {
		if err := c.stopDelegationJobs(ctx, pid, child, ids, childAbsent); err != nil {
			return false, err
		}
	}
	return len(ids) > 0, c.sameServer(ctx, pid)
}
