package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/wiederholung/bupt-net-auth/internal/portal"
	"github.com/wiederholung/bupt-net-auth/internal/probe"
)

var version = "dev"

const usage = `Usage: bupt-net-auth [run|login|check|diagnose|version|healthcheck]
  run          Monitor the current network and sign in when required (default)
  login        Run one cycle, never force a login
  check        Print online, required or unknown without using credentials
  diagnose     Include results for both IPv4 probes, without credentials
  version      Print the version
  healthcheck  Check the container loop, without network access

For run/login set BUPT_USERNAME and BUPT_PASSWORD or their _FILE variants.
Only use on a trusted BUPT network. The portal uses unencrypted HTTP.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	command := "run"
	if len(args) > 1 {
		fmt.Fprintln(errOut, usage)
		return 2
	}
	if len(args) == 1 {
		command = args[0]
	}
	switch command {
	case "help", "-h", "--help":
		fmt.Fprintln(out, usage)
		return 0
	case "version", "--version":
		fmt.Fprintln(out, "bupt-net-auth", version)
		return 0
	case "healthcheck":
		if healthy(heartbeat) {
			return 0
		}
		return 1
	case "run", "login", "check", "diagnose":
	default:
		fmt.Fprintln(errOut, usage)
		return 2
	}
	auth := command == "run" || command == "login"
	cfg, err := configure(auth)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	if !auth {
		r := probe.Check(ctx, cfg.timeout)
		if command == "check" {
			fmt.Fprintln(out, r.State)
		} else {
			fmt.Fprintf(out, "network=%s microsoft=%s apple=%s ipv4=true env_proxy=false\n", r.State, r.Microsoft, r.Apple)
		}
		if r.State != probe.Online {
			return 1
		}
		return 0
	}
	s := service{config: cfg, checkNetwork: probe.Check, login: portal.Login, sleep: sleep, log: out}
	if command == "login" {
		ok, _ := s.cycle(ctx)
		if !ok {
			return 1
		}
		return 0
	}
	_, err = os.Stat(heartbeat)
	container := err == nil
	s.event("service=started version=" + version)
	for ctx.Err() == nil {
		if container && !pulse(heartbeat, 3*time.Minute) {
			fmt.Fprintln(errOut, "cannot update heartbeat")
			return 1
		}
		cycle, cancel := context.WithTimeout(ctx, 165*time.Second)
		_, delay := s.cycle(cycle)
		cancel()
		if ctx.Err() != nil {
			break
		}
		if delay <= 0 {
			delay = s.backoff()
		}
		if container && !pulse(heartbeat, delay+time.Minute) {
			fmt.Fprintln(errOut, "cannot update heartbeat")
			return 1
		}
		if !sleep(ctx, delay) {
			break
		}
	}
	return 0
}

// The container ships an empty, writable file. Health is independent of
// Internet access so outages and bad credentials never trigger a login loop.
const heartbeat = "/run/bupt-net-auth/heartbeat"

func pulse(path string, ttl time.Duration) bool {
	deadline := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10)
	return os.WriteFile(path, []byte(deadline), 0600) == nil
}

func healthy(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	deadline, err := strconv.ParseInt(strings.TrimSpace(string(data)), 10, 64)
	return err == nil && deadline > time.Now().Unix()
}
