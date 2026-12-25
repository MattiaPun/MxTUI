package ui

import (
	"git.punjwani.pm/Mattia/MxTUI/internal/format"
	"git.punjwani.pm/Mattia/MxTUI/internal/matrix"
)

// preview is the text of a message where it shows outside the timeline, such
// as in a reply quote or a notification. Spoilers stay hidden.
func preview(msg *matrix.Message) string {
	if msg.HTML != "" && format.HasSpoiler(msg.HTML) {
		return format.Clean(format.Plain(msg.HTML))
	}
	return msg.Body
}
