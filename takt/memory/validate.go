package memory

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/prompts"
	"github.com/rou-cru/takt-ai/takt/texts"
)

// Rule is what one harness path demands of the entries an argument names:
// existing and current everywhere, and WrittenBy only when set.
type Rule struct {
	// WrittenBy is the exact host session that must have written every entry.
	WrittenBy string
}

// ErrMissingEntries marks a refusal of IDs that name no entry: only those IDs
// need correcting; any other Current error leaves the IDs valid to retry.
var ErrMissingEntries = errors.New(texts.MemoryMissingEntries)

// Current carries each entry ID forward to the current version of its chain. heads is aligned
// with ids; described holds each distinct head once, in first-seen order. Only an ID that does
// not exist is refused.
func Current(ctx context.Context, a *Admin, ids []int64) (heads []int64, described DescribeResult, err error) {
	res, err := a.Describe(ctx, DescribeInput{IDs: append([]int64{}, ids...)})
	if err != nil {
		return nil, res, err
	}
	reg := prompts.Default()
	var missing []string
	var distinct []int64
	for _, d := range res.Entries {
		if !d.Exists {
			missing = append(missing, reg.MustRender(promptEntryMissing, map[string]string{
				prompts.VarID: strconv.FormatInt(d.ID, 10),
			}))
			continue
		}
		heads = append(heads, d.CurrentVersion)
		if !slices.Contains(distinct, d.CurrentVersion) {
			distinct = append(distinct, d.CurrentVersion)
		}
	}
	if len(missing) > 0 {
		return nil, res, fmt.Errorf(texts.ErrorDetailFmt, ErrMissingEntries, strings.Join(missing, texts.ProblemListSep))
	}
	if slices.Equal(distinct, ids) {
		return heads, res, nil
	}
	if described, err = a.Describe(ctx, DescribeInput{IDs: distinct}); err != nil {
		return nil, described, err
	}
	for _, d := range described.Entries {
		if d.CurrentVersion != d.ID {
			return nil, described, errors.New(reg.MustRender(promptEntrySupersededDuringResolution, map[string]string{
				prompts.VarID: strconv.FormatInt(d.ID, 10),
			}))
		}
	}
	return heads, described, nil
}

// Validate is the single validator of the harness: one describe call checks every ID
// against rule and refuses with one message that names each failing entry and its correction. It
// returns the describe result even when it refuses.
func Validate(ctx context.Context, a *Admin, ids []int64, rule Rule) (DescribeResult, error) {
	res, err := a.Describe(ctx, DescribeInput{IDs: append([]int64{}, ids...)})
	if err != nil {
		return res, err
	}
	reg := prompts.Default()
	var problems []string
	for _, d := range res.Entries {
		switch {
		case !d.Exists:
			problems = append(problems, reg.MustRender(promptEntryMissing, map[string]string{
				prompts.VarID: strconv.FormatInt(d.ID, 10),
			}))
		case rule.WrittenBy != model.Empty && d.WriterHostSession != rule.WrittenBy:
			problems = append(problems, reg.MustRender(promptEntryWrongSession, map[string]string{
				prompts.VarID: strconv.FormatInt(d.ID, 10),
			}))
		case d.CurrentVersion != d.ID:
			problems = append(problems, reg.MustRender(promptEntrySuperseded, map[string]string{
				prompts.VarID:        strconv.FormatInt(d.ID, 10),
				prompts.VarCurrentID: strconv.FormatInt(d.CurrentVersion, 10),
			}))
		}
	}
	if len(problems) > 0 {
		return res, errors.New(reg.MustRender(promptEntriesRefused, map[string]string{
			prompts.VarProblems: strings.Join(problems, texts.ProblemListSep),
		}))
	}
	return res, nil
}
