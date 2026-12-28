// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

package main_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Palette hexes the generated datasets and the installer mark must use.
const (
	hexBlack, hexOuterBand, hexInnerRing, hexBody, hexChest = "#0e0e10", "#282d55", "#354276", "#f3efee", "#b8c4d0"
)

// Near-palette interior colors a source image may carry.
var (
	nearBlack = color.NRGBA{R: 0x10, G: 0x10, B: 0x10, A: 255}
	nearBody  = color.NRGBA{R: 0xf0, G: 0xf0, B: 0xf0, A: 255}
	nearChest = color.NRGBA{R: 0xb3, G: 0xbd, B: 0xc9, A: 255}
)

// A 1000 px source is cropped to the 946 px that hold the outer band, starting
// at offset 27, then split into boxes: one grid of boxes per generated output.
const (
	sourceSide, cropSide, cropOrigin = 1000, 946, 27
	logoImageSide                    = 512
	installerRows                    = 14
)

var (
	brailleBoxes   = image.Pt(64, 64) // 16-row Braille variant: 2x4 boxes per cell
	quadrantBoxes  = image.Pt(64, 32) // 16-row quadrant variant: 2x2 boxes per cell
	halfBlockBoxes = image.Pt(28, 28) // installer mark: 1x2 boxes per cell
)

// binaryDir holds the binary built for this test run; TestMain removes it.
var binaryDir string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "generate-logo")
	if err != nil {
		panic(err)
	}
	binaryDir = dir
	code := 1
	if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, "generate-logo"), ".").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build: %v\n%s", err, out)
	} else {
		code = m.Run()
	}
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestRunWritesEveryLogoDataset(t *testing.T) {
	root := t.TempDir()
	input := filepath.Join(root, "source.png")
	writePNG(t, input, solid(color.NRGBA{R: 40, G: 45, B: 85, A: 255}))
	mono := filepath.Join(root, "mono", "logo.go")
	blocks := filepath.Join(root, "blocks", "logo.go")
	mark := filepath.Join(root, "image", "logo.png")
	installer := filepath.Join(root, "install.sh")
	if err := os.WriteFile(installer, []byte("before\n"+installerBegin+"\nold\n"+installerEnd+"\nafter\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := run(t, "-input", input, "-output", mono, "-blocks-output", blocks, "-image-output", mark, "-installer", installer)
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("exit %d, stdout %q, stderr %q; want a silent success", code, stdout, stderr)
	}
	for path, name := range map[string]string{mono: "generatedLogoBraille", blocks: "generatedLogoQuadrants"} {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read generated file %s: %v", path, err)
		}
		if !strings.Contains(string(content), "var "+name+" = [][][]logoSpan{") {
			t.Errorf("generated file %s does not declare %s", path, name)
		}
	}
	if size := readPNG(t, mark).Bounds().Size(); size != image.Pt(logoImageSide, logoImageSide) {
		t.Errorf("generated image size = %v, want %dx%[2]d", size, logoImageSide)
	}
	embedded, err := os.ReadFile(installer)
	if err != nil {
		t.Fatal(err)
	}
	got := string(embedded)
	if !strings.HasPrefix(got, "before\n") || !strings.HasSuffix(got, "after\n") || strings.Contains(got, "\nold\n") || !strings.Contains(got, "print_logo() {") {
		t.Errorf("installer mark not embedded between the markers:\n%s", got)
	}
	if rows := strings.Count(got, "printf '%b\\n'"); rows != installerRows {
		t.Errorf("installer mark has %d rows, want %d", rows, installerRows)
	}
}

