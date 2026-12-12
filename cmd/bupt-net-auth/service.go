package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/wiederholung/bupt-net-auth/internal/portal"
	"github.com/wiederholung/bupt-net-auth/internal/probe"
)

type service struct {
	config
	checkNetwork func(context.Context, time.Duration) probe.Result
	login        func(context.Context, string, string, string, time.Duration) portal.Result
	sleep        func(context.Context, time.Duration) bool
	log          io.Writer
	last         string
	failures     int
	attempts     int
	rejected     bool
}

func (s *service) event(state string) {
	if s.last != state {
		fmt.Fprintln(s.log, time.Now().UTC().Format(time.RFC3339), state)
		s.last = state
	}
}

func (s *service) backoff() time.Duration {
	delay := min(s.retry<<s.failures, 5*time.Minute)
	if delay < 5*time.Minute {
		s.failures++
	}
	return delay
}

func (s *service) online() (bool, time.Duration) {
	s.failures, s.attempts = 0, 0
	s.event("network=online")
	return true, s.check
}

// A cycle starts with fresh network evidence and makes at most one submission.
// Never infer successful Internet access from the gateway alone.
func (s *service) cycle(ctx context.Context) (bool, time.Duration) {
	if s.rejected {
		return false, s.check
	}
	r := s.checkNetwork(ctx, s.timeout)
	if ctx.Err() != nil {
		return false, 0
	}
	if r.State == probe.Online {
		return s.online()
	}
	if r.State != probe.Required || !portal.ValidEntry(r.Entry) {
		s.event("network=unknown microsoft=" + r.Microsoft + " apple=" + r.Apple)
		return false, s.backoff()
	}
	if s.attempts >= 3 {
		s.event("auth=paused reason=unconfirmed_attempts waiting_for=online_or_restart")
		return false, s.check
	}
	result := s.login(ctx, r.Entry, s.username, s.password, s.timeout)
	if result == portal.NotSubmitted {
		s.event("network=required portal=not_submitted")
		return false, s.backoff()
	}
	s.attempts++
	if ctx.Err() != nil {
		return false, 0
	}
	if result == portal.Rejected {
		s.rejected = true
		s.event("auth=rejected action=check_credentials_and_restart")
		return false, s.check
	}
	s.event("portal=" + string(result))
	// A lost POST response can still mean the gateway accepted it. Even after
	// dial completes, allow time for connectivity to propagate.
	for _, delay := range []time.Duration{2 * time.Second, 5 * time.Second} {
		if !s.sleep(ctx, delay) {
			return false, 0
		}
		after := s.checkNetwork(ctx, s.timeout)
		if ctx.Err() != nil {
			return false, 0
		}
		if after.State == probe.Online {
			return s.online()
		}
	}
	if s.attempts >= 3 {
		s.event("auth=paused reason=unconfirmed_attempts waiting_for=online_or_restart")
		return false, s.check
	}
	s.event("network=unconfirmed")
	return false, s.backoff()
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
