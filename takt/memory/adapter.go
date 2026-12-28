package memory

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// sessionKeyBytes is the entropy an adapter process draws for its external
// session key, so two processes never share a session.
const sessionKeyBytes = 16

// AdapterOptions is what `takt-ai memory mcp` was asked to be: a crew relay
// that passes messages unchanged, or an external adapter that adds an
// identity of its own.
type AdapterOptions struct {
	// Crew relays to /crew with every message unchanged; otherwise to /external with identity added.
	Crew bool
	// Workspace is the external client's workspace directory; empty means no workspace.
	Workspace string
}

// RunAdapter is the stdio MCP adapter: it ensures the owner, then relays each
// JSON-RPC line as one POST, writing one response line per reply and nothing
// for a notification. It returns when in ends.
func RunAdapter(ctx context.Context, dir string, opts AdapterOptions, in io.Reader, out io.Writer) error {
	if _, err := Ensure(ctx, dir); err != nil {
		return err
	}
	a := &adapter{http: unixHTTPClient(dir), url: endpoint(PathCrew)}
	defer a.http.CloseIdleConnections()
	if !opts.Crew {
		raw := make([]byte, sessionKeyBytes)
		_, _ = rand.Read(raw)
		a.url = endpoint(PathExternal)
		a.identity = map[string]any{MetaExternalSession: hex.EncodeToString(raw)}
		if opts.Workspace != model.Empty {
			a.identity[MetaExternalWorkspace] = WorkspaceKey(ctx, opts.Workspace)
		}
	}
	reader := bufio.NewReader(in)
	for {
		line, err := reader.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 {
			reply, rerr := a.relay(ctx, line)
			if rerr != nil {
				return rerr
			}
			if reply != nil {
				if _, werr := out.Write(append(reply, '\n')); werr != nil {
					return werr
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

type adapter struct {
	url  string
	http *http.Client
	// identity is the `_meta` the adapter sets on every external request; nil on /crew.
	identity map[string]any
}

// relay handles one message and returns the line to write, or nil for none. Failures a client can read
// become JSON-RPC errors; only a failure to produce output ends the adapter.
func (a *adapter) relay(ctx context.Context, line []byte) (_ []byte, err error) {
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(line, &msg); err != nil {
		return rpcError(nil, jsonrpc.CodeParseError, texts.MemoryAdapterNotMessagePrefix+err.Error()), nil
	}
	if msg == nil { // the line `null` decodes without error to a nil map
		return rpcError(nil, jsonrpc.CodeParseError, texts.MemoryAdapterNullMessage), nil
	}
	id := msg[rpcKeyID]
	body := line
	if a.identity != nil {
		var err error
		if body, err = withIdentity(msg, a.identity); err != nil {
			return rpcError(id, jsonrpc.CodeInvalidParams, err.Error()), nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	// The stateless Streamable HTTP handler refuses a POST without a JSON Content-Type and an Accept
	// naming both application/json and text/event-stream (go-sdk v1.8.0 mcp/streamable.go:388-397); it
	// needs no protocol version header.
	req.Header.Set(headerContentType, mimeJSON)
	req.Header.Set(headerAccept, acceptJSONOrEventStream)
	resp, err := a.http.Do(req)
	if err != nil {
		return reply(id, jsonrpc.CodeInternalError, texts.MemoryAdapterUnavailablePrefix+err.Error()), nil
	}
	defer func() { err = errors.Join(err, resp.Body.Close()) }()
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return reply(id, jsonrpc.CodeInternalError, texts.MemoryAdapterUnavailablePrefix+err.Error()), nil
	}
	switch {
	case resp.StatusCode == http.StatusAccepted:
		return nil, nil
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		// The transport states its refusal in the body, such as the request cap of a 413; the
		// client sees only what is relayed here.
		return reply(id, jsonrpc.CodeInternalError, fmt.Sprintf(texts.MemoryAdapterRefusedFmt, resp.StatusCode, strings.TrimSpace(string(payload)))), nil
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, payload); err != nil {
		return reply(id, jsonrpc.CodeInternalError, texts.MemoryAdapterMalformedPrefix+err.Error()), nil
	}
	return compact.Bytes(), nil
}

// reply answers a call only; a notification has no ID and JSON-RPC forbids a
// response to it, so it gets no output.
func reply(id json.RawMessage, code int64, message string) []byte {
	if id == nil {
		return nil
	}
	return rpcError(id, code, message)
}

func rpcError(id json.RawMessage, code int64, message string) []byte {
	if id == nil {
		id = json.RawMessage(model.JSONNull)
	}
	out, _ := json.Marshal(map[string]any{rpcKeyJSONRPC: rpcVersion, rpcKeyID: id, rpcKeyError: map[string]any{rpcKeyCode: code, rpcKeyMessage: message}})
	return out
}

// withIdentity writes the resolved identity into the message's params._meta,
// overwriting what the client sent, and drops a client-supplied workspace the
// adapter has none for. Other values keep their raw JSON, so large integers
// survive.
func withIdentity(msg map[string]json.RawMessage, identity map[string]any) ([]byte, error) {
	params := map[string]json.RawMessage{}
	if raw := msg[rpcKeyParams]; raw != nil {
		if err := json.Unmarshal(raw, &params); err != nil || params == nil {
			return nil, errors.New(texts.MemoryParamsNotObject)
		}
	}
	meta := map[string]json.RawMessage{}
	if raw := params[rpcKeyMeta]; raw != nil {
		if err := json.Unmarshal(raw, &meta); err != nil || meta == nil {
			return nil, errors.New(texts.MemoryMetaNotObject)
		}
	}
	delete(meta, MetaExternalWorkspace)
	for k, v := range identity {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		meta[k] = raw
	}
	var err error
	if params[rpcKeyMeta], err = json.Marshal(meta); err != nil {
		return nil, err
	}
	if msg[rpcKeyParams], err = json.Marshal(params); err != nil {
		return nil, err
	}
	return json.Marshal(msg)
}
