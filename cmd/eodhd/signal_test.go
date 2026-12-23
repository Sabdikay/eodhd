// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

//go:build unix

package main

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// heldAPI is a fake API that tells when a request arrives, and can leave it
// without a reply.
type heldAPI struct {
	server *httptest.Server
	bin    string // the command, built to use this API

	mu       sync.Mutex
	received []string
	awaited  string // the ticker whose next request closes arrived
	arrived  chan struct{}
	hold     bool // that request gets no reply
}

func newHeldAPI(t *testing.T) *heldAPI {
	t.Helper()
	api := &heldAPI{}
	api.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ticker := filepath.Base(r.URL.Path)
		api.mu.Lock()
		api.received = append(api.received, ticker)
		held := false
		if api.awaited == ticker {
			held = api.hold
			api.awaited = ""
			close(api.arrived)
		}
		api.mu.Unlock()
		if held {
			<-r.Context().Done()
			return
		}
		// Each ticker has its own prices, so that mixed-up files are noticed.
		_, _ = fmt.Fprintf(w, `[{"date":"2020-01-02","open":1,"high":1,"low":1,"close":1.5,"adjusted_close":%d.25,"volume":7}]`, ticker[1])
	}))
	t.Cleanup(api.server.Close)
	api.bin = buildBinary(t, "-ldflags", "-X main.apiBaseURL="+api.server.URL+"/api")
	return api
}

// next returns a channel that is closed when the next request for ticker
// arrives. With hold, that request gets no reply.
func (api *heldAPI) next(ticker string, hold bool) <-chan struct{} {
	api.mu.Lock()
	defer api.mu.Unlock()
	api.awaited, api.hold, api.arrived = ticker, hold, make(chan struct{})
	return api.arrived
}

// requested returns the tickers requested since the last call, in order.
func (api *heldAPI) requested() []string {
	api.mu.Lock()
	defer api.mu.Unlock()
	received := api.received
	api.received = nil
	return received
}

func (api *heldAPI) command(stdout, stderr *bytes.Buffer, dir string) *exec.Cmd {
	cmd := exec.Command(api.bin, append([]string{"history", "-dir", dir, "-from", "2020-01-01", "-to", "2020-12-31"}, signalTickers...)...)
	cmd.Env = append(os.Environ(), "EODHD_API_TOKEN="+testToken)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd
}

// run runs the command to its end.
func (api *heldAPI) run(t *testing.T, dir string) result {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := api.command(&stdout, &stderr, dir)
	if err := cmd.Run(); err != nil && cmd.ProcessState == nil {
		t.Fatal(err)
	}
	return result{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
}

var signalTickers = []string{"TA.US", "TB.US", "TC.US", "TD.US", "TE.US", "TF.US"}

// csvFiles returns the finished CSV files in a dataset, by name.
func csvFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "csv", "*.csv"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(path)] = string(content)
	}
	return files
}

func manifestOf(t *testing.T, dir string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(content)
}

func waitFor(t *testing.T, what string, event <-chan struct{}) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(20 * time.Second):
		t.Fatalf("waited too long for %s", what)
	}
}

// The signal arrives while the fourth ticker's request has no reply yet.
func TestBinary_ASignalLeavesADatasetThatTheSameCommandFinishes(t *testing.T) {
	api := newHeldAPI(t)
	uninterrupted := filepath.Join(t.TempDir(), "data")
	if got := api.run(t, uninterrupted); got.code != 0 {
		t.Fatalf("exit code of the uninterrupted run = %d: %s", got.code, got.stderr)
	}
	want := csvFiles(t, uninterrupted)
	if len(want) != len(signalTickers) {
		t.Fatalf("the uninterrupted run wrote %d files, want %d", len(want), len(signalTickers))
	}

	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGKILL} {
		t.Run(sig.String(), func(t *testing.T) {
			api.requested()
			dir := filepath.Join(t.TempDir(), "data")
			var stdout, stderr bytes.Buffer
			cmd := api.command(&stdout, &stderr, dir)
			held := api.next("TD.US", true)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the request for TD.US", held)
			sent := time.Now()
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()

			if took := time.Since(sent); took > 5*time.Second {
				t.Errorf("the run ended %s after the signal, want it to end quickly", took)
			}
			got := result{code: cmd.ProcessState.ExitCode(), stdout: stdout.String(), stderr: stderr.String()}
			if sig == syscall.SIGKILL {
				if got.stdout != "" || !strings.Contains(manifestOf(t, dir), `"status":"unfinished"`) {
					t.Errorf("stdout = %q, manifest = %s; want nothing and an unfinished dataset", got.stdout, manifestOf(t, dir))
				}
			} else {
				status, reason, failures := summaryOf(t, got)
				if got.code != 1 || status != "stopped" || reason != "cancelled" || len(failures) > 0 {
					t.Errorf("exit code = %d, status = %q, stop_reason = %q, failures = %v; want 1, stopped, cancelled and none", got.code, status, reason, failures)
				}
				if manifest := manifestOf(t, dir); !strings.Contains(manifest, `"stop_reason":"cancelled"`) || !strings.Contains(manifest, `"TD.US":{"status":"not_attempted"}`) {
					t.Errorf("manifest = %s, want it cancelled, with TD.US not attempted", manifest)
				}
			}
			if got := api.requested(); !slices.Equal(got, signalTickers[:4]) {
				t.Errorf("requested %v, want the first four tickers", got)
			}
			wantNoSecrets(t, got, dir)

			if got := api.run(t, dir); got.code != 0 {
				t.Errorf("exit code of the next run = %d: %s", got.code, got.stderr)
			}
			if got := api.requested(); !slices.Equal(got, signalTickers[3:]) {
				t.Errorf("the next run requested %v, want %v", got, signalTickers[3:])
			}
			if files := csvFiles(t, dir); !maps.Equal(files, want) {
				t.Errorf("CSV files = %v, want those of an uninterrupted run, %v", files, want)
			}
		})
	}
}

