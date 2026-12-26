package vfs

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Maintenance is stored with bindings, shell calls and retained rollback state,
// not in a second coordinator file. The GC algorithm owns no durable copy.
func (f *FS) Maintenance() json.RawMessage {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return slices.Clone(f.maintenance)
}

// SetMaintenance stores the coordinator's state, the sole owner of the active
// cycle and its phase that the maintenance guard reads.
func (f *FS) SetMaintenance(raw json.RawMessage) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return err
	}
	if !json.Valid(raw) {
		return errors.New(texts.VFSGCMaintenanceMalformed)
	}
	f.maintenance = slices.Clone(raw)
	f.finishLocked(&err)
	return err
}

// maintenanceState is the part of the coordinator's stored state the guard
// reads: the active cycle, its plan's ID and its phase.
type maintenanceState struct {
	Cycle *struct {
		Plan struct {
			CycleID string `json:"cycle_id"`
		} `json:"plan"`
		Phase string `json:"phase"`
	} `json:"cycle"`
}

// guardMaintenanceLocked applies the active cycle's lane rules to one command
// acting through key. It reads the cycle from the stored maintenance state on
// every call and fails closed when that state has the wrong shape.
func (f *FS) guardMaintenanceLocked(command, action, path string, key BindingKey) error {
	var state maintenanceState
	if len(f.maintenance) > 0 {
		if err := json.Unmarshal(f.maintenance, &state); err != nil {
			return err
		}
	}
	b, ok := f.bindings[key]
	if !ok || b.CycleID == model.Empty {
		return nil
	}
	if state.Cycle == nil || state.Cycle.Plan.CycleID != b.CycleID {
		return errors.New(texts.VFSGCCycleInactive)
	}
	switch command {
	case model.IPCVFSVerify, model.IPCVFSConsolidate:
		return errors.New(texts.VFSGCCloseThroughCoordinate)
	case model.IPCVFSOp, model.IPCVFSShellPrepare:
		if action == string(OpRead) {
			return nil
		}
		if state.Cycle.Phase != model.GCPhaseCollect {
			return errors.New(texts.VFSGCMutationOutsideCollect)
		}
		author := key
		if b.GateAuthorKey != model.Empty {
			author = b.GateAuthorKey
		}
		if command == model.IPCVFSOp && !slices.Contains(f.scopeLocked(author), path) {
			return errors.New(texts.VFSGCPathOutsideScope)
		}
	}
	return nil
}
