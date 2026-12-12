// Package portal authenticates a single intercepted BUPT portal session.
package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// Result deliberately excludes portal response text, credentials and URLs.
type Result string

const (
	NotSubmitted Result = "not_submitted" // No credential-bearing request was attempted.
	Success      Result = "success"
	Rejected     Result = "rejected"
	Failed       Result = "failed"
	Unknown      Result = "unknown"
	Pending      Result = "pending"
)

// ValidEntry accepts only the known HTTP portal landing pages. Preserve the
// controller's original query string, including its escaping and key order.
func ValidEntry(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && validOrigin(u) &&
		(u.EscapedPath() == "" || u.EscapedPath() == "/" || u.EscapedPath() == "/index") &&
		!strings.ContainsAny(raw, "#\\ \t\r\n") && len(raw) <= 8192
}

func validOrigin(u *url.URL) bool {
	host := strings.TrimSuffix(u.Host, ":80")
	return u.Scheme == "http" && u.User == nil && (host == "10.3.8.211" || host == "10.3.8.216")
}

// Login submits credentials at most once. A successful dial still needs an
// independent connectivity check by the caller.
func Login(ctx context.Context, entry, username, password string, timeout time.Duration) Result {
	transport := &http.Transport{MaxResponseHeaderBytes: 64 << 10} // No environment proxies.
	defer transport.CloseIdleConnections()
	s := newSession(transport, timeout)
	return s.login(ctx, entry, username, password)
}

type session struct {
	client   *http.Client
	interval time.Duration
}

func newSession(transport http.RoundTripper, timeout time.Duration) session {
	jar, _ := cookiejar.New(nil)
	return session{
		client: &http.Client{
			Transport: transport, Timeout: timeout, Jar: jar,
			// Never replay a POST on a 307/308 or visit an arbitrary redirect.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		interval: 2 * time.Second,
	}
}

func (s session) request(ctx context.Context, endpoint string, form url.Values) (*http.Response, []byte, error) {
	var body io.Reader
	method := http.MethodGet
	if form != nil {
		method, body = http.MethodPost, strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, nil, err
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	const limit = 128 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if len(data) > limit {
		err = http.ErrContentLength
	}
	return res, data, err
}

func (s session) login(ctx context.Context, entry, username, password string) Result {
	if !ValidEntry(entry) || username == "" || password == "" || s.client.Timeout <= 0 {
		return NotSubmitted
	}
	page, _ := url.Parse(entry)
	res, body, err := s.request(ctx, entry, nil)
	if err != nil {
		return NotSubmitted
	}
	// The root normally issues a session cookie and redirects to /index.
	switch res.StatusCode {
	case http.StatusFound, http.StatusSeeOther, http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		next, err := res.Location()
		if err != nil || !ValidEntry(next.String()) || next.Hostname() != page.Hostname() || next.Path != "/index" {
			return NotSubmitted
		}
		if next.RawQuery == "" {
			next.RawQuery = page.RawQuery
		}
		page = next
		res, body, err = s.request(ctx, page.String(), nil)
		if err != nil {
			return NotSubmitted
		}
	}
	if res.StatusCode != http.StatusOK || !loginForm(body) {
		return NotSubmitted
	}
	// Construct the destination ourselves, regardless of base tags or scripts.
	page.Path = "/login"
	if len(s.client.Jar.Cookies(page)) == 0 || ctx.Err() != nil {
		return NotSubmitted
	}
	res, body, err = s.request(ctx, page.String(), url.Values{"user": {username}, "pass": {password}})
	if err != nil {
		// A timed-out POST may still have reached the portal.
		return Pending
	}
	switch res.StatusCode {
	case http.StatusFound, http.StatusSeeOther, http.StatusMovedPermanently:
		next, err := res.Location()
		if err != nil || !validOrigin(next) || next.Hostname() != page.Hostname() {
			return Unknown
		}
		if msg := next.Query().Get("errmsg"); msg != "" {
			if badCredentials(msg) {
				return Rejected
			}
			return Failed
		}
		if !ValidEntry(next.String()) && next.EscapedPath() != "/success" {
			return Unknown
		}
	case http.StatusOK, http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest:
		if badCredentials(string(body)) {
			return Rejected
		}
		if res.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("/dial")) {
			return Unknown
		}
	default:
		return Unknown
	}
	return s.poll(ctx, "http://"+page.Host+"/dial")
}

func (s session) poll(ctx context.Context, endpoint string) Result {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for i := 0; i < 30; i++ {
		if i != 0 {
			select {
			case <-ctx.Done():
				return Pending
			case <-time.After(s.interval):
			}
		}
		res, data, err := s.request(ctx, endpoint, nil)
		if err != nil {
			return Pending
		}
		var dial struct {
			Code *int
			Msg  string
		}
		if res.StatusCode != http.StatusOK || json.Unmarshal(data, &dial) != nil || dial.Code == nil {
			return Unknown
		}
		if *dial.Code == 0 {
			return Success
		}
		if badCredentials(dial.Msg) {
			return Rejected
		}
	}
	return Pending
}

func badCredentials(msg string) bool {
	msg = strings.ToLower(msg)
	for _, marker := range []string{"0x01000004", "密码错误", "密码不正确", "用户不存在", "账号不存在", "invalid credentials", "incorrect password"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func loginForm(data []byte) bool {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return false
	}
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode || n.Data != "form" || !strings.EqualFold(attr(n, "method"), "post") {
			continue
		}
		switch attr(n, "action") {
		case "login", "/login", "./login":
		default:
			continue
		}
		user, pass := false, false
		for input := range n.Descendants() {
			if input.Type != html.ElementNode || input.Data != "input" {
				continue
			}
			t := strings.ToLower(attr(input, "type"))
			switch attr(input, "name") {
			case "user":
				user = user || t == "text" || t == ""
			case "pass":
				pass = pass || t == "password"
			}
		}
		if user && pass {
			return true
		}
	}
	return false
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