func TestRunFailsBeforeWritingBadOutput(t *testing.T) {
	root := t.TempDir()
	invalid := filepath.Join(root, "invalid.png")
	if err := os.WriteFile(invalid, []byte("not a PNG"), 0o600); err != nil {
		t.Fatal(err)
	}
	nonSquare := filepath.Join(root, "wide.png")
	writePNG(t, nonSquare, image.NewNRGBA(image.Rect(0, 0, 4, 3)))
	square := filepath.Join(root, "square.png")
	writePNG(t, square, solid(nearBody))
	noMarkers := filepath.Join(root, "install.sh")
	if err := os.WriteFile(noMarkers, []byte("echo hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("file"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
		// clean means the failure must leave the dataset outputs unwritten.
		clean bool
	}{
		{"no input", nil, "generate-logo: -input is required\n", true},
		{"missing input", []string{"-input", filepath.Join(root, "missing.png")}, "no such file", true},
		{"invalid PNG", []string{"-input", invalid}, "decode PNG", true},
		{"non-square", []string{"-input", nonSquare}, "input image must be square, got 4x3", true},
		{"installer without markers", []string{"-input", square, "-installer", noMarkers}, noMarkers + " lacks the generated-logo markers", false},
		{"output below a file", []string{"-input", square, "-output", filepath.Join(file, "logo.go")}, "not a directory", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			mono := filepath.Join(t.TempDir(), "logo.go")
			args := slices.Concat([]string{"-output", mono, "-blocks-output", filepath.Join(filepath.Dir(mono), "blocks.go"), "-image-output", filepath.Join(filepath.Dir(mono), "logo.png")}, c.args)
			stdout, stderr, code := run(t, args...)
			if code != 1 || stdout != "" || !strings.HasPrefix(stderr, "generate-logo: ") || !strings.Contains(stderr, c.want) {
				t.Errorf("exit %d, stdout %q, stderr %q; want exit 1 and stderr containing %q", code, stdout, stderr, c.want)
			}
			if _, err := os.Stat(mono); c.clean && err == nil {
				t.Errorf("%s was written despite the failure", mono)
			}
		})
	}
}

// The rings come from geometry, so even a flat source shows them in order,
// and everything beyond the outer band stays clear.
func TestRunDrawsRingsAroundInterior(t *testing.T) {
	out := generate(t, solid(nearBody))
	var inks []string
	for _, c := range out.quadrants[0][8] {
		for _, hex := range []string{c.fg, c.bg} {
			if hex != "" && !slices.Contains(inks[max(0, len(inks)-1):], hex) {
				inks = append(inks, hex)
			}
		}
	}
	if want := []string{hexOuterBand, hexBlack, hexInnerRing, hexBody, hexInnerRing, hexBlack, hexOuterBand}; !slices.Equal(inks, want) {
		t.Errorf("inks across the middle row = %v, want %v", inks, want)
	}
	if corner := out.quadrants[0][0][0]; corner != (cell{glyph: " "}) {
		t.Errorf("corner cell = %+v, want clear", corner)
	}
}

// Each interior pixel takes the nearest palette ink.
func TestRunReducesInteriorToNearestInk(t *testing.T) {
	img := solid(nearBody)
	for _, stripe := range []struct {
		first int
		color color.NRGBA
	}{{8, nearBlack}, {12, nearBody}, {16, nearChest}} {
		for bx := stripe.first; bx < stripe.first+4; bx++ {
			for by := range halfBlockBoxes.Y {
				paintBox(img, halfBlockBoxes, bx, by, stripe.color)
			}
		}
	}
	row := generate(t, img).installer[installerRows/2]
	for bx, want := range map[int]string{8: hexBlack, 11: hexBlack, 12: hexBody, 15: hexBody, 16: hexChest, 19: hexChest} {
		if got := row[bx]; got != (cell{glyph: "█", fg: want}) {
			t.Errorf("cell %d = %+v, want a full block of %s", bx, got, want)
		}
	}
}

// A dark minority still wins its box, so thin dark features survive
// downsampling; a smaller one does not.
func TestRunFavorsDarkFeaturesWhenDownsampling(t *testing.T) {
	img := solid(nearBody)
	for _, stripe := range []struct {
		box      int
		fraction float64
	}{{10, 0.45}, {12, 0.32}} {
		for by := 2 * (installerRows / 2); by < 2*(installerRows/2)+2; by++ {
			x := boxStart(stripe.box, halfBlockBoxes.X)
			width := boxStart(stripe.box+1, halfBlockBoxes.X) - x
			y0, y1 := boxStart(by, halfBlockBoxes.Y), boxStart(by+1, halfBlockBoxes.Y)
			fillRect(img, image.Rect(x, y0, x+int(stripe.fraction*float64(width)), y1), nearBlack)
		}
	}
	row := generate(t, img).installer[installerRows/2]
	for bx, want := range map[int]string{10: hexBlack, 11: hexBody, 12: hexBody} {
		if got := row[bx]; got != (cell{glyph: "█", fg: want}) {
			t.Errorf("cell %d = %+v, want a full block of %s", bx, got, want)
		}
	}
}

