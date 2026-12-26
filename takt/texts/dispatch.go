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

// Dispatch protocol wraps: a unit-name refusal and the crew catalog load.
const (
	DispatchWrapFmt            = "dispatch: %w"
	DispatchLoadCrewCatalogFmt = "load crew catalog: %w"
)

// Dispatch admission, lifecycle and contest errors.
const (
	DispatchIdentityRequired        = "dispatch: identity required"
	DispatchContestIdentityRequired = "dispatch: contest identity required"
	DispatchLaunchNotInFlight       = "dispatch: launch requires an admitted unit in flight"
	DispatchNothingUncertain        = "dispatch: nothing uncertain to reconcile"
)

// Plan commitment and revision errors.
const (
	DispatchCommitIncomplete          = "dispatch: a commitment records an identified baseline version and its work"
	DispatchPrerequisiteCycle         = "dispatch: committed prerequisites form a cycle"
	DispatchUnitIncomplete            = "dispatch: every committed unit needs an identity and a contract"
	DispatchDuplicateIdentityFmt      = "dispatch: duplicate identity in commitment: %s"
	DispatchUnknownPrerequisiteFmt    = "dispatch: unknown prerequisite identity: %s"
	DispatchRevisionIncomplete        = "dispatch: a revision identifies its session, expected base version and new version"
	DispatchStaleBaseVersion          = "dispatch: revision declares a stale base version"
	DispatchAddedAndWithdrawnFmt      = "dispatch: %s is both added and withdrawn in one revision"
	DispatchWithdrawNotPlannedFmt     = "dispatch: %s is not planned; only still-planned work may be withdrawn"
	DispatchPrerequisiteNotSettledFmt = "dispatch: %s depends on %s, which is withdrawn or not settled; a new declaration depends only on planned or settled work"
	DispatchQARoundIncomplete         = "dispatch: qa_round requires a stable acceptance objective and authoring units"
	DispatchQARoundUnitsInvalid       = "dispatch: qa_round units must be distinct and nonempty"
	DispatchQARoundUnitMemberFmt      = "dispatch: qa_round unit %q already belongs to round %s; membership is immutable"
)

// Dispatch command flags, request and control errors of `takt-ai dispatch`.
const (
	DispatchFlagsRequired            = "dispatch: --workspace --request required"
	DispatchNotDispatchActionFmt     = "dispatch: %q is not a dispatch action; a GC cycle action goes through `takt-ai gc coordinate`"
	DispatchUnknownActionFmt         = "dispatch: unknown action %q"
	DispatchAwaitChildQuiescent      = "dispatch: await native child idle or deletion"
	DispatchStopRequiresCancellation = "dispatch: interrupt and abandonment require pending cancellation"
	DispatchLeaseOwnerRequired       = "dispatch: owner is required: a lease names the harness instance that holds it"
)
