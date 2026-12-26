package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Probe outcomes the doctor reports apart, so an unreachable service and a
// malformed answer get different corrections (PR-MSV-33).
var (
	// ErrUnreachable means nothing accepted a connection on the socket.
	ErrUnreachable = errors.New(texts.MemoryUnreachable)
	// ErrMalformed means something answered that is not a valid memory service.
	ErrMalformed = errors.New(texts.MemoryMalformed)
)

// clientName identifies Takt's own admin callers to the service.
const clientName = "takt-ai"

// unixHTTPClient reaches the service over the Unix socket of dir, so no TCP
// port is exposed and access follows the socket's file mode; the URL host is
// not used.
func unixHTTPClient(dir string) *http.Client {
	sock := filepath.Join(dir, SocketFile)
	return &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, socketNetwork, sock)
	}}}
}

// endpoint is the URL of a service path; the host is a placeholder because the transport dials the socket.
func endpoint(path string) string { return endpointBase + path }

// Admin is a connection to /admin for Takt's own callers (PR-MSV-41). It owns the one HTTP client
// of the connection, whose idle connections Close releases.
type Admin struct {
	session *mcp.ClientSession
	http    *http.Client
}

// DialAdmin connects to the owner of dir. It never starts the owner; see Ensure.
func DialAdmin(ctx context.Context, dir string) (*Admin, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: clientName, Version: clientVersion}, nil)
	httpClient := unixHTTPClient(dir)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             endpoint(PathAdmin),
		HTTPClient:           httpClient,
		DisableStandaloneSSE: true,
		MaxRetries:           -1,
	}, nil)
	if err != nil {
		httpClient.CloseIdleConnections()
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Op == dialOp {
			return nil, fmt.Errorf(texts.ErrorWrapFmt, ErrUnreachable, err)
		}
		return nil, fmt.Errorf(texts.ErrorWrapFmt, ErrMalformed, err)
	}
	return &Admin{session: session, http: httpClient}, nil
}

// Close releases the client session and the idle connections of its HTTP client, so a caller that
// dialed the admin endpoint does not leak either.
func (a *Admin) Close() error {
	err := a.session.Close()
	a.http.CloseIdleConnections()
	return err
}

func adminCall[Out any](ctx context.Context, a *Admin, tool string, in any) (Out, error) {
	var out Out
	res, err := a.session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: in})
	if err != nil {
		return out, err
	}
	if res.IsError {
		if len(res.Content) > 0 {
			if t, ok := res.Content[0].(*mcp.TextContent); ok {
				return out, errors.New(t.Text)
			}
		}
		return out, fmt.Errorf(texts.MemoryAdminToolFailedFmt, tool)
	}
	raw, err := json.Marshal(res.StructuredContent)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, fmt.Errorf(texts.MemoryAdminResultFmt, ErrMalformed, tool, err)
	}
	return out, nil
}

// Status reports the owner's readiness and semantic coverage, which is what a
// caller needs before it records.
func (a *Admin) Status(ctx context.Context) (StatusOutput, error) {
	return adminCall[StatusOutput](ctx, a, AdminStatus, struct{}{})
}

// Bind records a crew binding; the service upserts it and appends the
// approved grants, so a call can never use a grant the user did not approve.
func (a *Admin) Bind(ctx context.Context, in BindArgs) error {
	_, err := adminCall[struct{}](ctx, a, AdminBind, in)
	return err
}

// Describe reports the named entries in one call, which is what Current and
// Validate need to check a path's IDs.
func (a *Admin) Describe(ctx context.Context, in DescribeInput) (DescribeResult, error) {
	return adminCall[DescribeResult](ctx, a, AdminDescribe, in)
}

// Continuations lists the crew root sessions the named session continued,
// oldest first, so a caller can report the lineage.
func (a *Admin) Continuations(ctx context.Context, session string) ([]string, error) {
	out, err := adminCall[ContinuationsOutput](ctx, a, AdminContinuations, ContinuationsInput{Session: session})
	return out.Sessions, err
}

// Init creates the store only when there is none; an existing store is
// refused rather than replaced.
func (a *Admin) Init(ctx context.Context) (StatusOutput, error) {
	return adminCall[StatusOutput](ctx, a, AdminInit, struct{}{})
}

// Backup writes a consistent copy of the store to a path that does not exist yet.
func (a *Admin) Backup(ctx context.Context, in BackupInput) (BackupOutput, error) {
	return adminCall[BackupOutput](ctx, a, AdminBackup, in)
}

// Shutdown asks the owner to stop. It returns once the owner accepted; the caller waits for the lock.
func (a *Admin) Shutdown(ctx context.Context) error {
	_, err := adminCall[struct{}](ctx, a, AdminShutdown, struct{}{})
	return err
}

// Probe reads the service's status and never starts it, for doctor and verification (PR-MSV-33). The
// error wraps ErrUnreachable when nothing listens and ErrMalformed when the answer is not a memory service.
func Probe(ctx context.Context, dir string) (_ StatusOutput, err error) {
	admin, err := DialAdmin(ctx, dir)
	if err != nil {
		return StatusOutput{}, err
	}
	defer func() { err = errors.Join(err, admin.Close()) }()
	out, err := admin.Status(ctx)
	if err != nil && !errors.Is(err, ErrMalformed) {
		return StatusOutput{}, fmt.Errorf(texts.ErrorWrapFmt, ErrMalformed, err)
	}
	return out, err
}
