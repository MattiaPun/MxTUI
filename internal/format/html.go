package format

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"golang.org/x/net/html"
	"maunium.net/go/mautrix/id"
)

const spoilerAttr = "data-mx-spoiler"

// hidden stands in for spoiler text. Its length says nothing about the text.
const hidden = "▒▒▒▒▒▒"

// HasSpoiler reports whether a formatted body hides text.
func HasSpoiler(src string) bool { return strings.Contains(src, spoilerAttr) }

// HTML renders a formatted_body. ok is false when it cannot be parsed or
// shows nothing; the plain body is the fallback then.
func HTML(src string, o Options) (lines []string, ok bool) {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil || plainText(doc) == "" { // Such as thousands of nested tags
		return nil, false
	}
	w := newWriter(o)
	w.children(doc, o.Base)
	return w.finish(), true
}

// Plain is the text of a formatted_body on one line, with spoilers hidden.
func Plain(src string) string {
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		return ""
	}
	return plainText(doc)
}

func plainText(doc *html.Node) string {
	var b strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			b.WriteString(n.Data)
		case n.Type == html.ElementNode && skipped[n.Data]:
			return
		case hasAttr(n, spoilerAttr):
			b.WriteString(hidden)
			return
		case n.Type == html.ElementNode && n.Data == "img":
			b.WriteString(imageText(n))
		case n.Type == html.ElementNode && (n.Data == "br" || blocks[n.Data]):
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return Clean(strings.Join(strings.Fields(b.String()), " "))
}

// Tags whose content is not part of the message.
var skipped = map[string]bool{"mx-reply": true, "script": true, "style": true, "head": true, "title": true, "template": true}

var blocks = map[string]bool{
	"p": true, "div": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"ul": true, "ol": true, "li": true, "pre": true, "blockquote": true, "hr": true,
	"table": true, "tr": true, "caption": true, "details": true, "summary": true,
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

func (w *writer) children(n *html.Node, style lipgloss.Style) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.node(c, style)
	}
}

func (w *writer) node(n *html.Node, style lipgloss.Style) {
	switch n.Type {
	case html.TextNode:
		w.inline(n.Data, style)
	case html.ElementNode:
		w.element(n, style)
	default:
		w.children(n, style)
	}
}

// inline adds text with its white space collapsed, as HTML asks for.
func (w *writer) inline(text string, style lipgloss.Style) {
	text = collapse(text)
	if w.space {
		text = strings.TrimLeft(text, " ")
	}
	w.text(text, style)
}

// collapse also cleans: entities such as &#27; are control characters by now.
func collapse(s string) string {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		if s == "" {
			return ""
		}
		return " "
	}
	out := Clean(strings.Join(fields, " "))
	if strings.TrimLeft(s, " \t\r\n") != s {
		out = " " + out
	}
	if strings.TrimRight(s, " \t\r\n") != s {
		out += " "
	}
	return out
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (w *writer) element(n *html.Node, style lipgloss.Style) {
	if skipped[n.Data] {
		return
	}
	if hasAttr(n, spoilerAttr) {
		if reason := collapse(attr(n, spoilerAttr)); strings.TrimSpace(reason) != "" {
			w.add("("+strings.TrimSpace(reason)+") ", w.Theme.Subtle)
		}
		if !w.Reveal {
			w.add(hidden, w.Theme.Spoiler)
			return
		}
		style = w.Theme.Spoiler
	}

	switch n.Data {
	case "br":
		if !w.open {
			w.line("")
			return
		}
		w.add("\n", style)
	case "b", "strong":
		w.children(n, style.Bold(true))
	case "i", "em":
		w.children(n, style.Italic(true))
	case "u", "ins":
		w.children(n, style.Underline(true))
	case "s", "del", "strike":
		w.children(n, style.Strikethrough(true))
	case "code", "tt":
		w.add(Clean(rawText(n)), w.Theme.Code)
	case "span", "font":
		color := attr(n, "data-mx-color")
		if color == "" {
			color = attr(n, "color")
		}
		if hexColor.MatchString(color) {
			style = style.Foreground(lipgloss.Color(color))
		}
		w.children(n, style)
	case "a":
		w.link(n, style)
	case "img":
		w.add(imageText(n), style)
	case "td", "th":
		if n.Data == "th" {
			style = style.Bold(true)
		}
		if prev := prevElement(n); prev != nil {
			w.add(" │ ", w.Theme.Subtle)
		}
		w.children(n, style)
	default:
		if !blocks[n.Data] {
			w.children(n, style)
			return
		}
		w.flush()
		w.block(n, style)
		w.flush()
	}
}

