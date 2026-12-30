package share

import (
	"net/url"
	"strings"
)

const (
	issueBase = "https://github.com/Omniatek-fr/omnitalon/issues/new"
	// MaxURL is the longest address the form is given. GitHub answers 414 above its own limit, which its documentation
	// does not state; browsers accept far more than this.
	MaxURL  = 6000
	cutMark = "\n…"
)

// withURL builds the address of the form of a template, with the text in the field of that id. The text is already
// masked. When the address would be too long, the text of the address loses its last lines, then ends with an
// ellipsis; the text shown to the user stays whole.
func withURL(template, field, title, text string) Text {
	build := func(body string) string {
		q := url.Values{"template": {template}, "title": {title}, field: {body}}
		return issueBase + "?" + q.Encode()
	}
	u := build(text)
	body := text
	for len(u) > MaxURL && body != "" {
		if i := strings.LastIndex(body, "\n"); i >= 0 {
			body = body[:i]
		} else {
			r := []rune(body) // a single line: cut on a rune, never inside one
			body = string(r[:len(r)/2])
		}
		u = build(body + cutMark)
	}
	return Text{Text: text, URL: u}
}
