package format

import (
	"strings"
	"testing"
)

func TestLinks(t *testing.T) {
	tests := []struct {
		name, html, plain string
		reveal            bool
		want              string
	}{
		{"none", "", "nothing here", false, ""},
		{"plain", "", "see https://a.b/c, (https://e.f/x_(y)) and HTTP://G.h. https://a.b/c", false, "https://a.b/c https://e.f/x_(y) HTTP://G.h"},
		{"html wins", `<a href="https://a.b">https://evil.x</a> or https://c.d!`, "https://plain.x", false, "https://a.b https://c.d"},
		{"broken html", "<p> </p>", "https://a.b", false, "https://a.b"},
		{"spoiler", `<span data-mx-spoiler><a href="https://s.x">x</a> https://t.x</span> https://a.b`, "", false, "https://a.b"},
		{"revealed", `<span data-mx-spoiler><a href="https://s.x">x</a> https://t.x</span> https://a.b`, "", true, "https://s.x https://t.x https://a.b"},
		{"schemes", `<a href="javascript:alert(1)">a</a><a href="file:///etc/passwd">b</a><a href="//a.b">c</a><a href="https:///x">d</a><a href="-x">e</a><a href="http://a.b/&#10;c">f</a>`, "", false, ""},
		{"mail", "", "mailto:a@b.c?attach=/etc/passwd", false, "mailto:a@b.c"},
		{"mentions", `<a href="https://matrix.to/#/@bob:x.org">Bob</a> <a href="matrix:u/bob:x.org">Bob</a> <a href="https://matrix.to/#/#r:x.org">r</a>`, "", false, "https://matrix.to/#/#r:x.org"},
		{"matrix", "", "matrix:roomid/abc:x.org/e/ev?via=x.org matrix:nonsense", false, "matrix:roomid/abc:x.org/e/ev?via=x.org"},
	}
	for _, tt := range tests {
		if got := strings.Join(Links(tt.html, tt.plain, tt.reveal), " "); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
	}
}