func (w *writer) block(n *html.Node, style lipgloss.Style) {
	switch n.Data {
	case "p":
		if prev := prevElement(n); prev != nil && prev.Data == "p" {
			w.line("")
		}
		w.children(n, style)
	case "h1", "h2":
		w.children(n, style.Bold(true).Underline(true))
	case "h3", "h4", "h5", "h6", "caption", "summary":
		w.children(n, style.Bold(true))
	case "hr":
		w.line(w.Theme.Subtle.Render(strings.Repeat("─", min(w.inner(), 40))))
	case "pre":
		w.code(Clean(rawText(n)))
	case "blockquote":
		pop := w.push(Span{"▎ ", w.Theme.Quote})
		w.children(n, style)
		w.flush()
		pop()
	case "ul", "ol":
		w.list(n, style)
	default:
		w.children(n, style)
	}
}

func (w *writer) list(n *html.Node, style lipgloss.Style) {
	number, err := strconv.Atoi(attr(n, "start"))
	if err != nil {
		number = 1
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		if c.Data != "li" {
			w.element(c, style)
			continue
		}
		marker := "• "
		if n.Data == "ol" {
			marker = strconv.Itoa(number) + ". "
			number++
		}
		depth := len(w.bars)
		pop := w.push(Span{strings.Repeat(" ", len([]rune(marker))), lipgloss.NewStyle()})
		if len(w.bars) > depth {
			w.marker = &Span{marker, w.Theme.Subtle}
		} else {
			w.add(marker, w.Theme.Subtle)
		}
		w.children(c, style)
		w.flush()
		if w.marker != nil { // Empty item
			w.line("")
		}
		pop()
	}
}

// link shows where a link leads when its text does not say so.
func (w *writer) link(n *html.Node, style lipgloss.Style) {
	href := strings.TrimSpace(collapse(attr(n, "href")))
	if uri, err := id.ParseMatrixURIOrMatrixToURL(href); err == nil && uri != nil && uri.EventID() == "" {
		mention := w.Theme.Mention
		if w.Me != "" && uri.UserID() == id.UserID(w.Me) {
			mention = w.Theme.Me
		}
		w.add(plainText(n), mention)
		return
	}
	split := w.Split
	w.Split = nil
	w.children(n, w.Theme.Link.Inherit(style))
	w.Split = split
	text := plainText(n)
	if href != "" && text != href && "https://"+text != href && "http://"+text != href && "mailto:"+text != href {
		w.add(" ("+href+")", w.Theme.Subtle)
	}
}

// imageText names an inline image, such as a custom emoji.
func imageText(n *html.Node) string {
	return cmp.Or(strings.TrimSpace(collapse(attr(n, "alt"))), strings.TrimSpace(collapse(attr(n, "title"))), "[image]")
}

func prevElement(n *html.Node) *html.Node {
	for p := n.PrevSibling; p != nil; p = p.PrevSibling {
		if p.Type == html.ElementNode {
			return p
		}
	}
	return nil
}

// rawText is the text of a node with its white space.
func rawText(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		} else if d.Data == "br" {
			b.WriteByte('\n')
		}
	}
	return b.String()
}
