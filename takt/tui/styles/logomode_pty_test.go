package styles_test

import (
	"bytes"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/rou-cru/takt-ai/takt/tui/styles"
)

// graphicsProbe is the query ProbeLogoMode writes: a kitty graphics query,
// then the device-attributes query every terminal answers.
const graphicsProbe = "\x1b_Gi=31,s=1,v=1,a=q,t=d,f=24;AAAA\x1b\\\x1b[c"

// graphicsReply is a terminal's answer that accepts graphics, and da1 one
// that only reports its device attributes, which every terminal sends.
const (
	graphicsReply = "\x1b_Gi=31;OK\x1b\\"
	da1           = "\x1b[?62;22c"
)

// openPTY opens a pseudo-terminal pair, so ProbeLogoMode runs against a real
// terminal device whose other end the test drives.
func openPTY(t *testing.T) (controller, terminal *os.File) {
	t.Helper()
	controller, terminal, err := pty.Open()
	if err != nil {
		t.Skipf("no pseudo-terminals here: %v", err)
	}
	t.Cleanup(func() { _ = controller.Close(); _ = terminal.Close() })
	return controller, terminal
}

// answerProbe plays the terminal: it waits for the device-attributes query
// and answers with reply, never when reply is empty, and hangs up instead
// when hangUp is set.
func answerProbe(controller *os.File, reply string, hangUp bool) <-chan string {
	written := make(chan string, 1)
	go func() {
		var seen bytes.Buffer
		chunk := make([]byte, 64)
		for !bytes.HasSuffix(seen.Bytes(), []byte("\x1b[c")) {
			n, err := controller.Read(chunk)
			if err != nil {
				written <- seen.String()
				return
			}
			seen.Write(chunk[:n])
		}
		if reply != "" {
			_, _ = controller.WriteString(reply)
		}
		if hangUp {
			_ = controller.Close()
		}
		written <- seen.String()
	}()
	return written
}

func TestProbeLogoModeMeasuresARealTerminal(t *testing.T) {
	t.Setenv(logoModeEnv, "")
	for _, check := range []struct {
		name, reply string
		hangUp      bool
		want        styles.LogoMode
	}{
		{"graphics accepted", graphicsReply + da1, false, styles.ModeImage},
		{"typed input before the replies", "q" + graphicsReply + da1, false, styles.ModeImage},
		{"graphics refused", "\x1b_Gi=31;ENOTSUPPORTED:no\x1b\\" + da1, false, styles.ModeQuadrants},
		{"device attributes only", da1, false, styles.ModeQuadrants},
		{"graphics accepted, no device attributes", graphicsReply, false, styles.ModeQuadrants},
		{"garbage", "ccc\x1b[12R", false, styles.ModeQuadrants},
		{"closed input", "", true, styles.ModeQuadrants},
		{"no answer", "", false, styles.ModeQuadrants},
	} {
		controller, terminal := openPTY(t)
		written := answerProbe(controller, check.reply, check.hangUp)
		if got := styles.ProbeLogoMode(terminal, terminal); got != check.want {
			t.Errorf("%s: ProbeLogoMode() = %q, want %q", check.name, got, check.want)
		}
		if probe := <-written; !strings.Contains(probe, graphicsProbe) {
			t.Errorf("%s: terminal received %q, want the graphics probe", check.name, probe)
		}
	}
}

// A terminal that refuses the probe is never taken for one that draws
// images, even when its reply is already on the way.
func TestProbeLogoModeKeepsQuadrantsWhenTheProbeCannotBeWritten(t *testing.T) {
	t.Setenv(logoModeEnv, "")
	controller, terminal := openPTY(t)
	// The same terminal opened read-only is still a terminal but takes no writes.
	readOnly, err := os.OpenFile(terminal.Name(), os.O_RDONLY|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open read-only terminal: %v", err)
	}
	t.Cleanup(func() { _ = readOnly.Close() })
	reply := time.AfterFunc(20*time.Millisecond, func() { _, _ = controller.WriteString(graphicsReply + da1) })
	t.Cleanup(func() { reply.Stop() })
	if got := styles.ProbeLogoMode(terminal, readOnly); got != styles.ModeQuadrants {
		t.Errorf("ProbeLogoMode() with a failed write = %q, want quadrants", got)
	}
}
