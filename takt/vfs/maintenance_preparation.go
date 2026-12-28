package vfs

import (
	"fmt"
	"maps"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// PrepareMaintenance reserves the collector scope and independent verifier
// together. A failure cannot leave just one lane's reservation behind. Each
// lane carries the attempt the execution history issued when it attached.
func (f *FS) PrepareMaintenance(author, verifier Identity, scope []string) (authorKey, verifierKey BindingKey, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err = f.readyLocked(); err != nil {
		return model.Empty, model.Empty, err
	}
	if author.AttemptID == model.Empty || verifier.AttemptID == model.Empty {
		return model.Empty, model.Empty, fmt.Errorf(texts.VFSGCLaneNoAttemptFmt, ErrIdentity)
	}
	bindings, staged, owners := maps.Clone(f.bindings), maps.Clone(f.staged), maps.Clone(f.owners)
	authorKey, err = f.bindLocked(author, scope)
	if err == nil {
		verifierKey, err = f.assignVerifierLocked(verifier, authorKey)
	}
	if err != nil {
		f.bindings, f.staged, f.owners = bindings, staged, owners
		return model.Empty, model.Empty, err
	}
	f.finishLocked(&err)
	return authorKey, verifierKey, err
}
