// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// price is a made-up price that no output may contain.
const price = "8642.13579"

// oneRow is a valid reply that carries the token wherever a server could echo it.
func oneRow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Echo", r.URL.String())
	_, _ = fmt.Fprintf(w, `[{"date":"2020-01-02","open":%[1]s,"high":%[1]s,"low":%[1]s,"close":%[1]s,"adjusted_close":%[1]s,"volume":1,"url":%[2]q}]`,
		price, r.URL.String())
}

// wantNoSecrets checks the output and every file below dir for the token, and
// the output for prices.
func wantNoSecrets(t *testing.T, got result, dir string) {
	t.Helper()
	for _, secret := range []string{testToken, price} {
		if strings.Contains(got.stdout+got.stderr, secret) {
			t.Errorf("the output contains %q: stdout %s, stderr %s", secret, got.stdout, got.stderr)
		}
	}
	for path, content := range snapshot(t, dir) {
		if strings.Contains(path+content, testToken) {
			t.Errorf("%s contains the token: %s", path, content)
		}
	}
}

func TestHistory_PrintsOneJSONObjectForACompleteDataset(t *testing.T) {
	requests := 0
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		if got := r.URL.Query().Get("api_token"); got != testToken {
			t.Errorf("api_token = %q", got)
		}
		oneRow(w, r)
	})
	dir := filepath.Join(t.TempDir(), "data")

	for _, want := range []struct{ ok, alreadyHad int }{{2, 0}, {0, 2}} {
		got := runCommand(t, "history", "-dir", dir, "-from", "2020-01-01", "-to", "2020-12-31", "AAPL.US", "MSFT.US")

		if got.code != 0 || got.stderr != "" {
			t.Fatalf("exit code = %d, stderr = %q; want 0 and nothing", got.code, got.stderr)
		}
		var summary struct {
			Status  string
			Tickers struct {
				OK         int
				AlreadyHad int `json:"already_had"`
			}
		}
		if err := json.Unmarshal([]byte(got.stdout), &summary); err != nil {
			t.Fatalf("stdout is not one JSON object: %v\n%s", err, got.stdout)
		}
		if summary.Status != "complete" || summary.Tickers.OK != want.ok || summary.Tickers.AlreadyHad != want.alreadyHad {
			t.Errorf("summary = %s, want complete with %+v", got.stdout, want)
		}
		wantNoSecrets(t, got, dir)
	}
	if requests != 2 {
		t.Errorf("the server got %d requests, want 2", requests)
	}

	t.Setenv("EODHD_API_TOKEN", "")
	if got := runCommand(t, "history", "-dir", dir); got.code != 0 {
		t.Errorf("without a token, a complete dataset gives exit code %d: %s", got.code, got.stderr)
	}
}

func TestHistory_AFailedTickerEndsTheRunWithoutJSON(t *testing.T) {
	replies := map[string]http.HandlerFunc{
		"error status": func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.URL.String(), http.StatusForbidden) },
		"not JSON":     func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, "<html>", r.URL) },
		"wrong type":   func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprintf(w, "%q", r.URL.String()) },
		"token as a date": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, `[{"date":%q,"close":1,"adjusted_close":1}]`, testToken)
		},
		"redirect that fails": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", "http://127.0.0.1:1/"+testToken+"?"+r.URL.RawQuery)
			w.WriteHeader(http.StatusFound)
		},
		"connection closed": func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
	}
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			serve(t, reply)
			dir := filepath.Join(t.TempDir(), "data")

			got := runCommand(t, "history", "-dir", dir, "-from", "2020-01-01", "AAPL.US")

			wantRefused(t, got, 1, "AAPL.US")
			wantNoSecrets(t, got, dir)
		})
	}
}

// The client offers no way to read its timeout back, and waiting for it would
// take 30 seconds.
func TestNewClient_LimitsEachAttemptToThirtySeconds(t *testing.T) {
	client, err := newClient(testToken)
	if err != nil {
		t.Fatal(err)
	}
	timeout := reflect.ValueOf(client).Elem().FieldByName("client").Elem().FieldByName("HTTPClient").Elem().FieldByName("Timeout")
	if got := time.Duration(timeout.Int()); got != 30*time.Second {
		t.Errorf("timeout = %s, want 30s", got)
	}
}

// Runs the compiled command, so that main itself and the way test builds set
// the API address are covered.
func TestBinary_DownloadsADataset(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(oneRow))
	defer srv.Close()
	bin := buildBinary(t, "-ldflags", "-X main.apiBaseURL="+srv.URL+"/api")
	t.Setenv("EODHD_API_TOKEN", testToken)
	parent := t.TempDir()

	cmd := exec.Command(bin, "history", "-dir", "data", "-from", "2020-01-01", "AAPL.US")
	cmd.Dir = parent
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v; stdout: %s", err, out)
	}

	var summary struct {
		CSVGlob string `json:"csv_glob"`
	}
	if err := json.Unmarshal(out, &summary); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, out)
	}
	if files, err := filepath.Glob(summary.CSVGlob); !filepath.IsAbs(summary.CSVGlob) || len(files) != 1 {
		t.Errorf("csv_glob %s matches %v (%v), want an absolute path that matches one file", summary.CSVGlob, files, err)
	}

	cmd = exec.Command(bin, "history", "-dir", "data", "-from", "2020-01-02")
	cmd.Dir = parent
	_ = cmd.Run()
	if got := cmd.ProcessState.ExitCode(); got != 2 {
		t.Errorf("exit code for another -from = %d, want 2", got)
	}
}
