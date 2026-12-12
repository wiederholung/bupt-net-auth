package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wiederholung/bupt-net-auth/internal/portal"
	"github.com/wiederholung/bupt-net-auth/internal/probe"
)

const landing = "http://10.3.8.211/index?token=private-session"

func fakeService(state probe.State, result portal.Result) *service {
	return &service{
		config:       config{username: "private-name", password: "private-secret", check: time.Minute, retry: 10 * time.Second, timeout: 5 * time.Second},
		checkNetwork: func(context.Context, time.Duration) probe.Result { return probe.Result{State: state, Entry: landing} },
		login:        func(context.Context, string, string, string, time.Duration) portal.Result { return result },
		sleep:        func(context.Context, time.Duration) bool { return true },
		log:          io.Discard,
	}
}

func TestNoSubmission(t *testing.T) {
	for _, state := range []probe.State{probe.Unknown, probe.Online} {
		s := fakeService(state, portal.Failed)
		s.login = nil
		ok, _ := s.cycle(t.Context())
		if ok != (state == probe.Online) {
			t.Fatal(state)
		}
	}
	s := fakeService(probe.Required, portal.NotSubmitted)
	for _, want := range []int{10, 20, 40, 80, 160, 300, 300, 300} {
		ok, delay := s.cycle(t.Context())
		if ok || delay != time.Duration(want)*time.Second || s.attempts != 0 {
			t.Fatalf("backoff %v, submissions %d", delay, s.attempts)
		}
	}
}

func TestRetryBudget(t *testing.T) {
	for _, outcome := range []portal.Result{portal.Failed, portal.Unknown, portal.Success, portal.Pending} {
		s := fakeService(probe.Required, outcome)
		for range 3 {
			if ok, _ := s.cycle(t.Context()); ok {
				t.Fatal("portal alone cannot prove connectivity")
			}
		}
		s.login = nil
		if ok, delay := s.cycle(t.Context()); ok || delay != time.Minute || s.attempts != 3 {
			t.Fatal("must pause")
		}
		s.checkNetwork = fakeService(probe.Online, outcome).checkNetwork
		if ok, _ := s.cycle(t.Context()); !ok || s.attempts != 0 || s.failures != 0 {
			t.Fatal("online should reset backoff and budget")
		}
	}
}

func TestRejected(t *testing.T) {
	s := fakeService(probe.Required, portal.Rejected)
	s.cycle(t.Context())
	s.login = nil
	s.checkNetwork = nil
	if ok, _ := s.cycle(t.Context()); ok || !s.rejected {
		t.Fatal("rejected credentials should pause")
	}
}

func TestDelayedConnectivity(t *testing.T) {
	var log bytes.Buffer
	s := fakeService(probe.Required, portal.Pending)
	s.log = &log
	checks := 0
	s.checkNetwork = func(context.Context, time.Duration) probe.Result {
		checks++
		if checks >= 3 {
			return probe.Result{State: probe.Online}
		}
		return probe.Result{State: probe.Required, Entry: landing}
	}
	if ok, _ := s.cycle(t.Context()); !ok || checks != 3 || s.attempts != 0 {
		t.Fatal("expected recovery on second recheck")
	}
	s.cycle(t.Context())
	if strings.Contains(log.String(), "private-") || strings.Count(log.String(), "network=online") != 1 {
		t.Fatal("sensitive or duplicate log")
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if sleep(ctx, time.Hour) {
		t.Fatal("ignored cancellation")
	}
	s := fakeService(probe.Required, portal.Unknown)
	s.login = nil
	if ok, _ := s.cycle(ctx); ok {
		t.Fatal("cancelled")
	}
}

func TestHeartbeat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "beat")
	if healthy(path) || !pulse(path, time.Minute) || !healthy(path) || !pulse(path, -time.Minute) || healthy(path) {
		t.Fatal("unexpected heartbeat")
	}
}

func clean(t *testing.T) {
	for _, key := range []string{"BUPT_USERNAME", "BUPT_PASSWORD", "BUPT_USERNAME_FILE", "BUPT_PASSWORD_FILE", "HTTP_TIMEOUT", "CHECK_INTERVAL", "RETRY_INTERVAL"} {
		t.Setenv(key, "")
	}
}

func TestSecretsAndConfig(t *testing.T) {
	clean(t)
	if c, err := configure(false); err != nil || c.timeout != 5*time.Second || c.retry != 10*time.Second || c.check != time.Minute {
		t.Fatal("diagnostics require no credentials")
	}
	path := filepath.Join(t.TempDir(), "test-secret")
	if err := os.WriteFile(path, []byte(" space & = + \r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BUPT_PASSWORD_FILE", path)
	t.Setenv("BUPT_USERNAME", "example")
	t.Setenv("HTTP_TIMEOUT", "3s")
	if c, err := configure(true); err != nil || c.password != " space & = + " || c.timeout != 3*time.Second {
		t.Fatal("file read")
	}
	t.Setenv("BUPT_PASSWORD", "private-secret")
	if _, err := configure(true); err == nil || strings.Contains(err.Error(), "private-secret") {
		t.Fatal("ambiguous password")
	}
	t.Setenv("BUPT_PASSWORD", "")
	t.Setenv("BUPT_PASSWORD_FILE", path+"-missing")
	if _, err := configure(true); err == nil || strings.Contains(err.Error(), path) {
		t.Fatal("missing file")
	}
	for _, value := range []string{"", "\n", "a\nb", "a\x00b", strings.Repeat("a", 4097)} {
		t.Setenv("BUPT_PASSWORD_FILE", path)
		if err := os.WriteFile(path, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := configure(true); err == nil {
			t.Fatal("invalid secret accepted")
		}
	}
	for _, value := range []string{"0", "12", "-4s", "6m"} {
		t.Setenv("RETRY_INTERVAL", value)
		if _, err := configure(false); err == nil {
			t.Fatal(value)
		}
	}
}

func TestCLI(t *testing.T) {
	clean(t)
	for _, args := range [][]string{nil, {"login"}, {"bad"}, {"check", "extra"}} {
		if code := run(t.Context(), args, io.Discard, io.Discard); code != 2 {
			t.Fatal(args, code)
		}
	}
	for _, cmd := range []string{"--version", "help"} {
		var buf bytes.Buffer
		if run(t.Context(), []string{cmd}, &buf, io.Discard) != 0 || !strings.Contains(buf.String(), "bupt-net-auth") {
			t.Fatal(cmd)
		}
	}
}
