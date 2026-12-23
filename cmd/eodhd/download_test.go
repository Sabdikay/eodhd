// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path"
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

// summaryOf reads the part of the summary that every caller acts on.
func summaryOf(t *testing.T, got result) (status, stopReason string, failures map[string]int) {
	t.Helper()
	var summary struct {
		Status     string
		StopReason string `json:"stop_reason"`
		Failures   []struct {
			Kind  string
			Count int
		}
	}
	if err := json.Unmarshal([]byte(got.stdout), &summary); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s\nstderr: %s", err, got.stdout, got.stderr)
	}
	failures = map[string]int{}
	for _, failure := range summary.Failures {
		failures[failure.Kind] = failure.Count
	}
	return summary.Status, summary.StopReason, failures
}

// Each reply repeats the token, as a server that echoes the request would.
func TestHistory_FailedTickersGiveExitCode3(t *testing.T) {
	replies := map[string]http.HandlerFunc{
		"STATUS.US": func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.URL.String(), http.StatusForbidden) },
		"HTML.US":   func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprint(w, "<html>", r.URL) },
		"TYPE.US":   func(w http.ResponseWriter, r *http.Request) { _, _ = fmt.Fprintf(w, "%q", r.URL.String()) },
		"DATE.US": func(w http.ResponseWriter, _ *http.Request) {
			_, _ = fmt.Fprintf(w, `[{"date":%q,"close":1,"adjusted_close":1}]`, testToken)
		},
		"GOOD.US": oneRow,
	}
	serve(t, func(w http.ResponseWriter, r *http.Request) { replies[path.Base(r.URL.Path)](w, r) })
	dir := filepath.Join(t.TempDir(), "data")

	got := runCommand(t, "history", "-dir", dir, "-from", "2020-01-01", "STATUS.US", "HTML.US", "TYPE.US", "DATE.US", "GOOD.US")

	status, reason, failures := summaryOf(t, got)
	if got.code != 3 || status != "partial" || reason != "" {
		t.Errorf("exit code = %d, status = %q, stop_reason = %q; want 3, partial and no reason", got.code, status, reason)
	}
	if want := map[string]int{"not_entitled": 1, "bad_data": 3}; !maps.Equal(failures, want) {
		t.Errorf("failures = %v, want %v", failures, want)
	}
	wantNoSecrets(t, got, dir)
}

func TestHistory_AStoppedRunGivesExitCode1(t *testing.T) {
	for code, want := range map[int]string{401: "bad_key", 402: "quota_spent"} {
		t.Run(want, func(t *testing.T) {
			serve(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, r.URL.String(), code) })
			dir := filepath.Join(t.TempDir(), "data")

			got := runCommand(t, "history", "-dir", dir, "-from", "2020-01-01", "AAPL.US", "MSFT.US")

			status, reason, failures := summaryOf(t, got)
			if got.code != 1 || status != "stopped" || reason != want || len(failures) > 0 {
				t.Errorf("exit code = %d, status = %q, stop_reason = %q, failures = %v; want 1, stopped, %s and none", got.code, status, reason, failures, want)
			}
			wantNoSecrets(t, got, dir)
		})
	}
}

// A directory where a file has to go makes the write fail on every system.
func TestHistory_ADiskErrorGivesExitCode1AndTheSummary(t *testing.T) {
	serve(t, oneRow)
	dir := filepath.Join(t.TempDir(), "data")
	writeFiles(t, dir, map[string]string{"csv/AAPL.US.csv/x": ""})

	got := runCommand(t, "history", "-dir", dir, "-from", "2020-01-01", "AAPL.US")

	status, reason, failures := summaryOf(t, got)
	if got.code != 1 || status != "stopped" || reason != "disk_error" || len(failures) > 0 {
		t.Errorf("exit code = %d, status = %q, stop_reason = %q, failures = %v; want 1, stopped, disk_error and none", got.code, status, reason, failures)
	}
	if !strings.Contains(got.stderr, "AAPL.US.csv") {
		t.Errorf("stderr = %q, want it to name the file", got.stderr)
	}
	wantNoSecrets(t, got, dir)
}

// This is the one test that waits as long as a user does. The client's error
// for the failed redirect names a URL with the token in its path.
func TestHistory_RetriesANetworkFailureAfterOneAndThreeSeconds(t *testing.T) {
	var arrived []time.Time
	serve(t, func(w http.ResponseWriter, r *http.Request) {
		arrived = append(arrived, time.Now())
		w.Header().Set("Location", "http://127.0.0.1:1/"+testToken+"?"+r.URL.RawQuery)
		w.WriteHeader(http.StatusFound)
	})
	dir := filepath.Join(t.TempDir(), "data")

	got := runCommand(t, "history", "-dir", dir, "-from", "2020-01-01", "AAPL.US")

	if _, _, failures := summaryOf(t, got); got.code != 3 || failures["network"] != 1 {
		t.Errorf("exit code = %d, failures = %v; want 3 and one network failure", got.code, failures)
	}
	if len(arrived) != 3 {
		t.Fatalf("the server got %d requests, want 3", len(arrived))
	}
	// There is no upper limit, because a refused connection is slow on Windows.
	for i, want := range []time.Duration{time.Second, 3 * time.Second} {
		if waited := arrived[i+1].Sub(arrived[i]); waited < want {
			t.Errorf("wait before retry %d = %s, want at least %s", i+1, waited, want)
		}
	}
	wantNoSecrets(t, got, dir)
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

// If a server sends more than it announced, net/http writes the rest to the
// standard logger, which means to stderr.
func TestBinary_DoesNotLogWhatTheServerSends(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 404 Not Found\r\nContent-Length: 2\r\n\r\nno and more: %s", r.URL)
		time.Sleep(50 * time.Millisecond)
	}))
	defer srv.Close()
	bin := buildBinary(t, "-ldflags", "-X main.apiBaseURL="+srv.URL+"/api")
	t.Setenv("EODHD_API_TOKEN", testToken)

	var stderr strings.Builder
	cmd := exec.Command(bin, "history", "-dir", filepath.Join(t.TempDir(), "data"), "-from", "2020-01-01", "AAPL.US", "MSFT.US")
	cmd.Stderr = &stderr
	out, _ := cmd.Output()

	if got := cmd.ProcessState.ExitCode(); got != 3 {
		t.Errorf("exit code = %d, want 3", got)
	}
	if output := string(out) + stderr.String(); strings.Contains(output, testToken) {
		t.Errorf("the token leaked: %s", output)
	}
}
