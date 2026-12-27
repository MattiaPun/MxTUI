package matrix

import (
	"strings"

	"github.com/MattiaPun/MxTUI/internal/format"
)

func clean(s string) string { return format.Clean(s) }

// OneLine is clean for text that must stay on a single line, such as names.
func OneLine(s string) string {
	return clean(strings.Join(strings.Fields(s), " "))
}
