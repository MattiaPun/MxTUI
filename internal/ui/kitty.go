package ui

import (
	"bytes"
	"fmt"
	"image"
	"os"
	"regexp"
	"strings"
	"sync/atomic"

	"git.punjwani.pm/Mattia/MxTUI/internal/config"
	"github.com/charmbracelet/x/ansi/kitty"
	"golang.org/x/image/draw"
)

// Pictures in full quality, for terminals with the kitty graphics protocol.
// The terminal gets the picture once, and shows it wherever the text has
// placeholder characters with its ID. So it scrolls and clips like text.

// Pixels sent per cell: enough for a sharp picture on most screens.
const (
	kittyCellW = 16
	kittyCellH = 32
)

// kittyID is the last ID given out. IDs start at a value of this process,
// since programs in other windows of the terminal may share them.
var kittyID atomic.Uint32

func init() { kittyID.Store(uint32(os.Getpid()%0xfe+1) << 16) }

// kittyCell matches the text of one cell of a picture.
var kittyCell = regexp.MustCompile(string(kitty.Placeholder) + `\p{M}*`)

func kittyOn() bool { return config.AppConfig.Theme.ImageProtocol == "kitty" }

// kittyImage returns what to write to the terminal once, and the lines with
// the placeholders.
func kittyImage(img image.Image, w, h int, cover bool) (transmit []byte, lines []string, err error) {
	src := img.Bounds()
	if src.Empty() {
		return nil, nil, fmt.Errorf("empty picture")
	}
	if cover {
		src = middle(src, w*kittyCellW, h*kittyCellH)
	} else {
		w, h = fit(src.Dx(), src.Dy(), w, h)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w*kittyCellW, h*kittyCellH))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, src, draw.Src, nil)

	imageID := kittyID.Add(1) & 0xffffff
	var out bytes.Buffer
	err = kitty.EncodeGraphics(&out, dst, &kitty.Options{
		Action: kitty.TransmitAndPut, ID: int(imageID), Format: kitty.PNG, Transmission: kitty.Direct,
		VirtualPlacement: true, Columns: w, Rows: h, Quiet: 2, Chunk: true,
	})
	if err != nil {
		return nil, nil, err
	}

	// The text color carries the ID
	color := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", imageID>>16&0xff, imageID>>8&0xff, imageID&0xff)
	for row := range h {
		var line strings.Builder
		line.WriteString(color)
		for col := range w {
			line.WriteRune(kitty.Placeholder)
			line.WriteRune(kitty.Diacritic(row))
			line.WriteRune(kitty.Diacritic(col))
		}
		line.WriteString("\x1b[39m")
		lines = append(lines, line.String())
	}
	return out.Bytes(), lines, nil
}