// The installer draws two pixels per cell, upper as foreground of the upper
// half block and lower as its background; only half blocks, full blocks and
// blanks appear.
func TestRunDrawsHalfBlocks(t *testing.T) {
	img := solid(nearBlack)
	for bx, pair := range [][2]color.NRGBA{{nearBody, nearBlack}, {nearBlack, nearBody}, {nearChest, nearBody}, {nearBody, nearBody}} {
		paintBox(img, halfBlockBoxes, 10+bx, 2*(installerRows/2), pair[0])
		paintBox(img, halfBlockBoxes, 10+bx, 2*(installerRows/2)+1, pair[1])
	}
	rows := generate(t, img).installer
	for bx, want := range []cell{
		{"▀", hexBody, hexBlack},
		{"▀", hexBlack, hexBody},
		{"▀", hexChest, hexBody},
		{"█", hexBody, ""},
	} {
		if got := rows[installerRows/2][10+bx]; got != want {
			t.Errorf("cell %d = %+v, want %+v", 10+bx, got, want)
		}
	}
	// The mark's top edge is clear above and ring below, and its bottom edge the reverse.
	if !slices.Contains(rows[0], cell{"▄", hexOuterBand, ""}) || !slices.Contains(rows[installerRows-1], cell{"▀", hexOuterBand, ""}) {
		t.Errorf("edge rows lack half blocks of the outer band over the clear background:\n%+v\n%+v", rows[0], rows[installerRows-1])
	}
	for _, row := range rows {
		for _, c := range row {
			if !slices.Contains([]string{" ", "▀", "▄", "█"}, c.glyph) {
				t.Fatalf("installer cell %+v is not a half block, full block or blank", c)
			}
		}
	}
}

// Each quadrant cell keeps its two most common inks, and each 2x2 pattern
// maps to its own character.
func TestRunDrawsQuadrantPatterns(t *testing.T) {
	const (
		row        = 8
		firstCell  = 9
		blockGlyph = " ▘▝▀▖▌▞▛▗▚▐▜▄▙▟█" // bit i set: pixel i (TL, TR, BL, BR) is the foreground
	)
	img := solid(nearBlack)
	paintCell := func(cellX int, pixels [4]color.NRGBA) {
		for i, c := range pixels {
			paintBox(img, quadrantBoxes, 2*cellX+i%2, 2*row+i/2, c)
		}
	}
	// Patterns 1 to 14 in body over black. With two pixels each the black
	// background wins the tie, so body is the foreground; with one body pixel
	// it is the minority; with three, black is.
	want := make([]cell, 0, 15)
	for mask := 1; mask < 15; mask++ {
		var pixels [4]color.NRGBA
		for i := range pixels {
			pixels[i] = nearBlack
			if mask>>i&1 == 1 {
				pixels[i] = nearBody
			}
		}
		paintCell(firstCell+mask-1, pixels)
		glyph, fg, bg := mask, hexBody, hexBlack
		if mask == 7 || mask == 11 || mask == 13 || mask == 14 {
			glyph, fg, bg = 15^mask, hexBlack, hexBody
		}
		want = append(want, cell{string([]rune(blockGlyph)[glyph]), fg, bg})
	}
	// A third ink folds into the nearer of the two kept: chest into body.
	paintCell(firstCell+14, [4]color.NRGBA{nearBody, nearChest, nearBlack, nearBlack})
	want = append(want, cell{"▀", hexBody, hexBlack})
	rows := generate(t, img).quadrants[0]
	if got := rows[row][firstCell : firstCell+len(want)]; !slices.Equal(got, want) {
		t.Errorf("cells = %+v, want %+v", got, want)
	}
	// Solid cells are full blocks and the clear background is blank.
	if got := rows[row][firstCell-1]; got != (cell{"█", hexBlack, ""}) {
		t.Errorf("solid cell = %+v, want a full block", got)
	}
	// A clear pixel is always the background: a terminal cannot draw it as foreground.
	var edge bool
	for _, line := range rows {
		for _, c := range line {
			if c.fg == "" && c.glyph != " " {
				t.Fatalf("cell %+v draws a clear foreground", c)
			}
			edge = edge || (c.bg == "" && c.fg == hexOuterBand && c.glyph != "█")
		}
	}
	if !edge {
		t.Error("no outer band cell is partly clear")
	}
}

