package format

import (
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"maunium.net/go/mautrix/id"
)

var urlRe = regexp.MustCompile(`(?i)\b(?:https?://|mailto:|matrix:(?:r|room|roomid)/)[^\s<>"]+`)

// Links lists the links of a message in the order they show, each once. src
// is its formatted_body, plain the text that shows without one. Links inside
// a spoiler count only when reveal is set, mentions of users never do.
func Links(src, plain string, reveal bool) []string {
	var out []string
	add := func(href string) {
		if href = safeLink(href); href != "" && !slices.Contains(out, href) {
			out = append(out, href)
		}
	}
	scan := func(text string) {
		for _, u := range urlRe.FindAllString(text, -1) {
			add(trimURL(u))
		}
	}
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil || plainText(doc) == "" { // As HTML decides what shows
		scan(plain)
		return out
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		switch {
		case n.Type == html.TextNode:
			scan(n.Data)
		case n.Type == html.ElementNode && skipped[n.Data], !reveal && hasAttr(n, spoilerAttr):
			return
		case n.Type == html.ElementNode && n.Data == "a" && attr(n, "href") != "":
			add(attr(n, "href")) // Its text may name another address
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

// trimURL drops the punctuation of the sentence around an address.
func trimURL(s string) string {
	for s != "" {
		last := s[len(s)-1]
		switch {
		case strings.IndexByte(".,;:!?'*_", last) >= 0:
		case last == ')' && strings.Count(s, ")") > strings.Count(s, "("):
		case last == ']' && strings.Count(s, "]") > strings.Count(s, "["):
		default:
			return s
		}
		s = s[:len(s)-1]
	}
	return s
}

// safeLink returns a link that is fine to hand to other programs, or "".
func safeLink(href string) string {
	href = Clean(strings.TrimSpace(href))
	u, err := url.Parse(href)
	if err != nil {
		return ""
	}
	if uri, err := id.ParseMatrixURIOrMatrixToURL(href); err == nil && uri.UserID() != "" || err != nil && u.Scheme == "matrix" {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return ""
		}
		return href
	case "matrix":
		return href
	case "mailto":
		if u.Opaque == "" {
			return ""
		}
		return "mailto:" + u.Opaque // Without its fields: some mail programs attach files they name
	}
	return ""
}
