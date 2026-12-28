package memory

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rou-cru/takt-ai/takt/internal/flock"
	"github.com/rou-cru/takt-ai/takt/memory/embed"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// EnvDir is the one way to relocate the memory directory, so deployments and
// tests agree on where the store, socket and lock live.
const EnvDir = "TAKT_MEMORY_DIR"

// Files of the memory directory beside the store: the socket that reaches the
// owner, and the lock that admits one owner per directory, so neither name is
// repeated at a call site.
const (
	SocketFile = "memory.sock"
	LockFile   = "serve.lock"
)

// maxSocketPath is the shortest Unix socket path limit among supported platforms (darwin: 104 bytes);
// a path must be shorter than it.
const maxSocketPath = 104

// ownerFileMode keeps the lock, log, and socket private to the local user (PR-MSV-43).
const ownerFileMode = 0o600

// lockWait covers a previous owner that is still shutting down; an owner that stays is refused after it.
const lockWait = 2 * time.Second

// shutdownWait bounds how long in-flight requests may finish; it exceeds the
// store's busy wait, so a graceful stop never cuts a write short.
const shutdownWait = 10 * time.Second

// ResolveDir is the single definition of the memory directory: TAKT_MEMORY_DIR when set, else ~/.takt-ai/memory.
func ResolveDir() (string, error) {
	if dir := os.Getenv(EnvDir); dir != model.Empty {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return model.Empty, fmt.Errorf(texts.ResolveHomeDirFmt, err)
	}
	return filepath.Join(home, model.StateDirName, memoryDirName), nil
}

// SocketPath is the owner's socket inside dir. A path the platform cannot bind is refused, naming the limit.
func SocketPath(dir string) (string, error) {
	path := filepath.Join(dir, SocketFile)
	if len(path) >= maxSocketPath {
		return model.Empty, fmt.Errorf(texts.MemorySocketPathTooLongFmt, path, len(path), maxSocketPath, EnvDir)
	}
	return path, nil
}

// lockOwner is the PID the lock file records, for the message of a refused second owner.
func lockOwner(path string) string {
	raw, _ := os.ReadFile(path)
	if pid := strings.TrimSpace(string(raw)); pid != model.Empty {
		return pid
	}
	return texts.MemoryUnknownPID
}

// Serve runs the memory service on the existing directory dir until ctx ends. It
// returns the reason when it cannot start. It never creates the directory or the store: without a store the service is not ready and answers only
// `status` and `init`. version is the release version `status` reports.
func Serve(ctx context.Context, dir, version string) (err error) {
	ctx, shutdown := context.WithCancel(ctx)
	defer shutdown()
	socketPath, err := ownerSocketPath(dir)
	if err != nil {
		return err
	}
	release, err := acquireOwnerLock(ctx, dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()

	workerCtx, stopWorker := context.WithCancel(context.Background())
	workerDone := make(chan struct{})
	trigger := make(chan struct{}, 1)
	svc := &service{dir: dir, version: version, shutdown: shutdown, embedNow: func() {
		select {
		case trigger <- struct{}{}:
		default:
		}
	}}
	defer func() { err = errors.Join(err, svc.close()) }()

	svc.model, svc.modelErr = loadModel()
	go svc.embedWorker(workerCtx, trigger, workerDone)
	defer func() { stopWorker(); <-workerDone }()
	svc.mu.Lock()
	err = svc.openLocked()
	svc.mu.Unlock()
	if err != nil {
		return err
	}
	svc.embedNow()

	mux, err := svc.newMux()
	if err != nil {
		return err
	}
	ln, err := listenOwnerSocket(socketPath)
	if err != nil {
		return err
	}
	return serveUntilDone(ctx, ln, mux)
}

// loadModel loads the local embedding model. A model that cannot load is nil, and its entries then stay
// without a semantic vector, which `status` reports as a coverage gap together with this error.
func loadModel() (*embed.Model, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf(texts.MemoryResolveModelHomeFmt, err)
	}
	m, err := embed.Load(embed.ModelDir(home))
	if err != nil {
		return nil, fmt.Errorf(texts.MemoryLoadModelFmt, err)
	}
	return m, nil
}

// ownerSocketPath checks that dir is an existing directory and returns the
// socket path inside it.
func ownerSocketPath(dir string) (string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return model.Empty, fmt.Errorf(texts.MemoryDirUnavailableFmt, err)
	}
	if !info.IsDir() {
		return model.Empty, fmt.Errorf(texts.MemoryNotDirectoryFmt, dir)
	}
	return SocketPath(dir)
}

// acquireOwnerLock takes the directory's single-owner lock and records this
// PID in it. The returned release clears the PID and closes the lock.
func acquireOwnerLock(ctx context.Context, dir string) (release func() error, err error) {
	lockPath := filepath.Join(dir, LockFile)
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, ownerFileMode)
	if err != nil {
		return nil, err
	}
	if err := flock.Exclusive(ctx, lock, lockWait); err != nil {
		return nil, errors.Join(fmt.Errorf(texts.MemoryOwnerHeldFmt, dir, lockOwner(lockPath), err), lock.Close())
	}
	if err := lock.Truncate(0); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	if _, err := lock.WriteString(strconv.Itoa(os.Getpid())); err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	return func() error { return errors.Join(lock.Truncate(0), lock.Close()) }, nil
}

// newMux serves the crew, external and admin MCP servers, each on its own path.
func (s *service) newMux() (*http.ServeMux, error) {
	crew, err := s.newMemoryServer(PrincipalCrew)
	if err != nil {
		return nil, err
	}
	external, err := s.newMemoryServer(PrincipalExternal)
	if err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	for path, server := range map[string]*mcp.Server{PathCrew: crew, PathExternal: external, PathAdmin: s.newAdminServer()} {
		mux.Handle(path, mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
			Stateless:    true,
			JSONResponse: true,
		}))
	}
	return mux, nil
}

// listenOwnerSocket binds the owner's private socket. Holding the lock makes
// any existing socket file a leftover of a dead owner.
func listenOwnerSocket(path string) (net.Listener, error) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ln, err := net.Listen(socketNetwork, path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, ownerFileMode); err != nil {
		return nil, errors.Join(err, ln.Close())
	}
	return ln, nil
}

// serveUntilDone serves handler on ln until ctx ends or the server fails, then
// shuts down within shutdownWait.
func serveUntilDone(ctx context.Context, ln net.Listener, handler http.Handler) (err error) {
	httpServer := &http.Server{Handler: handler}
	defer func() {
		sctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
		defer cancel()
		err = errors.Join(err, httpServer.Shutdown(sctx))
	}()
	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(ln) }()
	select {
	case <-ctx.Done():
		return nil
	case err := <-served:
		return err
	}
}

// embedWorker embeds committed entries after each trigger, one run at a time; triggers that arrive during
// a run coalesce into the next one. It never runs inside a request.
func (s *service) embedWorker(ctx context.Context, trigger <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	for {
		select {
		case <-ctx.Done():
			return
		case <-trigger:
		}
		// A failed run leaves entries without a vector, which `status` reports as uncovered with its cause.
		if st, err := s.ready(); err == nil && s.model != nil {
			s.setEmbedErr(st.EmbedPending(ctx, s.model))
		}
	}
}
