// Copyright (C) 2025 Takt AI Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package opencodeapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// The plugin runs inside OpenCode. The CLI discovers its server afresh on
// each invocation; never use another service's empty list as proof of idle.
func (c *Client) sameServer(ctx context.Context, pid int) error {
	info, err := c.Info(ctx)
	if err != nil {
		return err
	}
	if pid <= 1 || info.PID != pid {
		return fmt.Errorf(texts.OpenCodeAPIServerIdentityFmt, ErrUnavailable, pid, info.PID)
	}
	if info.Hostname != model.Empty {
		if host, herr := os.Hostname(); herr != nil || host == model.Empty || info.Hostname != host {
			return fmt.Errorf(texts.OpenCodeAPIServerHostFmt, ErrUnavailable, info.Hostname)
		}
	}
	return nil
}

// Native job wire values: the running status and the subagent kind, whose
// job also names the child session.
const (
	jobStatusRunning = "running"
	jobKindSubagent  = "subagent"
)

// Job routes and the query parts that scope, cancel, and interrupt them.
const (
	routeRunningJobs     = "/api/experimental/job?status=running"
	queryJobSession      = "&sessionID="
	queryJobDescendants  = "&descendants=true"
	routeJobPrefix       = "/api/experimental/job/"
	routeJobCancelSuffix = "/cancel?quiet=true"
	routeSessionPrefix   = "/api/session/"
	routeInterruptSuffix = "/interrupt?resume=false"
)

// Markers in an unavailable-call error that mean the session no longer exists.
const (
	sessionNotFoundStatus = "HTTP 404"
	sessionNotFoundName   = "SessionNotFoundError"
)

type nativeJob struct {
	ID             string
	Kind           string
	SessionID      string
	ChildSessionID string
	Status         string
}

func validRunningJob(j nativeJob) bool {
	return j.Status == jobStatusRunning && j.SessionID != model.Empty && j.ID != model.Empty && j.Kind != model.Empty && (j.Kind != jobKindSubagent || j.ChildSessionID != model.Empty)
}

func (c *Client) runningJobs(ctx context.Context, query string) ([]nativeJob, error) {
	raw, err := c.do(ctx, http.MethodGet, routeRunningJobs+query)
	if err != nil {
		return nil, err
	}
	var jobs envelope[[]nativeJob]
	if err := decodeJSON(raw, &jobs); err != nil {
		return nil, err
	}
	if jobs.Data == nil {
		return nil, fmt.Errorf(texts.OpenCodeAPIMissingJobListFmt, ErrInvalidResponse)
	}
	for _, j := range jobs.Data {
		if !validRunningJob(j) {
			return nil, fmt.Errorf(texts.OpenCodeAPIIncompleteJobFmt, ErrInvalidResponse)
		}
	}
	return jobs.Data, nil
}

func isSessionNotFound(err error) bool {
	return errors.Is(err, ErrUnavailable) && (strings.Contains(err.Error(), sessionNotFoundStatus) || strings.Contains(err.Error(), sessionNotFoundName))
}

func matchesDirectJob(j nativeJob, caller, child string) bool {
	return j.SessionID == child || (j.Kind == jobKindSubagent && j.SessionID == caller && j.ChildSessionID == child)
}

func (c *Client) collectDelegationJobs(ctx context.Context, caller, child string, absent bool) (map[string]bool, bool, error) {
	jobs, err := c.runningJobs(ctx, model.Empty)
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
	tree, err := c.runningJobs(ctx, queryJobSession+url.QueryEscape(child)+queryJobDescendants)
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
		if _, err := c.do(ctx, http.MethodPost, routeJobPrefix+url.PathEscape(id)+routeJobCancelSuffix); err != nil {
			return err
		}
	}
	if absent {
		return nil
	}
	if err := c.sameServer(ctx, pid); err != nil {
		return err
	}
	_, err := c.do(ctx, http.MethodPost, routeSessionPrefix+url.PathEscape(child)+routeInterruptSuffix)
	if isSessionNotFound(err) {
		return nil
	}
	return err
}

// DelegationJobs checks both halves of native execution: the caller owns
// the subagent job, but the child tree owns jobs that can outlive it. A
// stop only requests cancellation; a later observation must prove quiescence.
func (c *Client) DelegationJobs(ctx context.Context, pid int, caller, child string, absent, stop bool) (bool, error) {
	if child == model.Empty || caller == model.Empty || child == caller {
		return false, fmt.Errorf(texts.OpenCodeAPIDelegationPairFmt, ErrInvalidResponse)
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
