package memory

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
)

// Traceability matrix titles are fixed by the memory skills of qa, tpm and verify (PR-QA-9).
const (
	matrixName       = "Traceability Matrix"
	matrixPrefix     = matrixName + titleSeparator
	matrixRootAuthor = "qa"
)

var matrixColumns = map[string]string{"tpm": "Owning node", "verify": "Evidence"}

// How a column entry is placed in the matrix, as the refusals word it.
func supplementRootHint(own string) string {
	return prompts.Default().MustRender(promptMatrixSupplementHint, map[string]string{prompts.VarOwn: own})
}

func supersedeHeadHint() string {
	return prompts.Default().MustRender(promptMatrixSupersedeHint, nil)
}

func columnOf(title string) string {
	for _, column := range matrixColumns {
		if strings.HasPrefix(title, matrixPrefix) && strings.HasSuffix(title, titleSeparator+column) {
			return column
		}
	}
	return model.Empty
}

func isRootTitle(title string) bool {
	return strings.HasPrefix(title, matrixPrefix) && len(title) > len(matrixPrefix) && columnOf(title) == model.Empty
}

func isMatrixTitle(title string) bool { return strings.HasPrefix(title, matrixName) }

// The root author records the root under its title and never relates it to a column.
func checkRootRecord(title, targetTitle string) error {
	if !isRootTitle(title) {
		return refusePrompt(promptMatrixRootTitle, map[string]string{prompts.VarPrefix: matrixPrefix})
	}
	if columnOf(targetTitle) != model.Empty {
		return refusePrompt(promptMatrixRootDisputes, nil)
	}
	return nil
}

// A matrix column chain starts with the entry that supplements the matrix root and continues with
// the entries that supersede or correct it, whoever wrote them; this finds its start and the root title.
func chainStart(ctx context.Context, tx *sql.Tx, head Described) (Described, error) {
	for {
		i := slices.IndexFunc(head.Outgoing, func(r DescribedRelation) bool {
			return r.Kind == RelationSupersedes || r.Kind == RelationCorrects
		})
		if i < 0 {
			return head, nil
		}
		var err error
		if head, err = describeEntry(ctx, tx, head.Outgoing[i].Entry); err != nil {
			return Described{}, err
		}
	}
}

func columnChain(ctx context.Context, tx *sql.Tx, head Described) (start, root string, ok bool, err error) {
	current, err := chainStart(ctx, tx, head)
	if err != nil {
		return model.Empty, model.Empty, false, err
	}
	i := slices.IndexFunc(current.Outgoing, func(r DescribedRelation) bool { return r.Kind == RelationSupplements })
	if i < 0 {
		return model.Empty, model.Empty, false, nil
	}
	rootEntry, err := describeEntry(ctx, tx, current.Outgoing[i].Entry)
	if err != nil {
		return model.Empty, model.Empty, false, err
	}
	if rootEntry.Exists && isRootTitle(rootEntry.Title) {
		return current.Title, rootEntry.Title, true, nil
	}
	return model.Empty, model.Empty, false, nil
}

// Matrix ownership: only qa creates the root; tpm and verify each keep one column entry that first
// supplements the root and later supersedes the head of its own chain. Disputes stay open to all.
// It returns the title the record carries: a column entry always takes the title its place in the
// matrix fixes, the one value the harness computes, whatever title the author gave.
func checkMatrix(ctx context.Context, tx *sql.Tx, agent string, a RecordArgs) (string, error) {
	relation := a.RelatesTo
	if relation != nil && relation.Relation == RelationDisputes {
		return a.Title, nil
	}
	var target Described
	if relation != nil {
		var err error
		if target, err = describeEntry(ctx, tx, relation.ID); err != nil {
			return model.Empty, err
		}
	}
	targetTitle := model.Empty
	if target.Exists {
		targetTitle = target.Title
	}
	inMatrix, err := touchesMatrix(ctx, tx, a, target)
	if err != nil || !inMatrix {
		return a.Title, err
	}
	own, isColumnAuthor := matrixColumns[agent]
	if agent == matrixRootAuthor {
		return a.Title, checkRootRecord(a.Title, targetTitle)
	}
	if !isColumnAuthor {
		return model.Empty, refusePrompt(promptMatrixNonAuthor, nil)
	}
	if isRootTitle(a.Title) {
		return model.Empty, refusePrompt(promptMatrixOnlyQACreatesRoot, map[string]string{prompts.VarRootAuthor: matrixRootAuthor, prompts.VarOwn: own})
	}
	if relation == nil || !target.Exists {
		return model.Empty, refusePrompt(promptMatrixMissingRelation, map[string]string{prompts.VarOwn: own, prompts.VarSupplementHint: supplementRootHint(own), prompts.VarSupersedeHint: supersedeHeadHint()})
	}
	return expectedColumnTitle(ctx, tx, own, relation, target, targetTitle)
}

// touchesMatrix reports whether a record belongs to the matrix: by its title or its target's, or,
// for a revision, by the target's chain, whose title an external revision may have changed.
func touchesMatrix(ctx context.Context, tx *sql.Tx, a RecordArgs, target Described) (bool, error) {
	if isMatrixTitle(a.Title) || (target.Exists && isMatrixTitle(target.Title)) {
		return true, nil
	}
	if !target.Exists || !revises(a.RelatesTo) {
		return false, nil
	}
	_, _, ok, err := columnChain(ctx, tx, target)
	return ok, err
}

// The title a column entry must carry, from the relation that places it in the matrix.
func expectedColumnTitle(ctx context.Context, tx *sql.Tx, own string, relation *RelatesTo, target Described, targetTitle string) (string, error) {
	if relation.Relation == RelationSupplements {
		if !isRootTitle(targetTitle) {
			return model.Empty, refusePrompt(promptMatrixSupplementsRoot, map[string]string{prompts.VarPrefix: matrixPrefix, prompts.VarSupplementHint: supplementRootHint(own)})
		}
		return targetTitle + titleSeparator + own, nil
	}
	if relation.Relation != RelationSupersedes {
		return model.Empty, refusePrompt(promptMatrixInvalidRelation, nil)
	}
	start, root, ok, err := columnChain(ctx, tx, target)
	if err != nil {
		return model.Empty, err
	}
	if !ok {
		return model.Empty, refusePrompt(promptMatrixNotAChain, map[string]string{prompts.VarSupplementHint: supplementRootHint(own), prompts.VarSupersedeHint: supersedeHeadHint()})
	}
	expected := root + titleSeparator + own
	if start != expected {
		return model.Empty, refusePrompt(promptMatrixWrongColumnOwner, map[string]string{prompts.VarStart: start, prompts.VarExpected: expected})
	}
	return expected, nil
}
