package probe

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// Match only a single literal assignment in an inline script. Never evaluate
// script code or search response text for addresses.
var assignment = regexp.MustCompile(`^\s*(?:top\.self|window|self)\.location\.href\s*=\s*(?:'([^'\\\s]+)'|"([^"\\\s]+)")\s*;?\s*$`)

var refresh = regexp.MustCompile(`(?i)^\s*\d+(?:\.\d+)?\s*;\s*url\s*=\s*(?:'([^'\s]+)'|"([^"\s]+)"|([^'"\s]+))\s*$`)

func htmlRedirect(body []byte) string {
	z := html.NewTokenizer(bytes.NewReader(body))
	var entry string
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			return entry
		}
		if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
			continue
		}
		tag := z.Token()
		var match []string
		switch tag.Data {
		case "meta":
			if !strings.EqualFold(strings.TrimSpace(attr(tag, "http-equiv")), "refresh") {
				continue
			}
			match = refresh.FindStringSubmatch(attr(tag, "content"))
			if match == nil {
				return ""
			}
		case "script":
			if kind != html.StartTagToken || attr(tag, "src") != "" {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(attr(tag, "type"))) {
			case "", "text/javascript", "application/javascript":
			default:
				continue
			}
			if z.Next() != html.TextToken {
				continue
			}
			match = assignment.FindStringSubmatch(string(z.Text()))
			if z.Next() != html.EndTagToken || z.Token().Data != "script" {
				return ""
			}
			if match == nil {
				continue
			}
		default:
			continue
		}
		// Multiple destinations are ambiguous. Empty capture groups handle
		// single-quoted, double-quoted and bare refresh URLs.
		if entry != "" {
			return ""
		}
		entry = strings.Join(match[1:], "")
	}
}

func attr(tag html.Token, name string) string {
	for _, a := range tag.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}
