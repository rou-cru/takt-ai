package memory

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rou-cru/takt-ai/takt/memory/embed"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Request paths of the service. The path selects the principal: /crew and
// /external serve the same tools from a different identity source, and /admin
// serves Takt's own callers.
const (
	PathCrew     = "/crew"
	PathExternal = "/external"
	PathAdmin    = model.MemoryPathAdmin
)

// MCP request `_meta` keys that carry the caller's identity (MEM-AUT-7).
const (
	// MetaHostSession is the host session OpenCode sends on every tool call.
	MetaHostSession = "ai.opencode/sessionID"
	// MetaExternalSession is the session key the stdio adapter generates once per process.
	MetaExternalSession = "takt/session"
	// MetaExternalWorkspace is the key of the adapter's --workspace directory.
	MetaExternalWorkspace = "takt/workspace"
)

// Readiness states `status` reports. Any state but ready makes every tool
// refuse, so a caller reports the failure instead of recording into a store
// that cannot take it.
const (
	StateReady   = "ready"
	StateNoStore = "no_store"
	StateCorrupt = "corrupt"
)

// StatusOutput is what `status` reports in every state, so doctor and
// verification can tell readiness and coverage apart without opening the
// store (PR-MSV-32). Covered and Total count the entries with a chunk of the
// current model; Covered below Total is the coverage gap.
type StatusOutput struct {
	Version string `json:"version"`
	State   string `json:"state"`
	Reason  string `json:"reason,omitempty"`
	Covered int64  `json:"covered"`
	Total   int64  `json:"total"`
	// EmbeddingError is why entries can stay uncovered: the model failed to load, or the last
	// embedding run failed. Empty when neither did.
	EmbeddingError string `json:"embedding_error,omitempty"`
}

// DescribeInput names the entries `describe` reports on; an unknown ID is
// answered as not existing, so a caller can refuse it by name.
type DescribeInput struct {
	IDs []int64 `json:"ids"`
}

// ContinuationsInput names the root session whose continued sessions
// `continuations` walks, so a caller can report where that session came from.
type ContinuationsInput struct {
	Session string `json:"session"`
}

// ContinuationsOutput lists the crew root sessions the named session
// continued, oldest first, so the caller can read the chain in the order it
// happened.
type ContinuationsOutput struct {
	Sessions []string `json:"sessions"`
}

// BackupInput is the destination of `backup`, an absolute path that must not
// exist yet, so a backup never overwrites an earlier one.
type BackupInput struct {
	Path string `json:"path"`
}

// BackupOutput reports the path and size of the written copy, which is what
// the caller has to report to the user.
type BackupOutput struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// ReadInput, SessionsInput, ContinueInput, and CloseInput are the arguments of the tools whose
// arguments the store has no struct for.
type ReadInput struct {
	ID      int64  `json:"id"`
	Section string `json:"section,omitempty"`
}

type SessionsInput struct {
	Query         string `json:"query,omitempty"`
	AllWorkspaces bool   `json:"all_workspaces,omitempty"`
	Limit         int    `json:"limit,omitempty"`
}

type ContinueInput struct {
	PreviousSessionID string `json:"previous_session_id"`
}

type CloseInput struct {
	Objective string `json:"objective"`
	State     string `json:"state"`
}

// service holds what the tools read: the store when there is one, the readiness it came from, and
// the model. mu guards store, state, reason, and embedErr; every tool reads them under it (STR-15).
type service struct {
	dir     string
	version string
	model   *embed.Model
	// modelErr is why model is nil; Serve sets it before any request or worker runs.
	modelErr error
	embedNow func()
	// shutdown ends Serve gracefully: in-flight requests, the reply to the shutdown request included,
	// finish before the listener closes.
	shutdown func()

	mu     sync.RWMutex
	store  *Store
	state  string
	reason string
	// embedErr is the failure of the last embedding run, cleared by the next run that succeeds.
	embedErr error
}

// setEmbedErr records the outcome of an embedding run for `status`.
func (s *service) setEmbedErr(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.embedErr = err
}

