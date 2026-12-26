package memory

import (
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// ServerKey is the MCP server key clients register the service under; it is distinctive so it never
// replaces or collides with a user's server under a generic key such as "memory".
const ServerKey = model.MemoryServerKey

// PrefixedToolName names a memory tool as OpenCode presents it, delegating to
// model so the prefix has one owner.
func PrefixedToolName(tool string) string { return model.MemoryPrefixedToolName(tool) }

// Names of the six tools served identically on /crew and /external, the single source of tool names.
const (
	ToolRecord          = model.MemoryToolRecord
	ToolSearch          = model.MemoryToolSearch
	ToolRead            = model.MemoryToolRead
	ToolSessions        = model.MemoryToolSessions
	ToolContinueSession = model.MemoryToolContinueSession
	ToolCloseSession    = model.MemoryToolCloseSession
)

// Names of the tools served on /admin, which only Takt code calls.
const (
	AdminBind     = model.MemoryAdminBind
	AdminDescribe = model.MemoryAdminDescribe
	AdminStatus   = "status"
	AdminInit     = "init"
	AdminBackup   = "backup"
	// AdminContinuations lists the crew sessions a root session continued.
	AdminContinuations = "continuations"
	// AdminShutdown asks the owner answering on the socket to stop; only the lock holder binds the
	// socket, so the request reaches the owner and never another process.
	AdminShutdown = "shutdown"
)

// Tool is one tool's name and its caller-facing description, which the
// service loads from the prompt catalog so the tool and the catalog cannot
// disagree; argument descriptions are the jsonschema tags of its argument
// type.
type Tool struct {
	Name        string
	Description string
}

// Tools are the six tools of /crew and /external, with the same texts for every caller.
var Tools = loadMemoryTools()

func loadMemoryTools() []Tool {
	reg := prompts.Default()
	rootOnly := reg.MustRender(promptRootOnly, nil)
	mustDesc := func(name string, vars map[string]string) string {
		desc, err := reg.RenderToolDescription(name, vars)
		if err != nil {
			panic(texts.MemoryRenderToolPrefix + name + texts.DetailSep + err.Error())
		}
		return desc
	}
	return []Tool{
		{Name: ToolRecord, Description: mustDesc(ToolRecord, nil)},
		{Name: ToolSearch, Description: mustDesc(ToolSearch, nil)},
		{Name: ToolRead, Description: mustDesc(ToolRead, nil)},
		{Name: ToolSessions, Description: mustDesc(ToolSessions, nil)},
		{Name: ToolContinueSession, Description: mustDesc(ToolContinueSession, map[string]string{prompts.VarRootOnly: rootOnly})},
		{Name: ToolCloseSession, Description: mustDesc(ToolCloseSession, map[string]string{prompts.VarRootOnly: rootOnly})},
	}
}
