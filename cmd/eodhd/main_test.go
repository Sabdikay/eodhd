// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

type result struct {
	code           int
	stdout, stderr string
}

func runCommand(t *testing.T, args ...string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), args, &stdout, &stderr)
	return result{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func wantOnlyMessage(t *testing.T, got result, code int, texts ...string) {
	t.Helper()
	if got.code != code {
		t.Errorf("exit code = %d, want %d; stderr: %s", got.code, code, got.stderr)
	}
	if got.stdout != "" {
		t.Errorf("stdout = %q, want nothing", got.stdout)
	}
	for _, text := range texts {
		if !strings.Contains(got.stderr, text) {
			t.Errorf("stderr = %q, want it to contain %q", got.stderr, text)
		}
	}
}

func TestRun_RejectsUnknownCommands(t *testing.T) {
	wantOnlyMessage(t, runCommand(t), 2, "usage", "eodhd history")
	wantOnlyMessage(t, runCommand(t, "histroy"), 2, "histroy", "eodhd history")
	wantOnlyMessage(t, runCommand(t, "version", "extra"), 2, "version")
}

func TestRun_HelpIsNotAnError(t *testing.T) {
	for _, arg := range []string{"help", "-h", "--help"} {
		wantOnlyMessage(t, runCommand(t, arg), 0, "eodhd history", "eodhd version")
	}
}
