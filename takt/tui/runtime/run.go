package runtime

import (
	"slices"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/model"
	"github.com/rou-cru/takt-ai/takt/tui/ui"
)

// Run is one screen's action state: the pending request, its spinner, and the cancel flag.
type Run struct {
	// Request is the in-flight action; screens read it back after End, e.g.
	// to name the affected targets in the result view.
	Request ActionRequest
	// CancelRequested marks a cancellation asked while the action runs.
	CancelRequested bool
	spin            ui.Spinner
	progress        ui.Progress
	busy            bool
}

// NewRun returns a Run ready to start an action.
func NewRun() Run { return Run{spin: ui.NewSpinner()} }

// Runner is a flow with an in-flight action.
type Runner interface {
	// Run exposes the flow's action state.
	Run() Run
}

// Start marks request as running until its result arrives.
func (r Run) Start(request ActionRequest) Run {
	r.Request = request
	r.busy = true
	r.CancelRequested = false
	r.progress = ui.Progress{}
	return r
}

// Handle absorbs the messages this run owns: a cancellation, a spinner tick,
// and progress for its own request. handled is false for anything else.
func (r Run) Handle(msg tea.Msg) (Run, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case CancelRequest:
		if r.busy && msg.ID == r.Request.ID {
			r.CancelRequested = true
		}
		return r, nil, true
	case spinner.TickMsg:
		if !r.busy {
			return r, nil, true
		}
		var cmd tea.Cmd
		r.spin, cmd = r.spin.Update(msg)
		return r, cmd, true
	case ActionProgressMsg:
		if !r.busy || msg.Request.ID != r.Request.ID || msg.Request.Action != r.Request.Action {
			return r, nil, false
		}
		event := msg.Progress
		// A new message closes the current phase.
		if event.Message != r.progress.Message && r.progress.Message != model.Empty {
			r.progress.Done = append(slices.Clone(r.progress.Done), r.progress.Message)
		}
		r.progress.Message = event.Message
		r.progress.Completed, r.progress.Total = 0, 0
		if event.Total > 0 {
			r.progress.Completed, r.progress.Total = event.Completed, event.Total
		}
		r.progress.Current = event.Path
		return r, nil, true
	}
	return r, nil, false
}

// Result reports msg when it answers the running request.
func (r Run) Result(msg ActionResultMsg) (ActionResultMsg, bool) {
	if !r.busy || msg.Request.ID != r.Request.ID || msg.Request.Action != r.Request.Action {
		return ActionResultMsg{}, false
	}
	return msg, true
}

// End clears the running flags once the result was consumed.
func (r Run) End() Run {
	r.busy = false
	r.CancelRequested = false
	return r
}

// Busy reports that an action is running.
func (r Run) Busy() bool { return r.busy }

// SpinView renders the current spinner frame.
func (r Run) SpinView() string { return r.spin.View() }

// ProgressView returns the current progress snapshot for a busy screen.
func (r Run) ProgressView() ui.Progress { return r.progress }

// BusyView is the body and footer a flow shows while its action runs.
func (r Run) BusyView(operation string) (body, footer string) {
	return ui.Busy(operation, r.SpinView(), r.ProgressView()), ui.BusyFooter(r.CancelRequested)
}