// openLocked opens the store and records the readiness the attempt ends in. A corrupt
// store leaves the service not ready with its own state; any other failure is returned.
// The caller holds mu for writing.
func (s *service) openLocked() error {
	st, err := Open(s.dir)
	switch {
	case err == nil:
		s.store, s.state, s.reason = st, StateReady, model.Empty
		return nil
	case errors.Is(err, ErrNoStore):
		s.state = StateNoStore
	case errors.Is(err, ErrCorrupt):
		s.state = StateCorrupt
	default:
		return err
	}
	s.reason = err.Error()
	return nil
}

func (s *service) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store == nil {
		return nil
	}
	return s.store.Close()
}

// ready returns the open store, or a refusal that names the state and how to leave it.
func (s *service) ready() (*Store, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.store == nil {
		return nil, refusePrompt(promptNotReady, map[string]string{
			prompts.VarState:  s.state,
			prompts.VarReason: s.reason,
		})
	}
	return s.store, nil
}

// identityFrom reads the caller's identity from the request `_meta`, never
// from the tool arguments, so a model cannot claim another session
// (MEM-AUT-7). A missing key is a refusal naming the integration that
// supplies it.
func identityFrom(principal string, meta map[string]any) (Identity, error) {
	text := func(key string) string {
		v, ok := meta[key].(string)
		if !ok {
			return model.Empty
		}
		return v
	}
	if principal == PrincipalCrew {
		host := text(MetaHostSession)
		if host == model.Empty {
			return Identity{}, refusePrompt(promptNoHostSession, nil)
		}
		return Identity{Principal: principal, HostSession: host}, nil
	}
	session := text(MetaExternalSession)
	if session == model.Empty {
		return Identity{}, refusePrompt(promptNoSessionKey, nil)
	}
	return Identity{Principal: principal, HostSession: session, Workspace: text(MetaExternalWorkspace)}, nil
}

// classify keeps the errors a caller can act on as tool errors, which the SDK returns with isError
// set so the model reads the continuation, and turns every other error into a JSON-RPC internal error.
func classify(err error) error {
	var refusal *RefusalError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &refusal), errors.Is(err, ErrBusy), errors.Is(err, ErrStoreExists):
		return err
	}
	return &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: err.Error()}
}

func textResult(text string) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

// memoryCall is one /crew or /external tool: it receives the open store and the resolved identity
// and returns the text the caller reads.
type memoryCall[In any] func(ctx context.Context, st *Store, id Identity, in In) (string, error)

func memoryTool[In any](s *service, principal string, call memoryCall[In]) mcp.ToolHandlerFor[In, any] {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		id, err := identityFrom(principal, req.Params.GetMeta())
		if err != nil {
			return nil, nil, err
		}
		st, err := s.ready()
		if err != nil {
			return nil, nil, err
		}
		text, err := call(ctx, st, id, in)
		if err != nil {
			return nil, nil, classify(err)
		}
		return textResult(text), nil, nil
	}
}

// adminTool adapts a store call to an /admin tool, so every admin tool takes
// the open store under the same readiness check and turns failures into the
// same errors.
func adminTool[In, Out any](s *service, call func(ctx context.Context, st *Store, in In) (Out, error)) mcp.ToolHandlerFor[In, Out] {
	return func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out
		st, err := s.ready()
		if err != nil {
			return nil, zero, err
		}
		out, err := call(ctx, st, in)
		return nil, out, classify(err)
	}
}

func (s *service) status(ctx context.Context) (StatusOutput, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := StatusOutput{Version: s.version, State: s.state, Reason: s.reason}
	if err := errors.Join(s.modelErr, s.embedErr); err != nil {
		out.EmbeddingError = err.Error()
	}
	if s.store == nil {
		return out, nil
	}
	var err error
	out.Covered, out.Total, err = s.store.Coverage(ctx)
	return out, err
}

// initStore creates the store and opens it. Check and creation share the write lock (STR-16), so two
// inits cannot both create it.
func (s *service) initStore(ctx context.Context) (StatusOutput, error) {
	s.mu.Lock()
	if s.store != nil {
		s.mu.Unlock()
		return StatusOutput{}, ErrStoreExists
	}
	err := Init(s.dir)
	if err == nil {
		err = s.openLocked()
	}
	s.mu.Unlock()
	if err != nil {
		return StatusOutput{}, classify(err)
	}
	return s.status(ctx)
}

