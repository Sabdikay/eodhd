// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package main

import (
	"debug/buildinfo"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// buildBinary compiles the command as a user would get it and returns its path.
func buildBinary(t *testing.T, flags ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "eodhd.exe")
	args := append([]string{"build", "-o", bin}, flags...)
	if out, err := exec.Command("go", append(args, ".")...).CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestBinary_VersionMatchesItsBuildInformation(t *testing.T) {
	bin := buildBinary(t)
	info, err := buildinfo.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}

	out, err := exec.Command(bin, "version").Output()
	if err != nil {
		t.Fatal(err)
	}

	got := strings.TrimSuffix(string(out), "\n")
	if got == "" || got != info.Main.Version {
		t.Errorf("version printed %q, want %q", got, info.Main.Version)
	}
}
