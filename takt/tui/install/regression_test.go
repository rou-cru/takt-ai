package install_test

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/rou-cru/takt-ai/takt/tui/runtime"
)

func TestLongErrorsStayReachable(t *testing.T) {
	m, request := busyModel(t, t.TempDir())
	m = update(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	m = update(t, m, runtime.ActionResultMsg{Request: request, Err: fmt.Errorf("%s END-OF-ERROR", strings.Repeat("long error ", 400))})
	for range 30 {
		m = update(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	if !strings.Contains(m.View().Content, "END-OF-ERROR") {
		t.Fatal("error details are inaccessible")
	}
}
