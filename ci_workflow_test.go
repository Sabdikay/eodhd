// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestCIWorkflow_KeepsTheCheckNamesThatMasterRequires(t *testing.T) {
	required := []string{
		"build (go.mod)", "build (stable)",
		"gofmt (go.mod)", "gofmt (stable)",
		"lint (go.mod)", "lint (stable)",
		"test (go.mod)", "test (stable)",
		"vet (go.mod)", "vet (stable)",
	}

	content, err := os.ReadFile(".github/workflows/ci.yml")
	if err != nil {
		t.Fatal(err)
	}
	workflow := strings.ReplaceAll(string(content), "\r\n", "\n")
	job := regexp.MustCompile(`(?m)^  check:\n(?:(?:    .*)?\n)+`).FindString(workflow)
	if !strings.Contains(job, "\n    name: ${{ matrix.check }} (${{ matrix.go }})\n") {
		t.Fatal("the check job no longer builds its names from matrix.check and matrix.go")
	}

	var got []string
	for _, check := range matrixValues(t, job, "check") {
		for _, version := range matrixValues(t, job, "go") {
			got = append(got, check+" ("+version+")")
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, required) {
		t.Errorf("check names = %q, want %q; no pull request can merge until the branch protection of master requires the new names", got, required)
	}
}

func matrixValues(t *testing.T, job, key string) []string {
	t.Helper()
	list := regexp.MustCompile(`(?m)^        ` + key + `: \[(.*)\]$`).FindStringSubmatch(job)
	if list == nil {
		t.Fatalf("the check job has no %s list in its matrix", key)
	}
	return strings.Split(list[1], ", ")
}
