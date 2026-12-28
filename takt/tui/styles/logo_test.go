package styles_test

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/rou-cru/takt-ai/takt/tui/styles"
	"github.com/rou-cru/takt-ai/takt/tui/theme"
)

// drawIn draws the logo in the given palette mode and logo mode until the
// test ends.
func drawIn(t *testing.T, palette theme.Mode, logo styles.LogoMode) {
	t.Helper()
	t.Cleanup(func() { styles.SetLogoMode(styles.ModeQuadrants); theme.SetMode(theme.DetectMode()) })
	theme.SetMode(palette)
	styles.SetLogoMode(logo)
}

// variants are the logos Logo draws in the current mode, largest first, found
// by shrinking the height they may use in a room as wide as can be.
func variants() []string {
	var found []string
	for height := 200; height > 0; height-- {
		if logo := styles.Logo(1000, height); logo != "" && (len(found) == 0 || found[len(found)-1] != logo) {
			found = append(found, logo)
		}
	}
	return found
}

func size(logo string) (width, height int) { return lipgloss.Width(logo), lipgloss.Height(logo) }

const (
	maxWidth  = 40
	maxHeight = 20
)

func TestLogoDrawsTheLargestVariantThatFits(t *testing.T) {
	drawIn(t, theme.ModeColor, styles.ModeQuadrants)
	all := variants()
	if len(all) < 2 {
		t.Fatalf("Logo has %d variant(s), want a range of sizes", len(all))
	}
	for width := range maxWidth {
		for height := range maxHeight {
			want := ""
			for _, variant := range all {
				if w, h := size(variant); w <= width && h <= height {
					want = variant
					break
				}
			}
			if got := styles.Logo(width, height); got != want {
				t.Fatalf("Logo(%d, %d) = %q, want the largest variant that fits %q", width, height, got, want)
			}
		}
	}
}

// Every variant is rectangular and twice as wide as tall, so the ring stays
// round and the home can center the mark.
func TestVariantsAreRoundAndRectangular(t *testing.T) {
	for name, palette := range map[string]theme.Mode{"braille": theme.ModeMono, "quadrants": theme.ModeColor} {
		drawIn(t, palette, styles.ModeQuadrants)
		for _, variant := range variants() {
			width, height := size(variant)
			if width != 2*height {
				t.Errorf("%s: %d rows are %d cells wide, want %d", name, height, width, 2*height)
			}
			for row, line := range strings.Split(variant, "\n") {
				if got := lipgloss.Width(line); got != width {
					t.Errorf("%s %d rows: row %d is %d cells, want %d", name, height, row, got, width)
				}
			}
		}
	}
}

func TestLogoIsDrawnWithQuadrantsInColor(t *testing.T) {
	drawIn(t, theme.ModeColor, styles.ModeQuadrants)
	logo := styles.Logo(maxWidth, maxHeight)
	if logo == ansi.Strip(logo) {
		t.Error("the color logo carries no styling")
	}
	for _, r := range ansi.Strip(logo) {
		if r != ' ' && r != '\n' && (r < '\u2580' || r > '\u259f') {
			t.Fatalf("the color logo draws %q, want quadrant blocks", r)
		}
	}
}

// As an image, the logo reserves the cells of the variant that fits, for the
// caller to place the image over.
func TestLogoReservesCellsForTheImage(t *testing.T) {
	drawIn(t, theme.ModeColor, styles.ModeQuadrants)
	fits := map[[2]int][2]int{}
	for width := range maxWidth {
		for height := range maxHeight {
			w, h := size(styles.Logo(width, height))
			fits[[2]int{width, height}] = [2]int{w, h}
		}
	}

	styles.SetLogoMode(styles.ModeImage)
	if !styles.ImageLogo() {
		t.Fatal("ImageLogo() = false in image mode")
	}
	for budget, want := range fits {
		logo := styles.Logo(budget[0], budget[1])
		if want == [2]int{} {
			if logo != "" {
				t.Fatalf("Logo(%d, %d) = %q, want no logo", budget[0], budget[1], logo)
			}
			continue
		}
		if reserved := strings.Repeat(strings.Repeat(string(styles.LogoCell), want[0])+"\n", want[1]); logo+"\n" != reserved {
			t.Fatalf("Logo(%d, %d) = %q, want a %d×%d reserved block", budget[0], budget[1], logo, want[0], want[1])
		}
	}
}

func TestLogoKeepsBrailleMarkInMono(t *testing.T) {
	drawIn(t, theme.ModeMono, styles.ModeImage)
	if styles.ImageLogo() {
		t.Error("ImageLogo() = true in mono")
	}
	logo := styles.Logo(maxWidth, maxHeight)
	if logo == "" {
		t.Fatal("Logo() in mono drew nothing")
	}
	// Monochrome emits no ANSI: the Braille shape alone carries the mark.
	if logo != ansi.Strip(logo) {
		t.Errorf("Logo() in mono = %q, want no styling", logo)
	}
	for _, r := range logo {
		if r != '\n' && (r < '\u2800' || r > '\u28ff') {
			t.Fatalf("Logo() in mono draws %q, want Braille", r)
		}
	}
}
