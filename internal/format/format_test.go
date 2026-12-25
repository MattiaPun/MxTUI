package format

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func show(lines []string) string {
	for i := range lines {
		lines[i] = strings.TrimRight(ansi.Strip(lines[i]), " ")
	}
	return strings.Join(lines, "\n")
}

func TestHTML(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"inline", "a <b>bold</b> and <em>it</em>", "a bold and it"},
		{"white space", "one\n   two<br>three", "one two\nthree"},
		{"paragraphs", "<p>one</p>\n<p>two</p>", "one\n\ntwo"},
		{"list", "<p>todo:</p><ul>\n<li>milk</li>\n<li>eggs and a very long line here</li></ul>end", "todo:\n• milk\n• eggs and a very\n  long line here\nend"},
		{"numbers", `<ol start="9"><li>a</li><li>b<ul><li>c</li></ul></li></ol>`, "9. a\n10. b\n    • c"},
		{"empty item", "<ul><li></li><li>x</li></ul>", "•\n• x"},
		{"loose list", "<ul><li><p>a</p></li><li><p>b</p></li></ul>", "• a\n• b"},
		{"quote", "<blockquote><p>said this and that</p></blockquote>reply", "▎ said this and that\nreply"},
		{"nested quote", "<blockquote>a<blockquote>b</blockquote></blockquote>", "▎ a\n▎ ▎ b"},
		{"code block", "<pre><code class=\"language-go\">if x {\n\treturn\n}\n</code></pre>", "if x {\n    return\n}"},
		{"long code", "<pre>  0123456789012345678901234</pre>", "  012345678901234567\n8901234"},
		{"inline code", "run <code>a  b</code>", "run a  b"},
		{"spoiler", `it was <span data-mx-spoiler>the butler</span>!`, "it was ▒▒▒▒▒▒!"},
		{"reason", `<span data-mx-spoiler="end">x<pre>y</pre></span>`, "(end) ▒▒▒▒▒▒"},
		{"link", `<a href="https://a.b">https://a.b</a> <a href="https://e.f">c</a>`, "https://a.b c\n(https://e.f)"},
		{"pill", `<a href="https://matrix.to/#/@bob:x.org">Bob</a>: hi`, "Bob: hi"},
		{"image", `<img data-mx-emoticon src="mxc://a/b" alt=":cat:"> <img src="mxc://a/b">`, ":cat: [image]"},
		{"table", "<table><tr><th>a</th><th>b</th></tr><tr><td>1</td><td>2</td></tr></table>", "a │ b\n1 │ 2"},
		{"rule", "a<hr>b", "a\n────────────────────\nb"},
		{"reply fallback", "<mx-reply>old</mx-reply>new", "new"},
		{"script", "a<script>alert(1)</script><style>x</style>", "a"},
		{"escape codes", "a&#27;[31mb&#7;&#1;c<code>&#27;]0;x</code>", "a[31mbc]0;x"},
		{"wide", "日本語日本語日本語日本語", "日本語日本語日本語日\n本語"},
	}
	for _, tt := range tests {
		lines, ok := HTML(tt.in, Options{Width: 20})
		for _, l := range lines {
			if w := ansi.StringWidth(l); w > 20 {
				t.Errorf("%s: %d cells wide: %q", tt.name, w, l)
			}
		}
		if got := show(lines); !ok || got != tt.want {
			t.Errorf("%s: ok=%v\n%s\nwant\n%s", tt.name, ok, got, tt.want)
		}
	}
}

func TestHTMLFallsBack(t *testing.T) {
	for name, in := range map[string]string{"empty": "", "nothing visible": "<p> </p><script>x</script>", "deep": strings.Repeat("<div>", 5000) + "x"} {
		if lines, ok := HTML(in, Options{Width: 20, Prefix: []Span{{Text: "* Bob "}}}); ok {
			t.Errorf("%s: %q", name, lines)
		}
	}
	// Deep but legal nesting stays inside the width
	lines, ok := HTML(strings.Repeat("<blockquote>", 100)+"some text"+strings.Repeat("</blockquote>", 100), Options{Width: 30})
	if !ok || len(lines) != 1 || ansi.StringWidth(lines[0]) > 30 {
		t.Errorf("nested quotes: %q", lines)
	}
}

func TestRevealPrefixSuffix(t *testing.T) {
	o := Options{Width: 40, Reveal: true, Prefix: []Span{{Text: "* Bob "}}, Suffix: []Span{{Text: " (edited)"}}}
	lines, _ := HTML(`says <span data-mx-spoiler>boo</span>`, o)
	if got := show(lines); got != "* Bob says boo (edited)" {
		t.Errorf("%q", got)
	}
	lines, _ = HTML("<pre>x</pre>", o)
	if got := show(lines); got != "* Bob\nx\n (edited)" {
		t.Errorf("%q", got)
	}
	if got := show(Text("two\n\nlines\x1b[2J", Options{Width: 40})); got != "two\n\nlines[2J" {
		t.Errorf("text: %q", got)
	}
	if got := show(Text("", Options{Width: 40})); got != "" {
		t.Errorf("empty: %q", got)
	}
}

func TestPlain(t *testing.T) {
	if got := Plain("<p>it was\n<span data-mx-spoiler>the butler</span></p><p>ok&#27;</p>"); got != "it was ▒▒▒▒▒▒ ok" {
		t.Errorf("%q", got)
	}
}

// A style must not leak into the next line, which starts with other parts of
// the screen.
func TestStylesEndOnEachLine(t *testing.T) {
	lines, _ := HTML("<b>bold text that wraps</b> and<pre>code\nmore</pre>", Options{Width: 10, Theme: Theme{Code: lipgloss.NewStyle().Background(lipgloss.Color("#333333"))}})
	for _, l := range lines {
		if strings.Contains(l, "\x1b[") && !strings.HasSuffix(strings.TrimRight(l, " "), "m") {
			t.Errorf("open style: %q", l)
		}
	}
	if len(lines) < 5 || !strings.Contains(lines[1], "\x1b[1m") {
		t.Errorf("bold lost after a wrap: %q", lines)
	}
}

func TestCleanKeepsOrder(t *testing.T) {
	if got := Clean("a\u202egnp.exe\u2069\x1b[2J\u200fb\n"); got != "agnp.exe[2J\u200fb\n" {
		t.Errorf("%q", got)
	}
}
