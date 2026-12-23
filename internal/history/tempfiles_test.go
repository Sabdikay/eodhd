// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func leave(t *testing.T, age time.Duration, path ...string) {
	t.Helper()
	writeText(t, "left over", path...)
	changed := testNow.Add(-age)
	if err := os.Chtimes(filepath.Join(path...), changed, changed); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, path ...string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(path...))
	if err != nil && !os.IsNotExist(err) {
		t.Error(err)
	}
	return err == nil
}

const random = "4D24S2JDZDM7IA6EP7VT54AP4R"

func TestRun_RemovesItsOldTemporaryFiles(t *testing.T) {
	t.Parallel()
	const old, recent = time.Hour + time.Second, time.Hour - time.Second
	files := map[string]struct {
		age  time.Duration
		kept bool
	}{
		".manifest.json." + random + ".tmp":    {old, false},
		".tickers.txt." + random + ".tmp":      {old, false},
		"..gitignore." + random + ".tmp":       {old, false},
		"csv/.A.US.csv." + random + ".tmp":     {old, false},
		"csv/.GONE.US.csv." + random + ".tmp":  {old, false},
		"csv/.BRK-B.US.csv." + random + ".tmp": {old, false},

		".manifest.json.NEW.tmp": {recent, true},
		"csv/.A.US.csv.NEW.tmp":  {recent, true},
		"csv/.B.US.csv.NEW.tmp":  {-old, true},

		".notes.x.tmp":                          {old, true},
		"mine.tmp":                              {old, true},
		".manifest.json.tmp":                    {old, true},
		".manifest.json..tmp":                   {old, true},
		".manifest.json.a-b.tmp":                {old, true},
		"manifest.json." + random + ".tmp":      {old, true},
		".manifest.json." + random:              {old, true},
		".A.US.csv." + random + ".tmp":          {old, true},
		"csv/.manifest.json.X.tmp":              {old, true},
		"csv/.notes.csv." + random + ".tmp":     {old, true},
		"csv/.lower.us.csv." + random + ".tmp":  {old, true},
		"sub/.manifest.json." + random + ".tmp": {old, true},
		".tickers.txt.DIR.tmp/x":                {old, true},
	}
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	dir := newDataset(t, d, "A.US")
	for name, file := range files {
		leave(t, file.age, dir, name)
	}
	leave(t, old, dir, ".tickers.txt.DIR.tmp", "x")

	var start *StartError
	if _, err := New(nil, io.Discard).Run(t.Context(), Request{Dir: dir, Tickers: []string{"B.US"}}); !errors.As(err, &start) {
		t.Fatalf("without a token: %v, want a *StartError", err)
	}
	for name := range files {
		if !exists(t, dir, name) {
			t.Errorf("a run that did not start removed %s", name)
		}
	}

	mustRun(t, d, Request{Dir: dir})

	for name, file := range files {
		if got := exists(t, dir, name); got != file.kept {
			t.Errorf("%s exists = %t, want %t", name, got, file.kept)
		}
	}
}

func TestRun_GoesOnIfATemporaryFileCannotBeRemoved(t *testing.T) {
	t.Parallel()
	needsLock(t)
	d, _ := newDownloader(t, newFakeAPI(t), testNow)
	dir := newDataset(t, d, "A.US")
	leave(t, 2*time.Hour, dir, "csv", ".A.US.csv."+random+".tmp")
	lock(t, filepath.Join(dir, "csv"))

	if summary := mustRun(t, d, Request{Dir: dir}); summary.Status != "complete" {
		t.Errorf("status = %q, stop_reason = %q; want complete", summary.Status, summary.StopReason)
	}
}

func TestRun_WritesGitignoreAfterARunWasKilledDuringItsFirstWrites(t *testing.T) {
	t.Parallel()
	cases := map[string]map[string]string{
		"writing the ticker list": {".tickers.txt." + random + ".tmp": "A."},
		"writing .gitignore":      {"tickers.txt": "A.US\n", "..gitignore." + random + ".tmp": ""},
		"writing the manifest":    {"tickers.txt": "A.US\n", ".gitignore": "*\n", ".manifest.json." + random + ".tmp": "{"},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d, log := newDownloader(t, newFakeAPI(t), testNow)
			dir := t.TempDir()
			for file, content := range files {
				writeText(t, content, dir, file)
			}

			summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US"}})

			if summary.Status != "complete" {
				t.Errorf("status = %q, want complete", summary.Status)
			}
			if got := gitignoreIn(t, dir); got != "*\n" {
				t.Errorf(".gitignore = %q, want a rule for everything", got)
			}
			if log.Len() > 0 {
				t.Errorf("stderr = %q, want nothing", log)
			}
		})
	}
}