// Braille dots mark the lit pixels (body, chest or ring) and no color is
// written.
func TestRunDrawsBrailleDotsForLitPixels(t *testing.T) {
	img := solid(nearBlack)
	// Boxes 24-40 by 32-37 are lit: the right edge splits a cell down the
	// middle (box 41 is odd) and the bottom edge splits one after two rows.
	for bx := 24; bx <= 40; bx++ {
		for by := 32; by <= 37; by++ {
			c := nearBody
			if by > 35 {
				c = nearChest
			}
			paintBox(img, brailleBoxes, bx, by, c)
		}
	}
	rows := generate(t, img).braille[0]
	const (
		full, leftColumn, topTwoRows, topLeftCorner = '\u28ff', '\u2847', '\u281b', '\u2803'
		blank                                       = '\u2800'
	)
	for _, c := range []struct {
		row, firstCell, lastCell int
		want                     rune
	}{
		{8, 12, 19, full}, {8, 20, 20, leftColumn}, {9, 12, 19, topTwoRows}, {9, 20, 20, topLeftCorner},
		{7, 12, 20, blank}, {10, 12, 20, blank}, {8, 11, 11, blank}, {8, 21, 21, blank},
	} {
		for x := c.firstCell; x <= c.lastCell; x++ {
			if got := rows[c.row][x]; got != (cell{glyph: string(c.want)}) {
				t.Errorf("cell (%d, %d) = %+v, want %q", x, c.row, got, c.want)
			}
		}
	}
	if !slices.ContainsFunc(rows[0], func(c cell) bool { return c.glyph != string(blank) }) {
		t.Error("the ring is not dotted")
	}
}

// The image keeps its colors inside the outer band and nothing outside it, so
// a terminal drawing it shows a round logo instead of a square.
func TestRunMasksImageBeyondTheOuterBand(t *testing.T) {
	fill := color.NRGBA{R: 40, G: 45, B: 85, A: 255}
	mark := generate(t, solid(fill)).mark
	if got := mark.Bounds().Size(); got != image.Pt(logoImageSide, logoImageSide) {
		t.Fatalf("image size = %v, want %dx%[2]d", got, logoImageSide)
	}
	if got := mark.NRGBAAt(0, 0); got.A != 0 {
		t.Errorf("corner = %v, want transparent", got)
	}
	if got := mark.NRGBAAt(logoImageSide/2, logoImageSide/2); got != fill {
		t.Errorf("center = %v, want %v", got, fill)
	}
	var partial bool
	for y := range logoImageSide {
		for x := range logoImageSide {
			c := mark.NRGBAAt(x, y)
			if c.A != 0 && (c.R != fill.R || c.G != fill.G || c.B != fill.B) {
				t.Fatalf("pixel (%d, %d) = %v, want the fill color", x, y, c)
			}
			partial = partial || (c.A != 0 && c.A != 255)
		}
	}
	if !partial {
		t.Error("the edge has no partly covered pixel")
	}
}

// installerBegin and installerEnd delimit the generated mark in install.sh.
const (
	installerBegin = "# BEGIN GENERATED LOGO (development/generate-logo; DO NOT EDIT)"
	installerEnd   = "# END GENERATED LOGO"
)

// cell is one terminal cell of generated output; empty colors are the terminal's.
type cell struct{ glyph, fg, bg string }

// output is everything one run of the binary writes, parsed per cell.
type output struct {
	braille, quadrants [][][]cell // variant, row, column
	installer          [][]cell   // row, column
	mark               *image.NRGBA
}

