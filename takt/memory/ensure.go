package memory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/rou-cru/takt-ai/takt/internal/flock"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

const (
	// ProbeTimeout bounds one status query so a stuck owner cannot stall a caller; every caller of Probe
	// uses it.
	ProbeTimeout = 2 * time.Second
	// stopPoll is how long one wait for a stopping owner's lock lasts before the wait is retried.
	stopPoll = time.Second
	// stopWait exceeds the owner's shutdown wait, so an owner finishing in-flight requests is not misreported as stuck.
	stopWait = shutdownWait + 5*time.Second
	// launchWait bounds how long a launched owner may take to answer, covering the semantic model load.
	launchWait = 15 * time.Second
	// launchPoll is the interval between status queries while a launched owner starts.
	launchPoll = 50 * time.Millisecond
	// memoryDirMode keeps the memory directory private to the local user.
	memoryDirMode = 0o700
)

// UnavailableError reports that no usable memory service could be reached or started (PR-MSV-2). It
// is never an empty or newly created store.
type UnavailableError struct {
	Reason string
}

func (e *UnavailableError) Error() string {
	return texts.MemoryUnavailablePrefix + e.Reason
}

func unavailable(format string, args ...any) *UnavailableError {
	return &UnavailableError{Reason: fmt.Sprintf(format, args...)}
}

// Ensure makes the owner of dir available and returns its status (PR-MSV-35): a
// running owner is reused, never replaced. It never creates the directory or the store: a service that
// is up without a store is returned with its state and reason, for the caller to report. Every failure
// is an *UnavailableError.
func Ensure(ctx context.Context, dir string) (StatusOutput, error) {
	if _, err := os.Stat(dir); err != nil {
		return StatusOutput{}, &UnavailableError{Reason: fmt.Sprintf(texts.MemoryEnsureDirUnavailableFmt, err)}
	}
	if _, err := SocketPath(dir); err != nil {
		return StatusOutput{}, &UnavailableError{Reason: err.Error()}
	}
	owner, err := probeWithin(ctx, dir)
	switch {
	case err == nil:
		return owner, nil
	case errors.Is(err, ErrUnreachable):
		return launch(ctx, dir)
	}
	return StatusOutput{}, &UnavailableError{Reason: err.Error()}
}

func probeWithin(ctx context.Context, dir string) (StatusOutput, error) {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	return Probe(ctx, dir)
}

// Health is the outcome of probing the service of a directory, the one mapping from a probe to a state
// that doctor and verification report from.
type Health int

const (
	// HealthUnreachable means nothing answers on the socket.
	HealthUnreachable Health = iota
	// HealthMalformed means something answered that is not a valid memory service.
	HealthMalformed
	// HealthNotReady means the service reports any other state than ready, no store among them.
	HealthNotReady
	// HealthUncovered means the service is ready but some entries have no semantic vector
	// or its last embedding run failed.
	HealthUncovered
	// HealthReady means the service is ready, with every entry covered.
	HealthReady
)

// Assess probes the owner of dir without starting it (PR-MSV-33) and classifies the answer. The status is
// valid unless the health is HealthUnreachable or HealthMalformed; for HealthMalformed, err says why.
func Assess(ctx context.Context, dir string) (StatusOutput, Health, error) {
	status, err := probeWithin(ctx, dir)
	switch {
	case errors.Is(err, ErrUnreachable):
		return status, HealthUnreachable, err
	case err != nil:
		return status, HealthMalformed, err
	case status.State != StateReady:
		return status, HealthNotReady, nil
	case status.Covered < status.Total, status.EmbeddingError != model.Empty:
		return status, HealthUncovered, nil
	}
	return status, HealthReady, nil
}