func formatRecorded(r RecordResult) string {
	vars := map[string]string{prompts.VarID: strconv.FormatInt(r.ID, 10)}
	if r.Retitled {
		vars[prompts.VarTitle] = r.Title
		return prompts.Default().MustRender(promptRecordedRetitled, vars)
	}
	return prompts.Default().MustRender(promptRecorded, vars)
}

func formatPending(previous string) string {
	if previous == model.Empty {
		return prompts.Default().MustRender(promptContinueWithdrawn, nil)
	}
	return prompts.Default().MustRender(promptContinuePending, map[string]string{
		prompts.VarPrevious: previous,
	})
}

func formatClose(c RecordedClose) string {
	return prompts.Default().MustRender(promptSessionClosed, map[string]string{
		prompts.VarSession:   c.Session,
		prompts.VarFirst:     strconv.FormatInt(c.FirstSequence, 10),
		prompts.VarLast:      strconv.FormatInt(c.LastSequence, 10),
		prompts.VarObjective: c.Objective,
		prompts.VarState:     c.State,
	})
}

func toolText(tools []Tool, name string) Tool {
	for _, t := range tools {
		if t.Name == name {
			return t
		}
	}
	panic(texts.MemoryNoToolTextPrefix + name)
}

// schemaProperty resolves the schema a dotted argument path names, entering
// arrays through their items, so inputSchema can attach an enum to a nested
// field.
func schemaProperty(root *jsonschema.Schema, path string) (*jsonschema.Schema, error) {
	cur := root
	for _, part := range strings.Split(path, argPathSeparator) {
		if cur.Items != nil {
			cur = cur.Items
		}
		next, ok := cur.Properties[part]
		if !ok {
			return nil, fmt.Errorf(texts.MemoryToolArgNoFieldFmt, path)
		}
		cur = next
	}
	return cur, nil
}

// inputSchema infers the schema from the argument type, attaches parameter
// descriptions from the prompt registry, and adds enums the library cannot
// take from a tag.
func inputSchema[In any](toolName string, enums map[string][]any) (*jsonschema.Schema, error) {
	s, err := jsonschema.For[In](nil)
	if err != nil {
		return nil, err
	}
	spec, ok := prompts.Default().Tool(toolName)
	if !ok {
		panic(texts.MemoryNoToolSpecPrefix + toolName)
	}
	for param, desc := range spec.Params {
		p, err := schemaProperty(s, param)
		if err != nil {
			panic(texts.MemoryToolPanicPrefix + toolName + texts.DetailSep + err.Error())
		}
		p.Description = desc
	}
	for path, values := range enums {
		p, err := schemaProperty(s, path)
		if err != nil {
			return nil, err
		}
		p.Enum = append(p.Enum, values...)
	}
	return s, nil
}

func addMemoryTool[In any](srv *mcp.Server, s *service, principal string, name string, enums map[string][]any, call memoryCall[In]) error {
	t := toolText(Tools, name)
	schema, err := inputSchema[In](t.Name, enums)
	if err != nil {
		return fmt.Errorf(texts.MemoryToolFmt, name, err)
	}
	mcp.AddTool(srv, &mcp.Tool{Name: t.Name, Description: t.Description, InputSchema: schema}, memoryTool(s, principal, call))
	return nil
}

