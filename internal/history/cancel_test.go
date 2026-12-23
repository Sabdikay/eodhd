// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// wantCancelled checks the summary and the manifest of a cancelled run, in
// which no ticker failed.
func wantCancelled(t *testing.T, summary *Summary, dir string, want TickerCounts) {
	t.Helper()
	if summary.Status != "stopped" || summary.StopReason != "cancelled" || len(summary.Failures) > 0 {
		t.Errorf("status = %q, stop_reason = %q, failures = %+v; want stopped, cancelled and none", summary.Status, summary.StopReason, summary.Failures)
	}
	if summary.Tickers != want {
		t.Errorf("tickers = %+v, want %+v", summary.Tickers, want)
	}
	if !strings.Contains(summary.Next, "again") {
		t.Errorf("next = %q, want it to say that the command can be run again", summary.Next)
	}
	if m := readManifest(t, dir); m.Status != "stopped" || m.StopReason != "cancelled" {
		t.Errorf("manifest status = %q, stop_reason = %q; want stopped, cancelled", m.Status, m.StopReason)
	}
}

// A cancelled run says nothing about the ticker, so it must not record one.
func TestRun_CancellingIsNotANetworkFailure(t *testing.T) {
	t.Parallel()
	cases := map[string]func(cancel func()) func(http.ResponseWriter){
		"during a request": func(cancel func()) func(http.ResponseWriter) {
			return func(http.ResponseWriter) { cancel(); time.Sleep(50 * time.Millisecond) }
		},
		"during the wait before a retry": func(cancel func()) func(http.ResponseWriter) {
			return func(w http.ResponseWriter) { time.AfterFunc(50*time.Millisecond, cancel); cutOff(w) }
		},
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, _ := newDownloader(t, api, testNow)
			d.retryWaits = []time.Duration{10 * time.Second}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			api.reply = replies(map[string]func(http.ResponseWriter){"B.US": reply(cancel)})
			dir := filepath.Join(t.TempDir(), "data")

			start := time.Now()
			summary, err := d.Run(ctx, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US", "C.US"}})
			if err != nil {
				t.Fatal(err)
			}

			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("the run took %s, want the wait to end at once", took)
			}
			if got := api.requested(); !slices.Equal(got, []string{"A.US", "B.US"}) {
				t.Errorf("requested %v, want the run to end at B.US", got)
			}
			wantCancelled(t, summary, dir, TickerCounts{Total: 3, OK: 1, NotAttempted: 2})
			m := readManifest(t, dir)
			if m.Tickers["A.US"].Status != "ok" || m.Tickers["B.US"].Status != "not_attempted" || m.Tickers["C.US"].Status != "not_attempted" {
				t.Errorf("manifest = %+v, want A.US ok and the others not attempted", m)
			}
		})
	}
}

// whenStored calls do once, while the run saves the ticker: its CSV file is in
// place, and the manifest does not record it yet. The run reads the clock then.
func whenStored(d *Downloader, dir, ticker string, do func()) {
	done := false
	d.now = func() time.Time {
		if _, err := os.Stat(filepath.Join(dir, "csv", ticker+".csv")); err == nil && !done {
			done = true
			do()
		}
		return testNow
	}
}

// The API call for the ticker is spent, so its result is kept.
func TestRun_CancellingWhileATickerIsSavedKeepsTheTicker(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		during string
		counts TickerCounts
		later  []string // what the next run requests
	}{
		"between two tickers": {"A.US", TickerCounts{Total: 3, OK: 1, NotAttempted: 2}, []string{"B.US", "C.US"}},
		"the last ticker":     {"C.US", TickerCounts{Total: 3, OK: 3}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, _ := newDownloader(t, api, testNow)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			dir := filepath.Join(t.TempDir(), "data")
			whenStored(d, dir, tc.during, cancel)

			summary, err := d.Run(ctx, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US", "C.US"}})
			if err != nil {
				t.Fatal(err)
			}

			wantCancelled(t, summary, dir, tc.counts)
			api.requested()
			if summary = mustRun(t, d, Request{Dir: dir}); summary.Status != "complete" {
				t.Errorf("status of the next run = %q, want complete", summary.Status)
			}
			if got := api.requested(); !slices.Equal(got, tc.later) {
				t.Errorf("the next run requested %v, want %v", got, tc.later)
			}
		})
	}
}

func TestRun_CancelledBeforeTheFirstRequest(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := filepath.Join(t.TempDir(), "data")

	summary, err := d.Run(ctx, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US"}})
	if err != nil {
		t.Fatal(err)
	}
	wantCancelled(t, summary, dir, TickerCounts{Total: 1, NotAttempted: 1})
	if got := api.requested(); len(got) > 0 {
		t.Errorf("requested %v, want nothing", got)
	}

	// With nothing to download, there is nothing to cancel.
	mustRun(t, d, Request{Dir: dir})
	if summary, err = d.Run(ctx, Request{Dir: dir}); err != nil || summary.Status != "complete" {
		t.Errorf("a complete dataset gives %+v, %v; want complete", summary, err)
	}
}
