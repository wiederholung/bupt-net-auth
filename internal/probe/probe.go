// Package probe checks whether the current IPv4 route requires portal login.
package probe

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/wiederholung/bupt-net-auth/internal/portal"
)

type State string

const (
	Online   State = "online"
	Required State = "required"
	Unknown  State = "unknown"
)

type Result struct {
	State            State
	Entry            string // Private redirect parameters. Never log this field.
	Microsoft, Apple string
}

const (
	microsoft = "http://www.msftconnecttest.com/connecttest.txt"
	apple     = "http://captive.apple.com/"
	maxBody   = 64 << 10
)

type observation struct {
	kind  string
	entry string
}

// Check sends two independent plain HTTP probes. Do not follow redirects or
// consult proxy settings: either can hide the network's original response.
func Check(ctx context.Context, timeout time.Duration) Result {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dialer := &net.Dialer{}
	t := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return dialer.DialContext(ctx, "tcp4", addr)
		},
		DisableCompression:     true,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 << 10,
	}
	defer t.CloseIdleConnections()
	return check(ctx, t)
}

func check(ctx context.Context, t http.RoundTripper) Result {
	ch := make(chan observation, 1)
	go func() { ch <- observe(ctx, t, microsoft) }()
	a := observe(ctx, t, apple)
	m := <-ch
	r := Result{State: Unknown, Microsoft: m.kind, Apple: a.kind}
	switch {
	case m.entry != "" && a.entry != "":
		// AC query strings may depend on the original destination.
		u, _ := url.Parse(m.entry)
		v, _ := url.Parse(a.entry)
		if u.Hostname() == v.Hostname() {
			r.State, r.Entry = Required, m.entry
		}
	case (m.kind == "expected" && a.compatible()) || (a.kind == "expected" && m.compatible()):
		r.State = Online
	}
	return r
}

// A second probe failing to connect does not invalidate a successful probe.
// A conflicting HTTP response does.
func (o observation) compatible() bool {
	switch o.kind {
	case "expected", "dns_error", "network_error", "timeout":
		return true
	}
	return false
}

var appleSuccess = regexp.MustCompile(`(?i)^\s*(?:<!doctype\s+html[^>]*>\s*)?<html>\s*<head>\s*<title>Success</title>\s*</head>\s*<body>Success</body>\s*</html>\s*$`)

func observe(ctx context.Context, t http.RoundTripper, target string) observation {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	resp, err := t.RoundTrip(req)
	if err != nil {
		return failure(err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 301, 302, 303, 307, 308, 511:
		if locations := resp.Header.Values("Location"); len(locations) == 1 {
			return redirect(locations[0])
		} else if len(locations) > 1 {
			return observation{kind: "unexpected"}
		}
	case 200:
	default:
		return observation{kind: "http_error"}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return failure(err)
	}
	if len(body) > maxBody {
		return observation{kind: "oversized"}
	}
	if resp.StatusCode == http.StatusOK {
		if (target == microsoft && bytes.Equal(bytes.TrimSpace(body), []byte("Microsoft Connect Test"))) ||
			(target == apple && appleSuccess.Match(body)) {
			return observation{kind: "expected"}
		}
	}
	if entry := htmlRedirect(body); entry != "" {
		return redirect(entry)
	}
	return observation{kind: "unexpected"}
}

func redirect(entry string) observation {
	if portal.ValidEntry(entry) {
		return observation{kind: "portal", entry: entry}
	}
	return observation{kind: "other_redirect"}
}

func failure(err error) observation {
	var dns *net.DNSError
	var ne net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return observation{kind: "cancelled"}
	case errors.As(err, &dns):
		return observation{kind: "dns_error"}
	case errors.As(err, &ne) && ne.Timeout():
		return observation{kind: "timeout"}
	default:
		return observation{kind: "network_error"}
	}
}
