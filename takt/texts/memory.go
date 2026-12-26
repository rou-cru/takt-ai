// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package texts

// Memory CLI flag descriptions and the exit status a reported failure carries.
const (
	MemoryFlagCrewUsage      = "relay to the crew path"
	MemoryFlagWorkspaceUsage = "workspace directory"
	MemoryFlagInitUsage      = "create the memory directory and store when absent"
	CLIExitStatusFmt         = "exit status %d"
)

// Memory stdio adapter relay failures, answered to the client as JSON-RPC errors.
const (
	MemoryAdapterNotMessagePrefix  = "each line must be one JSON-RPC message object: "
	MemoryAdapterNullMessage       = MemoryAdapterNotMessagePrefix + "got null"
	MemoryAdapterUnavailablePrefix = "the Takt memory service is unavailable: "
	MemoryAdapterRefusedFmt        = "the Takt memory service refused the request (HTTP %d): %s"
	MemoryAdapterMalformedPrefix   = MemoryMalformed + DetailSep
	MemoryParamsNotObject          = "params must be a JSON object"
	MemoryMetaNotObject            = "params._meta must be a JSON object"
)

// Memory admin client failures.
const (
	MemoryUnreachable        = "the Takt memory service is unreachable"
	MemoryMalformed          = "the Takt memory service answered with a malformed response"
	MemoryAdminToolFailedFmt = "%s failed"
	MemoryAdminResultFmt     = "%w: %s result: %w"
)

// Memory store states and integrity failures.
const (
	MemoryNoStore           = "the Takt memory store does not exist; create it with init"
	MemoryStoreExists       = "memory store already exists; open it instead of running init"
	MemoryCorrupt           = "the Takt memory store is corrupt; restore it from a backup"
	MemoryBusy              = "the Takt memory store is busy; retry the call"
	MemoryNoEntriesTableFmt = "%w: no entries table"
	MemoryMissingEntries    = "refused Takt memory entries"
)

// Memory argument errors the decoders and the admin bind raise.
const (
	MemoryBindFieldsRequired = "bind needs host_session, agent, claimed_root, and workspace"
	MemoryEnumInvalidFmt     = "%q is not one of %v"
)

// Memory service availability: directory, socket, lock, launch, stop, and readiness.
const (
	MemoryCreateHint              = "; create it with `takt-ai memory start --init`"
	MemoryUnavailablePrefix       = "Takt memory service is unavailable: "
	MemoryEnsureDirUnavailableFmt = "Takt memory directory is not available: %v" + MemoryCreateHint
	MemoryDirUnavailableFmt       = "memory directory is not available: %w" + MemoryCreateHint
	MemoryNotDirectoryFmt         = "memory directory %s is not a directory"
	MemorySocketPathTooLongFmt    = "socket path %s is %d bytes; it must be shorter than %d: use a shorter memory directory (%s)"
	MemoryUnknownPID              = "unknown"
	MemoryOwnerHeldFmt            = "another memory service owns %s (pid %s): %w"
	MemoryOpenLockFmt             = "open %s: %v"
	MemoryStopFmt                 = "stop the Takt memory service: %v"
	MemoryCheckLockFmt            = "check the lock %s: %v"
	MemoryStopRefusedFmt          = "the Takt memory service (pid %s) holds %s but did not accept a stop: %v"
	MemoryStopTimeoutFmt          = "the Takt memory service (pid %s) did not stop: %v"
	MemoryLocateExecutableFmt     = "locate executable: %v"
	MemoryLaunchFmt               = "launch %s: %v"
	MemoryLaunchExitNoteFmt       = " (the launched process exited: %v: %s)"
	MemoryLaunchTimeoutFmt        = "the Takt memory service did not answer within %s%s"
	MemoryLaunchWaitFmt           = "waiting for the Takt memory service: %v"
	MemoryNotReadyFmt             = "memory service is not ready (%s): %s%s"
	MemoryResolveModelHomeFmt     = "resolve home directory for the embedding model: %w"
	MemoryLoadModelFmt            = "load the embedding model: %w"
)

// Memory tool registration failures, raised while the service builds its servers.
const (
	MemoryNoToolTextPrefix  = "memory: no tool text for "
	MemoryNoToolSpecPrefix  = "memory: no tool prompt spec for "
	MemoryToolPanicPrefix   = "memory: tool "
	MemoryToolArgNoFieldFmt = "tool argument %q has no field in its input type"
	MemoryToolFmt           = "tool %s: %w"
	MemoryRenderToolPrefix  = "render memory tool description "
)

// Memory embedding model installation and loading failures.
const (
	MemoryModelInstallFmt          = "install model file %s: %w"
	MemoryModelSizeFmt             = "model file %s has %d bytes, want %d"
	MemoryModelChecksumFmt         = "model file %s checksum mismatch: got %s, want %s"
	MemoryModelDownloadFmt         = "download model file: %w"
	MemoryModelDownloadHTTPFmt     = "download model file %s: HTTP %d"
	MemoryModelDownloadTooLargeFmt = "download model file %s: body exceeds %d bytes"
	MemoryModelVocabMismatchFmt    = "model has %d vectors for a %d-token vocabulary"
	MemoryModelTokenOutOfRangeFmt  = "token %q has id %d outside the model's %d vectors"
	MemoryModelReadWeightsFmt      = "read model weights: %w"
	MemoryModelWeightsTruncated    = "model weights are truncated"
	MemoryModelHeaderExceedsFile   = "model weights header exceeds the file"
	MemoryModelParseHeaderFmt      = "parse model weights header: %w"
	MemoryModelNoTensorFmt         = "model weights have no %s tensor: %w"
	MemoryModelTensorRankFmt       = "model weights must be a rank-2 %s tensor"
	MemoryModelTensorShape         = "model weights tensor does not match its shape"
	MemoryModelReadTokenizerFmt    = "read model tokenizer: %w"
	MemoryModelParseTokenizerFmt   = "parse model tokenizer: %w"
	MemoryModelNotWordPiece        = "model tokenizer is not a BERT WordPiece tokenizer"
	MemoryModelNoUnknownToken      = "model tokenizer has no usable unknown token or word limit"
	MemoryModelSpecialTokenFmt     = "special token %q is not in the vocabulary"
)