// generate runs the binary on img and parses every file it writes.
func generate(t *testing.T, img image.Image) output {
	t.Helper()
	dir := t.TempDir()
	input, installer := filepath.Join(dir, "source.png"), filepath.Join(dir, "install.sh")
	writePNG(t, input, img)
	if err := os.WriteFile(installer, []byte(installerBegin+"\n"+installerEnd+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mono, blocks, mark := filepath.Join(dir, "mono.go"), filepath.Join(dir, "blocks.go"), filepath.Join(dir, "logo.png")
	if _, stderr, code := run(t, "-input", input, "-output", mono, "-blocks-output", blocks, "-image-output", mark, "-installer", installer); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	script, err := os.ReadFile(installer)
	if err != nil {
		t.Fatal(err)
	}
	nrgba, ok := readPNG(t, mark).(*image.NRGBA)
	if !ok {
		t.Fatal("generated image is not NRGBA")
	}
	return output{braille: parseDataset(t, mono), quadrants: parseDataset(t, blocks), installer: parseInstaller(string(script)), mark: nrgba}
}

var spanPattern = regexp.MustCompile(`\{Text: ("(?:[^"\\]|\\.)*"), Color: "([^"]*)", Bg: "([^"]*)"\}`)

// parseDataset reads a generated Go file into variants of rows of cells.
func parseDataset(t *testing.T, path string) (variants [][][]cell) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(content), "\n") {
		switch {
		case line == "\t{":
			variants = append(variants, nil)
		case strings.HasPrefix(line, "\t\t{"):
			var row []cell
			for _, m := range spanPattern.FindAllStringSubmatch(line, -1) {
				text, err := strconv.Unquote(m[1])
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range text {
					row = append(row, cell{string(r), m[2], m[3]})
				}
			}
			variants[len(variants)-1] = append(variants[len(variants)-1], row)
		}
	}
	return variants
}

var (
	printfPattern = regexp.MustCompile(`(?m)^\s+printf '%b\\n' '(.*)'$`)
	escapePattern = regexp.MustCompile(`\\033\[([0-9;]*)m`)
)

// parseInstaller reads the printf rows of the embedded mark into rows of cells.
func parseInstaller(script string) (rows [][]cell) {
	for _, line := range printfPattern.FindAllStringSubmatch(script, -1) {
		var row []cell
		var fg, bg string
		last := 0
		emit := func(text string) {
			for _, r := range text {
				row = append(row, cell{string(r), fg, bg})
			}
		}
		for _, m := range escapePattern.FindAllStringSubmatchIndex(line[1], -1) {
			emit(line[1][last:m[0]])
			fg, bg = "", ""
			parts := strings.Split(line[1][m[2]:m[3]], ";")
			for i := 0; i+4 < len(parts); i++ {
				if parts[i+1] == "2" && (parts[i] == "38" || parts[i] == "48") {
					hex := "#"
					for _, channel := range parts[i+2 : i+5] {
						value, _ := strconv.Atoi(channel)
						hex += fmt.Sprintf("%02x", value)
					}
					if parts[i] == "38" {
						fg = hex
					} else {
						bg = hex
					}
				}
			}
			last = m[1]
		}
		emit(line[1][last:])
		rows = append(rows, row)
	}
	return rows
}

// run executes the binary built by TestMain.
func run(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	cmd := exec.Command(filepath.Join(binaryDir, "generate-logo"), args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	if exit != nil {
		code = exit.ExitCode()
	}
	return out.String(), errOut.String(), code
}

// boxStart is the first source pixel of box n in a row of boxes across the cropped mark.
func boxStart(n, boxes int) int { return cropOrigin + n*cropSide/boxes }

// paintBox fills one box of the grid so it reaches the generator as one pixel of that grid.
func paintBox(img *image.NRGBA, boxes image.Point, bx, by int, c color.NRGBA) {
	fillRect(img, image.Rect(boxStart(bx, boxes.X), boxStart(by, boxes.Y), boxStart(bx+1, boxes.X), boxStart(by+1, boxes.Y)), c)
}

func fillRect(img *image.NRGBA, r image.Rectangle, c color.NRGBA) {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			img.SetNRGBA(x, y, c)
		}
	}
}

func solid(c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, sourceSide, sourceSide))
	fillRect(img, img.Bounds(), c)
	return img
}

func writePNG(t *testing.T, path string, img image.Image) {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readPNG(t *testing.T, path string) image.Image {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return img
}
