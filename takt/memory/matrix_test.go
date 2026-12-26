package memory_test

import (
	"context"
	"testing"

	"github.com/rou-cru/takt-ai/takt/memory"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

const matrixRoot = "Traceability Matrix: ship it"

func TestTraceabilityMatrixOwnership(t *testing.T) {
	s := openStore(t)
	for _, agent := range []string{"qa", "tpm", "verify", "dev"} {
		bind(t, s, agent, agent, agent)
	}
	var last int64
	record := func(title string, r *memory.RelatesTo) memory.RecordArgs {
		a := obs(title)
		a.RelatesTo = r
		return a
	}
	accepted := func(agent, title string, r *memory.RelatesTo) int64 {
		t.Helper()
		last = mustRecord(t, s, crew(agent), record(title, r)).ID
		return last
	}
	refused := func(id memory.Identity, title string, r *memory.RelatesTo, refusalID string, vars map[string]string) {
		t.Helper()
		_, err := s.Record(context.Background(), id, record(title, r))
		if want := prompts.Default().MustRender(refusalID, vars); err == nil || err.Error() != want {
			t.Fatalf("%s: want refusal %q, got %v", refusalID, want, err)
		}
		if d, err := s.Describe(context.Background(), []int64{last + 1}); err != nil || d.Entries[0].Exists {
			t.Fatalf("%s: a refused record wrote an entry (%v)", refusalID, err)
		}
	}
	supplementHint := func(own string) string {
		return prompts.Default().MustRender("refusal.memory.matrix_supplement_hint", map[string]string{"own": own})
	}
	supersedeHint := prompts.Default().MustRender("refusal.memory.matrix_supersede_hint", nil)
	prefix := map[string]string{"prefix": "Traceability Matrix: "}

	// Only qa creates the root, titled with its objective.
	root := accepted("qa", matrixRoot, nil)
	other := accepted("dev", "an unrelated fact", nil)
	refused(crew("tpm"), matrixRoot, nil, "refusal.memory.matrix_only_qa_creates_root", map[string]string{"root_author": "qa", "own": "Owning node"})
	refused(crew("qa"), "Traceability Matrix", nil, "refusal.memory.matrix_root_title", prefix)
	refused(crew("dev"), matrixRoot, nil, "refusal.memory.matrix_non_author", nil)

	// A column's first version supplements the root.
	tpmTitle, verifyTitle := matrixRoot+": Owning node", matrixRoot+": Evidence"
	refused(crew("tpm"), tpmTitle, nil, "refusal.memory.matrix_missing_relation",
		map[string]string{"own": "Owning node", "supplement_hint": supplementHint("Owning node"), "supersede_hint": supersedeHint})
	refused(crew("tpm"), tpmTitle, rel(root, memory.RelationExceptionTo), "refusal.memory.matrix_invalid_relation", nil)
	refused(crew("tpm"), tpmTitle, rel(other, memory.RelationSupplements), "refusal.memory.matrix_supplements_root",
		map[string]string{"prefix": "Traceability Matrix: ", "supplement_hint": supplementHint("Owning node")})
	// The harness computes the column's title: whatever the author gave, the entry takes the one
	// its place fixes, the result reports it and the output tells the author.
	tpmResult := mustRecord(t, s, crew("tpm"), record("Owning node", rel(root, memory.RelationSupplements)))
	verifyResult := mustRecord(t, s, crew("verify"), record(tpmTitle, rel(root, memory.RelationSupplements)))
	tpm1, verify1, last := tpmResult.ID, verifyResult.ID, verifyResult.ID
	for result, want := range map[memory.RecordResult]string{tpmResult: tpmTitle, verifyResult: verifyTitle} {
		if !result.Retitled || result.Title != want {
			t.Fatalf("column record = %+v, want it retitled to %q", result, want)
		}
		d, err := s.Describe(context.Background(), []int64{result.ID})
		if err != nil || d.Entries[0].Title != want {
			t.Fatalf("stored title of #%d = %+v (%v), want %q", result.ID, d.Entries, err, want)
		}
	}
	if got := mustRecord(t, s, crew("qa"), record(matrixRoot+" two", nil)); got.Retitled || got.Title != matrixRoot+" two" {
		t.Fatalf("a record that names its own title = %+v, want it kept", got)
	}
	last++
	refused(crew("qa"), matrixRoot+" again", rel(tpm1, memory.RelationSupplements), "refusal.memory.matrix_root_disputes", nil)

	// A later version supersedes the head of its own chain, never another column's or a non-chain entry.
	refused(crew("tpm"), tpmTitle, rel(verify1, memory.RelationSupersedes), "refusal.memory.matrix_wrong_column_owner",
		map[string]string{"start": verifyTitle, "expected": tpmTitle})
	refused(crew("tpm"), tpmTitle, rel(other, memory.RelationSupersedes), "refusal.memory.matrix_not_a_chain",
		map[string]string{"supplement_hint": supplementHint("Owning node"), "supersede_hint": supersedeHint})
	tpm2 := accepted("tpm", tpmTitle, rel(tpm1, memory.RelationSupersedes))
	tpm3 := accepted("tpm", tpmTitle, rel(tpm2, memory.RelationSupersedes))

	// The chain, not the title, keeps an entry in the matrix: a column head an external principal
	// revised under another title still binds the crew to the column's owner and title.
	byHand := mustRecord(t, s, external("ws"), record("revised by hand", rel(tpm3, memory.RelationSupersedes))).ID
	last = byHand
	refused(crew("dev"), "my own version", rel(byHand, memory.RelationSupersedes), "refusal.memory.matrix_non_author", nil)
	refused(crew("verify"), "my own version", rel(byHand, memory.RelationSupersedes), "refusal.memory.matrix_wrong_column_owner",
		map[string]string{"start": tpmTitle, "expected": verifyTitle})
	if got := mustRecord(t, s, crew("tpm"), record("next", rel(byHand, memory.RelationSupersedes))); got.Title != tpmTitle {
		t.Fatalf("tpm revising its column after an external revision = %+v, want title %q", got, tpmTitle)
	}

	// A dispute and an unrelated record stay open to any author; the rule binds the crew only.
	accepted("dev", "the matrix is wrong", rel(tpm1, memory.RelationDisputes))
	accepted("dev", "a note", rel(other, memory.RelationSupplements))
	mustRecord(t, s, external("ws"), record(matrixRoot, nil))
}

// TestBindChecksTheMatrixBeforeAGrant expects bind to answer the title a matrix record will carry
// before the user approves it, and to refuse a grant the matrix refuses without keeping any grant.
func TestBindChecksTheMatrixBeforeAGrant(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	bind(t, s, "qa", "qa", "qa")
	root := mustRecord(t, s, crew("qa"), obs(matrixRoot)).ID
	column := obs("Owning node")
	column.UserOrder = true
	column.RelatesTo = rel(root, memory.RelationSupplements)
	res, err := s.Bind(ctx, memory.BindArgs{HostSession: "tpm", Agent: "tpm", ClaimedRoot: "tpm", Workspace: "ws", Record: &column})
	if err != nil || res.Title != matrixRoot+": Owning node" {
		t.Fatalf("bind with a column record = %+v, %v; want its resolved title", res, err)
	}
	valid := obs("an approved order")
	valid.UserOrder = true
	invalid := obs(matrixRoot)
	invalid.UserOrder = true
	want := prompts.Default().MustRender("refusal.memory.matrix_only_qa_creates_root", map[string]string{"root_author": "qa", "own": "Owning node"})
	for _, a := range []memory.BindArgs{
		{HostSession: "tpm", Agent: "tpm", ClaimedRoot: "tpm", Workspace: "ws", Record: &invalid},
		{HostSession: "tpm", Agent: "tpm", ClaimedRoot: "tpm", Workspace: "ws", Grants: []memory.RecordArgs{valid, invalid}},
	} {
		if _, err := s.Bind(ctx, a); err == nil || err.Error() != want {
			t.Fatalf("bind %+v = %v, want refusal %q", a, err, want)
		}
	}
	// The refused bind kept no grant, not even the valid one it carried.
	refusal(t, s, crew("tpm"), valid, "confirmation")
}
