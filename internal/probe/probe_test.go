package probe

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type reply struct {
	status    int
	body      string
	locations []string
	err       error
}

func (r reply) response() (*http.Response, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &http.Response{
		StatusCode: r.status, Header: http.Header{"Location": r.locations}, Body: io.NopCloser(strings.NewReader(r.body)),
	}, nil
}

const (
	wired    = "http://10.3.8.211/index?ip=192.0.2.1&mac=example"
	wireless = "http://10.3.8.216/index?ac=example"
	msOK     = "Microsoft Connect Test"
	appleOK  = "<HTML><HEAD><TITLE>Success</TITLE></HEAD><BODY>Success</BODY></HTML>\n"
)

func TestCheck(t *testing.T) {
	good := reply{status: 200, body: msOK}
	portal := reply{status: 307, locations: []string{wired}}
	dns := reply{err: &net.DNSError{Name: "untrusted.example"}}
	for _, tc := range []struct {
		name      string
		ms, apple reply
		want      Result
	}{
		{"online", good, reply{status: 200, body: appleOK}, Result{Online, "", "expected", "expected"}},
		{"cancelled", good, reply{err: context.Canceled}, Result{Unknown, "", "expected", "cancelled"}},
		{"one DNS error", good, dns, Result{Online, "", "expected", "dns_error"}},
		{"one timeout", reply{err: context.DeadlineExceeded}, reply{status: 200, body: appleOK}, Result{Online, "", "timeout", "expected"}},
		{"both failed", dns, reply{err: errors.New("private")}, Result{Unknown, "", "dns_error", "network_error"}},
		{"direct and script", portal, reply{status: 200, body: `<script>top.self.location.href='http://10.3.8.211/index?ip=192.0.2.2'</script>`}, Result{Required, wired, "portal", "portal"}},
		{"wireless", reply{status: 511, body: `<META HTTP-EQUIV=Refresh CONTENT="0; URL='` + wireless + `'">`}, reply{status: 302, locations: []string{wireless}}, Result{Required, wireless, "portal", "portal"}},
		{"other gateway", portal, reply{status: 511, locations: []string{wireless}}, Result{Unknown, "", "portal", "portal"}},
		{"inconsistent", good, portal, Result{Unknown, "", "expected", "portal"}},
		{"partial", portal, dns, Result{Unknown, "", "portal", "dns_error"}},
		{"not followed", portal, reply{status: 302, locations: []string{"http://example.org/?next=" + wired}}, Result{Unknown, "", "portal", "other_redirect"}},
		{"unexpected status", good, reply{status: 503, body: appleOK}, Result{Unknown, "", "expected", "http_error"}},
		{"intermediate refresh", portal, reply{status: 200, body: `<meta http-equiv=refresh content="0;url=http://example.org/redirect">`}, Result{Unknown, "", "portal", "other_redirect"}},
		{"spoofed title", good, reply{status: 200, body: "<title>Success</title>Log in"}, Result{Unknown, "", "expected", "unexpected"}},
		{"duplicate header", portal, reply{status: 307, locations: []string{wired, wireless}}, Result{Unknown, "", "portal", "unexpected"}},
		{"size bound", portal, reply{status: 200, body: `<meta http-equiv=refresh content="0;url=` + wired + `">` + strings.Repeat("x", maxBody)}, Result{Unknown, "", "portal", "oversized"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			transport := roundTrip(func(r *http.Request) (*http.Response, error) {
				if r.Method != "GET" || len(r.Header) != 0 || r.Body != nil {
					t.Error("unexpected request")
				}
				switch r.URL.String() {
				case microsoft:
					return tc.ms.response()
				case apple:
					return tc.apple.response()
				default:
					t.Error("unexpected destination")
					return nil, errors.New("unexpected")
				}
			})
			got := check(t.Context(), transport)
			if got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestConcurrent(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	ready := make(chan struct{})
	transport := roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() == microsoft {
			select {
			case <-ready:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return reply{status: 200, body: msOK}.response()
		}
		select {
		case ready <- struct{}{}:
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
		return reply{status: 200, body: appleOK}.response()
	})
	if got := check(ctx, transport); got.State != Online {
		t.Fatalf("probes did not run concurrently: %+v", got)
	}
}

func TestRedirectParsing(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`<meta content='0;url=http://10.3.8.211/index?ip=192.0.2.1&amp;mac=example' http-equiv="refresh"/>`, wired},
		{`<script type="text/javascript">window.location.href = "` + wired + `";</script>`, wired},
		{`<script>top.self.location.href="` + wired + `"`, ""},
		{`<meta http-equiv=Other content="0;url=` + wired + `">`, ""},
		{`<script type="text/plain">top.self.location.href="` + wired + `"</script>`, ""},
		{`<a href="` + wired + `">Log in</a>`, ""},
		{`<script>// top.self.location.href='` + wired + `'</script>`, ""},
		{`<script>self.location.href='` + wired + `';doSomething()</script>`, ""},
		{`<script src="example.js">self.location.href='` + wired + `'</script>`, ""},
		{`<meta http-equiv="refresh" content="0;url=` + wired + `"><script>self.location.href='` + wireless + `'</script>`, ""},
		{`<meta http-equiv="refresh" content="0;url='` + wired + `">`, ""},
	} {
		if got := htmlRedirect([]byte(tc.body)); got != tc.want {
			t.Errorf("htmlRedirect(%q) = %q, want %q", tc.body, got, tc.want)
		}
	}
}