// StopOwner asks the owner of dir to stop through its own socket and waits,
// bounded, for the lock to be released; an owner already gone is not a failure.
// No PID is ever signaled, because only the lock holder binds the socket, so
// the request never reaches a process that reused a stale PID. A lock that
// cannot be checked, or an owner that never answers, is reported and left
// alone.
func StopOwner(ctx context.Context, dir string) (err error) {
	lockPath := filepath.Join(dir, LockFile)
	lock, err := os.OpenFile(lockPath, os.O_RDWR, ownerFileMode)
	if err != nil {
		return unavailable(texts.MemoryOpenLockFmt, lockPath, err)
	}
	defer func() { err = errors.Join(err, lock.Close()) }()
	// A lock nobody holds means no owner runs, whatever PID a crashed owner left in the file.
	switch err := flock.Exclusive(ctx, lock, flock.PollInterval); {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return unavailable(texts.MemoryStopFmt, ctx.Err())
	case !errors.Is(err, flock.ErrTimeout):
		return unavailable(texts.MemoryCheckLockFmt, lockPath, err)
	}
	if err := requestShutdown(ctx, dir, lock); err != nil {
		// An owner that exited on its own meanwhile released the lock: that is the stop asked for.
		if flock.Exclusive(ctx, lock, flock.PollInterval) == nil {
			return nil
		}
		return unavailable(texts.MemoryStopRefusedFmt, lockOwner(lockPath), lockPath, err)
	}
	deadline := time.Now().Add(stopWait)
	for {
		err := flock.Exclusive(ctx, lock, stopPoll)
		if err == nil {
			return nil
		}
		if !errors.Is(err, flock.ErrTimeout) || ctx.Err() != nil || time.Now().After(deadline) {
			return unavailable(texts.MemoryStopTimeoutFmt, lockOwner(lockPath), err)
		}
	}
}

// requestShutdown sends the shutdown request to the owner of dir. An owner that took the lock but has
// not bound its socket yet is given launchWait to answer; one that releases lock meanwhile has stopped.
func requestShutdown(ctx context.Context, dir string, lock *os.File) error {
	ctx, cancel := context.WithTimeout(ctx, launchWait)
	defer cancel()
	for {
		err := shutdownOnce(ctx, dir)
		if !errors.Is(err, ErrUnreachable) {
			return err
		}
		if flock.Exclusive(ctx, lock, flock.PollInterval) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(launchPoll):
		}
	}
}

// shutdownOnce dials the owner once and asks it to stop.
func shutdownOnce(ctx context.Context, dir string) (err error) {
	admin, err := DialAdmin(ctx, dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, admin.Close()) }()
	return admin.Shutdown(ctx)
}

// launch starts `memory serve` detached in its own session and polls status until it answers. A launched
// process that exits is not a failure by itself: it may have lost the lock to a concurrent Ensure, whose
// owner answers; only an unanswered deadline fails.
func launch(ctx context.Context, dir string) (StatusOutput, error) {
	exe, err := os.Executable()
	if err != nil {
		return StatusOutput{}, unavailable(texts.MemoryLocateExecutableFmt, err)
	}
	cmd := exec.Command(exe, CommandName, CommandServe)
	cmd.Env = append(os.Environ(), EnvDir+model.EnvAssign+dir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// A launched process that fails to start reports its cause on stderr; this is read only once it exits.
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return StatusOutput{}, unavailable(texts.MemoryLaunchFmt, exe, err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.NewTimer(launchWait)
	defer deadline.Stop()
	tick := time.NewTicker(launchPoll)
	defer tick.Stop()
	exitNote := model.Empty
	for {
		if st, err := probeWithin(ctx, dir); err == nil {
			return st, nil
		}
		select {
		case err := <-exited:
			exitNote = fmt.Sprintf(texts.MemoryLaunchExitNoteFmt, err, strings.TrimSpace(stderr.String()))
		case <-deadline.C:
			return StatusOutput{}, unavailable(texts.MemoryLaunchTimeoutFmt, launchWait, exitNote)
		case <-ctx.Done():
			return StatusOutput{}, unavailable(texts.MemoryLaunchWaitFmt, ctx.Err())
		case <-tick.C:
		}
	}
}

// Start is `takt-ai memory start`: it ensures the owner and returns its status once it is
// ready. With create it first creates the directory (mode 0700), and creates the store through /admin
// init when there is none. Without create, a missing directory or store is reported, never created.
func Start(ctx context.Context, dir string, create bool) (_ StatusOutput, err error) {
	if create {
		if err := os.MkdirAll(dir, memoryDirMode); err != nil {
			return StatusOutput{}, err
		}
		if err := os.Chmod(dir, memoryDirMode); err != nil {
			return StatusOutput{}, err
		}
	}
	st, err := Ensure(ctx, dir)
	if err != nil {
		return StatusOutput{}, err
	}
	if st.State == StateNoStore && create {
		admin, dialErr := DialAdmin(ctx, dir)
		if dialErr != nil {
			return StatusOutput{}, dialErr
		}
		defer func() { err = errors.Join(err, admin.Close()) }()
		if st, err = admin.Init(ctx); err != nil {
			return StatusOutput{}, err
		}
	}
	if st.State != StateReady {
		hint := model.Empty
		if st.State == StateNoStore {
			hint = texts.MemoryCreateHint
		}
		return st, fmt.Errorf(texts.MemoryNotReadyFmt, st.State, st.Reason, hint)
	}
	return st, nil
}