// newMemoryServer builds the MCP server of /crew or /external: the same six tools for either principal.
func (s *service) newMemoryServer(principal string) (*mcp.Server, error) {
	srv := mcp.NewServer(&mcp.Implementation{Name: ServerKey, Version: s.version}, nil)
	for _, add := range []func() error{
		func() error {
			return addMemoryTool(srv, s, principal, ToolRecord,
				map[string][]any{argNature: enumValues(Natures), argScope: enumValues(scopes), argRelatesToRelation: enumValues(Relations)},
				func(ctx context.Context, st *Store, id Identity, in RecordArgs) (string, error) {
					res, err := st.Record(ctx, id, in)
					if err != nil {
						return model.Empty, err
					}
					s.embedNow()
					return formatRecorded(res), nil
				})
		},
		func() error {
			return addMemoryTool(srv, s, principal, ToolSearch,
				map[string][]any{argMode: enumValues(modes), argScope: enumValues(scopes)},
				func(ctx context.Context, st *Store, id Identity, in SearchArgs) (string, error) {
					res, err := st.Search(ctx, id, in, s.model)
					if err != nil {
						return model.Empty, err
					}
					return res.Text(), nil
				})
		},
		func() error {
			return addMemoryTool(srv, s, principal, ToolRead, nil,
				func(ctx context.Context, st *Store, _ Identity, in ReadInput) (string, error) {
					res, err := st.Read(ctx, in.ID, in.Section)
					if err != nil {
						return model.Empty, err
					}
					return res.Text(), nil
				})
		},
		func() error {
			return addMemoryTool(srv, s, principal, ToolSessions, nil,
				func(ctx context.Context, st *Store, id Identity, in SessionsInput) (string, error) {
					list, err := st.Sessions(ctx, id, in.Query, in.AllWorkspaces, in.Limit)
					if err != nil {
						return model.Empty, err
					}
					return FormatSessions(list), nil
				})
		},
		func() error {
			return addMemoryTool(srv, s, principal, ToolContinueSession, nil,
				func(ctx context.Context, st *Store, id Identity, in ContinueInput) (string, error) {
					previous, err := st.ContinueSession(ctx, id, in.PreviousSessionID)
					if err != nil {
						return model.Empty, err
					}
					return formatPending(previous), nil
				})
		},
		func() error {
			return addMemoryTool(srv, s, principal, ToolCloseSession, nil,
				func(ctx context.Context, st *Store, id Identity, in CloseInput) (string, error) {
					c, err := st.CloseSession(ctx, id, in.Objective, in.State)
					if err != nil {
						return model.Empty, err
					}
					return formatClose(c), nil
				})
		},
	} {
		if err := add(); err != nil {
			return nil, err
		}
	}
	return srv, nil
}

// newAdminServer builds the MCP server of /admin, with typed input and output for Takt's own callers.
func (s *service) newAdminServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{Name: ServerKey, Version: s.version}, nil)
	text := func(name string) *mcp.Tool { return &mcp.Tool{Name: name} }
	mcp.AddTool(srv, text(AdminBind), adminTool(s, func(ctx context.Context, st *Store, in BindArgs) (BindResult, error) {
		return st.Bind(ctx, in)
	}))
	mcp.AddTool(srv, text(AdminDescribe), adminTool(s, func(ctx context.Context, st *Store, in DescribeInput) (DescribeResult, error) {
		res, err := st.Describe(ctx, in.IDs)
		if res.Entries == nil {
			res.Entries = []Described{}
		}
		return res, err
	}))
	mcp.AddTool(srv, text(AdminContinuations), adminTool(s, func(ctx context.Context, st *Store, in ContinuationsInput) (ContinuationsOutput, error) {
		chain, err := st.Continuations(ctx, in.Session)
		if chain == nil {
			chain = []string{}
		}
		return ContinuationsOutput{Sessions: chain}, err
	}))
	mcp.AddTool(srv, text(AdminStatus), func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, StatusOutput, error) {
		out, err := s.status(ctx)
		return nil, out, classify(err)
	})
	mcp.AddTool(srv, text(AdminInit), func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, StatusOutput, error) {
		out, err := s.initStore(ctx)
		return nil, out, err
	})
	mcp.AddTool(srv, text(AdminBackup), adminTool(s, func(ctx context.Context, st *Store, in BackupInput) (BackupOutput, error) {
		path, size, err := st.Backup(ctx, in.Path)
		return BackupOutput{Path: path, Size: size}, err
	}))
	mcp.AddTool(srv, text(AdminShutdown), func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, struct{}, error) {
		s.shutdown()
		return nil, struct{}{}, nil
	})
	return srv
}
