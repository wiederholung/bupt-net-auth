package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

type config struct {
	username, password    string
	check, retry, timeout time.Duration
}

func configure(auth bool) (config, error) {
	var c config
	for _, d := range []struct {
		name          string
		target        *time.Duration
		def, min, max time.Duration
	}{
		{"HTTP_TIMEOUT", &c.timeout, 5 * time.Second, time.Second, 15 * time.Second},
		{"CHECK_INTERVAL", &c.check, time.Minute, 10 * time.Second, time.Hour},
		{"RETRY_INTERVAL", &c.retry, 10 * time.Second, 5 * time.Second, 5 * time.Minute},
	} {
		*d.target = d.def
		if s := os.Getenv(d.name); s != "" {
			v, err := time.ParseDuration(s)
			if err != nil || v < d.min || v > d.max {
				return c, fmt.Errorf("%s must be between %s and %s", d.name, d.min, d.max)
			}
			*d.target = v
		}
	}
	if auth {
		var err error
		c.username, err = secret("BUPT_USERNAME")
		if err != nil {
			return c, err
		}
		c.password, err = secret("BUPT_PASSWORD")
		if err != nil {
			return c, err
		}
	}
	return c, nil
}

// Read a single line without stripping spaces from passwords. Error messages
// contain neither the value nor the path to the secret.
func secret(name string) (string, error) {
	value, path := os.Getenv(name), os.Getenv(name+"_FILE")
	if path != "" {
		if value != "" {
			return "", fmt.Errorf("set only one of %s and %s_FILE", name, name)
		}
		f, err := os.Open(path)
		if err != nil {
			return "", fmt.Errorf("cannot open %s_FILE", name)
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 4099))
		if err != nil {
			return "", fmt.Errorf("cannot read %s_FILE", name)
		}
		value = strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	}
	if strings.TrimSpace(value) == "" || len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
		return "", fmt.Errorf("expected a nonempty, single-line %s or %s_FILE", name, name)
	}
	return value, nil
}
