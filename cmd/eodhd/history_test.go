// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package main

import (
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// testToken stands for the user's secret. No output or file may contain it.
const testToken = "secret-token-1234"

// serve points the command at a fake API that runs handler, and sets the token.
func serve(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	previous := apiBaseURL
	apiBaseURL = srv.URL + "/api"
	t.Cleanup(func() { apiBaseURL = previous })
	t.Setenv("EODHD_API_TOKEN", testToken)
}

// serveNothing is for runs that must end before the first request.
func serveNothing(t *testing.T) {
	t.Helper()
	serve(t, func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request for %s", r.URL.Path)
	})
}

// snapshot returns every path below dir with its content; directories end in a slash.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			found[path+"/"] = ""
			return nil
		}
		content, err := os.ReadFile(path)
		found[path] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

const unfinishedManifest = `{"version":1,"from":"2020-01-01","to":"2020-12-31","status":"unfinished",` +
	`"stop_reason":"","tickers":{"AAPL.US":{"status":"not_attempted"}}}`

func TestHistory_RefusedRunsLeaveTheDirectoryAsItWas(t *testing.T) {
	const noToken = "no token"
	tomorrow := time.Now().UTC().AddDate(0, 0, 1).Format(time.DateOnly)

	cases := []struct {
		name  string
		files map[string]string
		args  []string // after "history -dir DIR"
		env   string
		code  int
		texts []string
	}{
		// Input the caller must change.
		{name: "unknown flag", args: []string{"-token", "x", "AAPL.US"}, code: 2, texts: []string{"-token"}},
		{name: "flag after a ticker", args: []string{"AAPL.US", "-from", "2020-01-01"}, code: 2,
			texts: []string{"-from", "before the first ticker"}},
		{name: "flag after a ticker, with a valid start", args: []string{"-from", "2020-01-01", "AAPL.US", "-to=2020-12-31"}, code: 2,
			texts: []string{"-to=2020-12-31", "before the first ticker"}},
		{name: "new dataset without from", args: []string{"AAPL.US"}, code: 2, texts: []string{"-from"}},
		{name: "from is not a date", args: []string{"-from", "2020-1-1", "AAPL.US"}, code: 2, texts: []string{"-from", "2020-1-1", "YYYY-MM-DD"}},
		{name: "from is empty", args: []string{"-from", "", "AAPL.US"}, code: 2, texts: []string{"-from", "YYYY-MM-DD"}},
		{name: "to does not exist in the calendar", args: []string{"-from", "2020-01-01", "-to", "2021-02-29", "AAPL.US"}, code: 2, texts: []string{"-to", "2021-02-29"}},
		{name: "to is before from", args: []string{"-from", "2020-01-02", "-to", "2020-01-01", "AAPL.US"}, code: 2, texts: []string{"2020-01-02", "2020-01-01"}},
		{name: "to is in the future", args: []string{"-from", "2020-01-01", "-to", tomorrow, "AAPL.US"}, code: 2, texts: []string{"-to", tomorrow, "yesterday"}},
		{name: "from is in the future", args: []string{"-from", tomorrow, "AAPL.US"}, code: 2, texts: []string{tomorrow}},
		{name: "no tickers", args: []string{"-from", "2020-01-01"}, code: 2, texts: []string{"no tickers"}},
		{name: "only blank and comment lines", files: map[string]string{"tickers.txt": "\n# AAPL.US\n  \n"},
			args: []string{"-from", "2020-01-01"}, code: 2, texts: []string{"no tickers"}},
		{name: "bad ticker argument", args: []string{"-from", "2020-01-01", "AAPL.US", "BRK.B.US"}, code: 2, texts: []string{`"BRK.B.US"`}},
		{name: "path in a ticker argument", args: []string{"-from", "2020-01-01", "../X.US"}, code: 2, texts: []string{`"../X.US"`}},
		{name: "bad line in the list", files: map[string]string{"tickers.txt": "AAPL.US\nAAPL\n"},
			args: []string{"-from", "2020-01-01"}, code: 2, texts: []string{"line 2", `"AAPL"`}},
		{name: "different from on an existing dataset", files: map[string]string{"manifest.json": unfinishedManifest, "tickers.txt": "AAPL.US\n"},
			args: []string{"-from", "2020-01-02"}, code: 2, texts: []string{"2020-01-02", "2020-01-01", "new directory"}},
		{name: "different to on an existing dataset", files: map[string]string{"manifest.json": unfinishedManifest, "tickers.txt": "AAPL.US\n"},
			args: []string{"-to", "2020-12-30"}, code: 2, texts: []string{"2020-12-30", "2020-12-31", "new directory"}},

		// Runs that could not start.
		{name: "missing token", args: []string{"-from", "2020-01-01", "AAPL.US"}, env: noToken, code: 4, texts: []string{"EODHD_API_TOKEN"}},
		{name: "blank token", args: []string{"-from", "2020-01-01", "AAPL.US"}, env: " \n", code: 4, texts: []string{"EODHD_API_TOKEN"}},
		{name: "missing token on an existing dataset", files: map[string]string{"manifest.json": unfinishedManifest, "tickers.txt": "AAPL.US\n"},
			args: []string{"MSFT.US"}, env: noToken, code: 4, texts: []string{"EODHD_API_TOKEN"}},
		{name: "manifest is not JSON", files: map[string]string{"manifest.json": `{"version":1,`, "tickers.txt": "AAPL.US\n"}, code: 4, texts: []string{"manifest.json"}},
		{name: "manifest is empty", files: map[string]string{"manifest.json": "", "tickers.txt": "AAPL.US\n"}, code: 4, texts: []string{"manifest.json"}},
		{name: "manifest has another version", files: map[string]string{"manifest.json": `{"version":2,"from":"2020-01-01","to":"2020-12-31"}`, "tickers.txt": "AAPL.US\n"},
			code: 4, texts: []string{"manifest.json", "version 2"}},
		{name: "manifest has no dates", files: map[string]string{"manifest.json": `{"version":1}`, "tickers.txt": "AAPL.US\n"}, code: 4, texts: []string{"manifest.json"}},
		{name: "manifest is a directory", files: map[string]string{"manifest.json/x": "", "tickers.txt": "AAPL.US\n"}, code: 4, texts: []string{"manifest.json"}},
		{name: "ticker list is a directory", files: map[string]string{"tickers.txt/x": ""}, args: []string{"-from", "2020-01-01"}, code: 4, texts: []string{"tickers.txt"}},

		// With several problems, the first check in the documented order decides.
		{name: "bad date before unreadable manifest", files: map[string]string{"manifest.json": "x"}, args: []string{"-from", "x"}, code: 2, texts: []string{"-from"}},
		{name: "unreadable manifest before bad ticker", files: map[string]string{"manifest.json": "x"}, args: []string{"bad"}, code: 4, texts: []string{"manifest.json"}},
		{name: "bad ticker before missing token", args: []string{"-from", "2020-01-01", "bad"}, env: noToken, code: 2, texts: []string{`"bad"`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			serveNothing(t)
			switch tc.env {
			case "":
			case noToken:
				t.Setenv("EODHD_API_TOKEN", "")
			default:
				t.Setenv("EODHD_API_TOKEN", tc.env)
			}
			parent := t.TempDir()
			dir := filepath.Join(parent, "data")
			writeFiles(t, dir, tc.files)
			before := snapshot(t, parent)

			got := runCommand(t, append([]string{"history", "-dir", dir}, tc.args...)...)

			wantRefused(t, got, tc.code, tc.texts...)
			if after := snapshot(t, parent); !maps.Equal(before, after) {
				t.Errorf("directory changed from %v to %v", before, after)
			}
		})
	}
}

func TestHistory_RequiresADirectory(t *testing.T) {
	serveNothing(t)
	wantRefused(t, runCommand(t, "history", "-from", "2020-01-01", "AAPL.US"), 2, "-dir")
	wantRefused(t, runCommand(t, "history", "-dir", "", "-from", "2020-01-01", "AAPL.US"), 2, "-dir")
}

func TestHistory_CannotStartWhenTheDirectoryIsAFile(t *testing.T) {
	serveNothing(t)
	file := filepath.Join(t.TempDir(), "data")
	writeFiles(t, filepath.Dir(file), map[string]string{"data": "mine"})

	wantRefused(t, runCommand(t, "history", "-dir", file, "-from", "2020-01-01", "AAPL.US"), 4, file)
	below := filepath.Join(file, "sub")
	wantRefused(t, runCommand(t, "history", "-dir", below, "-from", "2020-01-01", "AAPL.US"), 4, below)
	if got := snapshot(t, file); got[file] != "mine" {
		t.Errorf("the file changed: %v", got)
	}
}

func TestHistory_HelpIsNotAnError(t *testing.T) {
	wantRefused(t, runCommand(t, "history", "-h"), 0, "-dir", "-from", "-to", "EODHD_API_TOKEN")
}
