package tui_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rou-cru/takt-ai/takt/tui"
	"github.com/rou-cru/takt-ai/takt/tui/styles"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
)

// kittyGraphics starts any kitty graphics command.
const kittyGraphics = "\x1b_G"

// runOnFiles runs the program on real file streams, quits it from the menu
// and returns what it wrote. TTY_FORCE makes the output pass for a terminal,
// so the reported color profile keeps the logo in color.
func runOnFiles(t *testing.T, logo string) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TAKT_LOGO", logo)
	t.Setenv("TTY_FORCE", "1")
	t.Setenv("COLORTERM", "truecolor")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	t.Cleanup(func() { styles.SetLogoMode(styles.ModeQuadrants); theme.SetMode(theme.DetectMode()) })
	theme.SetMode(theme.ModeColor)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteString("q"); err != nil {
		t.Fatal(err)
	}
	_ = writer.Close()
	path := filepath.Join(t.TempDir(), "screen")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close(); _ = out.Close() })
	if err := tui.Run(reader, out); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// Only real file streams are measured; the override decides here because a
// test has no terminal to answer. The image is stored when the program
// starts and freed before it quits, and only when it is drawn.
func TestRunMeasuresTheLogoModeOnFileStreamsOnly(t *testing.T) {
	t.Cleanup(func() { styles.SetLogoMode(styles.ModeQuadrants); theme.SetMode(theme.DetectMode()) })
	theme.SetMode(theme.ModeColor)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("TAKT_LOGO", "image")

	// A run that cannot probe drops what an earlier run measured.
	styles.SetLogoMode(styles.ModeImage)
	if err := tui.Run(strings.NewReader("q"), &bytes.Buffer{}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if styles.ImageLogo() {
		t.Fatal("non-file streams kept the image logo")
	}

	raw := runOnFiles(t, "image")
	if !styles.ImageLogo() {
		t.Fatal("file streams with the image override did not pick the image logo")
	}
	stored, freed := strings.Index(raw, styles.TransmitLogo()), strings.Index(raw, styles.ForgetLogo())
	if stored < 0 || freed < stored {
		t.Errorf("image logo stored at %d and freed at %d, want stored at the start and freed on quit", stored, freed)
	}

	if raw := runOnFiles(t, "quadrants"); strings.Contains(raw, kittyGraphics) {
		t.Error("quadrants logo sent a graphics command")
	}
}

// imageHome is a home screen whose logo is drawn as an image.
func imageHome(t *testing.T) tui.Model {
	t.Helper()
	t.Cleanup(func() { styles.SetLogoMode(styles.ModeQuadrants); theme.SetMode(theme.DetectMode()) })
	theme.SetMode(theme.ModeColor)
	styles.SetLogoMode(styles.ModeImage)
	return tui.New(t.TempDir())
}

// drain runs cmd and every command it batches, as the program loop would, and
// returns the raw sequences they send to the terminal plus the other messages
// to feed back.
func drain(cmd tea.Cmd) (raw string, later []tea.Msg) {
	if cmd == nil {
		return "", nil
	}
	switch msg := cmd().(type) {
	case tea.RawMsg:
		raw = fmt.Sprint(msg.Msg)
	case tea.BatchMsg:
		for _, inner := range msg {
			r, l := drain(inner)
			raw, later = raw+r, append(later, l...)
		}
	case nil:
	default:
		later = append(later, msg)
	}
	return raw, later
}

type cell struct{ x, y int }

// reservedCells are the cells of the screen the home reserves for the logo.
func reservedCells(content string) map[cell]bool {
	cells := map[cell]bool{}
	for y, line := range strings.Split(content, "\n") {
		plain := ansi.Strip(line)
		for offset, r := range plain {
			if r == styles.LogoCell {
				cells[cell{ansi.StringWidth(plain[:offset]), y}] = true
			}
		}
	}
	return cells
}

var placement = regexp.MustCompile(`\x1b\[(\d+);(\d+)H.*c=(\d+),r=(\d+)`)

// placedCells are the cells the raw output draws the image over; it must be
// the sequence styles.PlaceLogo makes for them.
func placedCells(t *testing.T, raw string) map[cell]bool {
	t.Helper()
	match := placement.FindStringSubmatch(raw)
	if match == nil {
		t.Fatalf("raw output %q places no logo", raw)
	}
	var n [4]int
	for i := range n {
		n[i], _ = strconv.Atoi(match[i+1])
	}
	y, x, cols, rows := n[0]-1, n[1]-1, n[2], n[3]
	if want := styles.PlaceLogo(x, y, cols, rows); raw != want {
		t.Fatalf("raw output %q, want exactly the placement %q", raw, want)
	}
	cells := map[cell]bool{}
	for row := range rows {
		for col := range cols {
			cells[cell{x + col, y + row}] = true
		}
	}
	return cells
}

func sameCells(a, b map[cell]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for c := range a {
		if !b[c] {
			return false
		}
	}
	return true
}

// The home places the image over the cells it reserves, once, and again
// after a resize; leaving the home or reserving no cells hides it.
func TestHomeKeepsTheImageOverItsReservedCells(t *testing.T) {
	app := imageHome(t)
	app, cmd := step(t, app, tea.WindowSizeMsg{Width: 120, Height: 40})
	reserved := reservedCells(app.View().Content)
	if len(reserved) == 0 {
		t.Fatalf("home reserves no logo cells:\n%s", app.View().Content)
	}
	raw, later := drain(cmd)
	if !sameCells(placedCells(t, raw), reserved) || len(later) != 1 {
		t.Fatalf("resize sent %q and scheduled %d refresh(es), want the placement over the reserved cells and a refresh", raw, len(later))
	}

	moved, cmd := step(t, app, tea.KeyPressMsg{Code: 'j', Text: "j"})
	if raw, _ := drain(cmd); raw != "" {
		t.Errorf("moving the cursor re-placed the unmoved logo: %q", raw)
	}
	if !sameCells(reservedCells(moved.View().Content), reserved) {
		t.Error("moving the cursor moved the reserved cells")
	}

	_, cmd = step(t, moved, later[0])
	if raw, _ := drain(cmd); !sameCells(placedCells(t, raw), reserved) {
		t.Errorf("refresh sent %q, want the placement again", raw)
	}

	smaller, cmd := step(t, moved, tea.WindowSizeMsg{Width: 30, Height: 8})
	if raw, _ := drain(cmd); !strings.Contains(raw, styles.HideLogo()) || len(reservedCells(smaller.View().Content)) != 0 {
		t.Errorf("a terminal with no room for the logo sent %q, want the logo hidden", raw)
	}

	app = step1(t, moved, tea.KeyPressMsg{Code: 'k', Text: "k"})
	app, cmd = step(t, app, keyEnter)
	if app.CurrentRoute() != tui.RouteInstall {
		t.Fatal("enter on the first item did not open a flow")
	}
	if raw, _ := drain(cmd); !strings.Contains(raw, styles.HideLogo()) {
		t.Errorf("opening a flow sent %q, want the logo hidden", raw)
	}
}