// A kill can come at any moment, such as between the writes for one ticker.
func TestBinary_AKillAtAnyMomentCostsAtMostOneRequest(t *testing.T) {
	api := newHeldAPI(t)
	uninterrupted := filepath.Join(t.TempDir(), "data")
	first := api.next("TA.US", false)
	started := make(chan time.Time, 1)
	go func() { <-first; started <- time.Now() }()
	if got := api.run(t, uninterrupted); got.code != 0 {
		t.Fatalf("exit code of the uninterrupted run = %d: %s", got.code, got.stderr)
	}
	length := time.Since(<-started)
	want := csvFiles(t, uninterrupted)

	const kills = 20
	during := 0
	for i := range kills {
		api.requested()
		dir := filepath.Join(t.TempDir(), "data")
		var stdout, stderr bytes.Buffer
		cmd := api.command(&stdout, &stderr, dir)
		first := api.next("TA.US", false)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the first request", first)
		time.Sleep(length * time.Duration(i) / kills)
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		before := api.requested()
		if n := len(before); n > 0 && n < len(signalTickers) {
			during++
		}

		if got := api.run(t, dir); got.code != 0 || got.stderr != "" {
			t.Errorf("the run after a kill gives exit code %d, stderr %q; want 0 and nothing", got.code, got.stderr)
		}

		// Requests go in list order, so those of the next run start again at
		// the killed run's last ticker or after it. That is one ticker at most.
		again := api.requested()
		if len(before)+len(again) > len(signalTickers)+1 {
			t.Errorf("before the kill %v were requested, and after it %v; want at most one twice", before, again)
		}
		if files := csvFiles(t, dir); !maps.Equal(files, want) {
			t.Errorf("CSV files = %v, want %v", files, want)
		}
	}
	if during == 0 {
		t.Error("no kill came during the downloads, so this test proves nothing")
	}
	t.Logf("%d of %d kills came during the downloads", during, kills)
}

// The first signal waits for the last writes. If they hang, a second one must
// end the process. Here a full pipe keeps the summary from being printed.
func TestBinary_ASecondSignalEndsAHangingRun(t *testing.T) {
	api := newHeldAPI(t)
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close(); _ = writer.Close() }()
	fillPipe(t, writer)

	dir := filepath.Join(t.TempDir(), "data")
	var stderr bytes.Buffer
	cmd := api.command(nil, &stderr, dir)
	cmd.Stdout = writer
	held := api.next("TA.US", true)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	go func() { _ = cmd.Wait(); close(ended) }()
	defer func() { _ = cmd.Process.Kill(); <-ended }()
	waitFor(t, "the request for TA.US", held)

	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); !strings.Contains(manifestOf(t, dir), `"cancelled"`); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the first signal did not cancel the run")
		}
	}
	select {
	case <-ended:
		t.Fatal("the run ended although its summary could not be printed, so this test proves nothing")
	case <-time.After(200 * time.Millisecond):
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the end of the process", ended)
	if status, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGINT {
		t.Errorf("the process ended with %s, want an interrupt", cmd.ProcessState)
	}
}

// fillPipe writes to an empty pipe until it holds as much as it can. It uses no
// deadline, because on a busy machine one could pass before the pipe is full.
func fillPipe(t *testing.T, writer *os.File) {
	t.Helper()
	conn, err := writer.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var writeErr error
	err = conn.Write(func(fd uintptr) bool {
		for writeErr == nil || errors.Is(writeErr, syscall.EINTR) {
			_, writeErr = syscall.Write(int(fd), make([]byte, 64*1024))
		}
		return true
	})
	if err != nil || !errors.Is(writeErr, syscall.EAGAIN) {
		t.Fatalf("cannot fill the pipe: %v, %v", err, writeErr)
	}
}
