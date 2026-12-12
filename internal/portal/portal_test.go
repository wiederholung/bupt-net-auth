package portal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

const (
	origin = "http://10.3.8.216"
	page   = origin + "/index"
	form   = `<form method="POST" action="login"><input name="user"><input name="pass" type="password"></form>`
)

func TestValidEntry(t *testing.T) {
	for _, raw := range []string{origin, origin + "/", "http://10.3.8.211/index", page + "?ac=abc&return=a%2Fb", "http://10.3.8.211:80/index", origin + ":80/"} {
		if !ValidEntry(raw) {
			t.Errorf("unexpected rejection of %q", raw)
		}
	}
	for _, raw := range []string{
		"/index", "//10.3.8.211/index", "https://10.3.8.211/", "http://10.3.8.211:90/",
		origin + ":/index", origin + ":080/index", origin + ":80:80/index", origin + ":443/index",
		"http://10.3.8.211.example.org/", "http://10.3.8.211@example.org/", "http://x@10.3.8.211/",
		"http://10.3.8.210/", origin + "/logout", origin + "/%69ndex", origin + "//index",
		page + "#", page + "?ac=\n", page + "?ac=\\", page + "?ac=" + strings.Repeat("x", 8192),
	} {
		if ValidEntry(raw) {
			t.Errorf("unexpected acceptance of %q", raw)
		}
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type step struct {
	method, target         string
	status                 int
	location, cookie, body string
}

func scripted(t *testing.T, entry string, want Result, steps ...step) {
	t.Helper()
	const user, pass = "example+user", "q=!&+/测试"
	s := newSession(roundTrip(func(r *http.Request) (*http.Response, error) {
		if len(steps) == 0 {
			t.Fatalf("unexpected network request: %s %s", r.Method, r.URL)
		}
		next := steps[0]
		steps = steps[1:]
		if r.Method != next.method || r.URL.String() != next.target {
			t.Fatalf("got %s %s, want %s %s", r.Method, r.URL, next.method, next.target)
		}
		switch r.Method {
		case "POST":
			if r.Header.Get("Cookie") != "sid=abc" {
				t.Fatal("missing session")
			}
			b, err := io.ReadAll(r.Body)
			data, parseErr := url.ParseQuery(string(b))
			if err != nil || parseErr != nil || len(data) != 2 || data.Get("user") != user || data.Get("pass") != pass {
				t.Fatal("incorrect form encoding")
			}
		case "GET":
			if r.Body != nil {
				t.Fatal("unexpected GET body")
			}
		}
		if next.status == 0 {
			return nil, errors.New("connection interrupted")
		}
		h := http.Header{}
		if next.cookie != "" {
			h.Set("Set-Cookie", next.cookie)
		}
		if next.location != "" {
			h.Set("Location", next.location)
		}
		return &http.Response{StatusCode: next.status, Header: h, Body: io.NopCloser(strings.NewReader(next.body)), Request: r}, nil
	}), 5*time.Second)
	s.interval = 0
	if got := s.login(context.Background(), entry, user, pass); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if len(steps) != 0 {
		t.Errorf("%d missing requests", len(steps))
	}
}

func TestLogin(t *testing.T) {
	const q = "?ip=a%2Fb&ac=1"
	scripted(t, origin+"/"+q, Success,
		step{"GET", origin + "/" + q, 302, "/index", "sid=abc; Path=/", ""},
		step{"GET", page + q, 200, "", "", form},
		step{"POST", origin + "/login" + q, 302, "/index", "", ""},
		step{"GET", origin + "/dial", 200, "", "", `{"code":1}`},
		step{"GET", origin + "/dial", 200, "", "", `{"code":0}`})
}

func TestNoSubmission(t *testing.T) {
	scripted(t, "http://example.org/index", NotSubmitted)
	for _, location := range []string{"http://10.3.8.211/index", "https://example.org/index", "/logout", "/login", origin + ":8080/index"} {
		scripted(t, page, NotSubmitted, step{"GET", page, 302, location, "", ""})
	}
	scripted(t, page, NotSubmitted, step{"GET", page, 200, "", "", form})
	scripted(t, page, NotSubmitted, step{"GET", page, 0, "", "", ""})
	scripted(t, origin, NotSubmitted, step{"GET", origin, 302, "/index", "sid=abc", ""}, step{"GET", page, 0, "", "", ""})
	for _, body := range []string{
		"not a form", "<script>" + form + "</script>", strings.Replace(form, "login", "//example.org/login", 1),
		strings.Replace(form, "POST", "GET", 1), strings.Replace(form, "password", "hidden", 1),
		form + strings.Repeat("a", 128<<10),
	} {
		scripted(t, page, NotSubmitted, step{"GET", page, 200, "", "sid=abc", body})
	}
}

func TestDefaultPortRedirect(t *testing.T) {
	scripted(t, origin, Success,
		step{"GET", origin, 302, origin + ":80/index", "sid=abc; Path=/", ""},
		step{"GET", origin + ":80/index", 200, "", "", form},
		step{"POST", origin + ":80/login", 302, page, "", ""},
		step{"GET", origin + ":80/dial", 200, "", "", `{"code":0}`})
}

func TestPostResults(t *testing.T) {
	for _, tc := range []struct {
		status         int
		location, body string
		want           Result
	}{
		{302, "/index?errmsg=" + url.QueryEscape("用户名或密码错误"), "", Rejected},
		{302, "/index?errmsg=0x01000004", "", Rejected},
		{302, "/index?errmsg=other", "", Failed},
		{302, "http://example.org/index", "", Unknown},
		{302, "/logout", "", Unknown},
		{307, "/login", "", Unknown},
		{308, "http://example.org/", "", Unknown},
		{200, "", "账号不存在", Rejected},
		{401, "", "Invalid Credentials", Rejected},
		{403, "", "Access denied", Unknown},
		{200, "", "success", Unknown},
		{0, "", "", Pending},
	} {
		scripted(t, page, tc.want, step{"GET", page, 200, "", "sid=abc", form}, step{"POST", origin + "/login", tc.status, tc.location, "", tc.body})
	}
}

func TestDial(t *testing.T) {
	first := []step{{"GET", page, 200, "", "sid=abc", form}, {"POST", origin + "/login", 200, "", "", "<script>get('/dial')</script>"}}
	for body, want := range map[string]Result{
		`{"code":0}`: Success, `{"code":1,"msg":"密码错误"}`: Rejected,
		`{"code":null}`: Unknown, `{"code":"0"}`: Unknown, `{}`: Unknown, "": Unknown,
	} {
		scripted(t, page, want, append(first, step{"GET", origin + "/dial", 200, "", "", body})...)
	}
	for range 30 {
		first = append(first, step{"GET", origin + "/dial", 200, "", "", `{"code":1}`})
	}
	scripted(t, page, Pending, first...)
}
