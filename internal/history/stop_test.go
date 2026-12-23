// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRun_StopsWhenTheAPIRefusesEveryRequest(t *testing.T) {
	t.Parallel()
	cases := map[int]struct {
		reason StopReason
		next   string // a part of the advice
	}{
		401: {"bad_key", "EODHD_API_TOKEN"},
		402: {"quota_spent", "quota"},
	}
	for code, want := range cases {
		t.Run(string(want.reason), func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, log := newDownloader(t, api, testNow)
			api.reply = replies(map[string]func(http.ResponseWriter){"NONE.US": status(404), "B.US": status(code)})
			dir := filepath.Join(t.TempDir(), "data")

			summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "NONE.US", "B.US", "C.US"}})

			if summary.Status != "stopped" || summary.StopReason != want.reason {
				t.Errorf("status = %q, stop_reason = %q; want stopped, %s", summary.Status, summary.StopReason, want.reason)
			}
			if counts := (TickerCounts{Total: 4, OK: 1, Failed: 1, NotAttempted: 2}); summary.Tickers != counts {
				t.Errorf("tickers = %+v, want %+v", summary.Tickers, counts)
			}
			if len(summary.Failures) != 1 || summary.Failures[0].Kind != "not_found" {
				t.Errorf("failures = %+v, want only the one of NONE.US", summary.Failures)
			}
			if !strings.Contains(summary.Next, want.next) {
				t.Errorf("next = %q, want it to mention %q", summary.Next, want.next)
			}
			if got := api.requested(); !slices.Equal(got, []string{"A.US", "NONE.US", "B.US"}) {
				t.Errorf("requested %v, want the run to end at B.US", got)
			}
			m := readManifest(t, dir)
			if m.Status != "stopped" || m.StopReason != string(want.reason) || m.Tickers["B.US"].Status != "not_attempted" {
				t.Errorf("manifest = %+v", m)
			}
			wantNoToken(t, summary, log.String(), dir)

			// The next run forgets the reason.
			api.reply = func(w http.ResponseWriter, _ string) {
				if m := readManifest(t, dir); m.Status != "unfinished" || m.StopReason != "" {
					t.Errorf("during the next run, status = %q, stop_reason = %q; want unfinished without a reason", m.Status, m.StopReason)
				}
				text(twoDays)(w)
			}
			summary = mustRun(t, d, Request{Dir: dir})
			if m := readManifest(t, dir); summary.Status != "complete" || summary.StopReason != "" || m.Status != "complete" || m.StopReason != "" {
				t.Errorf("after the next run, summary = %+v, manifest = %+v; want complete without a reason", summary, m)
			}
		})
	}
}

// A run ends after ten tickers in a row that failed for a reason that is not
// their own.
func TestRun_StopsAfterTenFailuresInARow(t *testing.T) {
	t.Parallel()
	down := []func(http.ResponseWriter){status(429), status(503), cutOff}
	// breaks says what the tenth ticker gets, after nine failures.
	cases := map[string]struct {
		breaks       func(http.ResponseWriter)
		wantRequests int // tickers, not attempts
	}{
		"ten":                   {status(503), 10},
		"not found in between":  {status(404), 20},
		"no plan in between":    {status(403), 20},
		"no rows in between":    {text("[]"), 20},
		"bad data in between":   {text("[null]"), 20},
		"a good one in between": {text(twoDays), 20},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, _ := newDownloader(t, api, testNow)
			byTicker := map[string]func(http.ResponseWriter){}
			var tickers []string
			for i := range 25 {
				ticker := fmt.Sprintf("T%02d.US", i)
				tickers = append(tickers, ticker)
				byTicker[ticker] = down[i%len(down)]
			}
			byTicker["T09.US"] = tc.breaks
			api.reply = replies(byTicker)
			dir := filepath.Join(t.TempDir(), "data")

			summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: tickers})

			if summary.Status != "stopped" || summary.StopReason != "upstream_down" {
				t.Errorf("status = %q, stop_reason = %q; want stopped, upstream_down", summary.Status, summary.StopReason)
			}
			if got := slices.Compact(api.requested()); !slices.Equal(got, tickers[:tc.wantRequests]) {
				t.Errorf("requested %v, want the first %d tickers", got, tc.wantRequests)
			}
			if got := summary.Tickers.NotAttempted; got != 25-tc.wantRequests {
				t.Errorf("not_attempted = %d, want %d", got, 25-tc.wantRequests)
			}
			m := readManifest(t, dir)
			if m.Status != "stopped" || m.StopReason != "upstream_down" {
				t.Errorf("manifest = %+v", m)
			}
			// The last ten keep their kinds.
			kinds := []string{"rate_limited", "upstream_error", "network"}
			for i := tc.wantRequests - 9; i < tc.wantRequests; i++ {
				if i != 9 && m.Tickers[tickers[i]].Status != kinds[i%len(kinds)] {
					t.Errorf("status of %s = %q, want %q", tickers[i], m.Tickers[tickers[i]].Status, kinds[i%len(kinds)])
				}
			}
			if got := m.Tickers[tickers[tc.wantRequests]].Status; got != "not_attempted" {
				t.Errorf("status of the next ticker = %q, want not_attempted", got)
			}
		})
	}
}

func TestRun_NineFailuresInARowDoNotStopIt(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	byTicker := map[string]func(http.ResponseWriter){}
	var tickers []string
	for i := range 9 {
		tickers = append(tickers, fmt.Sprintf("T%d.US", i))
		byTicker[tickers[i]] = status(503)
	}
	api.reply = replies(byTicker)
	dir := newDataset(t, d, append(tickers, "GOOD.US")...)

	// Each run counts from zero.
	for range 2 {
		summary := mustRun(t, d, Request{Dir: dir})
		if summary.Status != "partial" || summary.StopReason != "" {
			t.Errorf("status = %q, stop_reason = %q; want partial without a reason", summary.Status, summary.StopReason)
		}
		if want := (TickerCounts{Total: 10, AlreadyHad: 1, Failed: 9}); summary.Tickers != want {
			t.Errorf("tickers = %+v, want %+v", summary.Tickers, want)
		}
	}
}

// Ten tickers that fail on every run would keep all later ones from their turn.
// The summary has to say how the user gets past them.
func TestRun_TickersThatKeepFailingCanBeMovedOutOfTheWay(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	byTicker := map[string]func(http.ResponseWriter){}
	var failing []string
	for i := range 10 {
		ticker := fmt.Sprintf("T%d.US", i)
		failing = append(failing, ticker)
		byTicker[ticker] = status(503)
	}
	api.reply = replies(byTicker)
	dir := newDataset(t, d, append(failing, "NEW.US")...)

	stuck := mustRun(t, d, Request{Dir: dir})
	if stuck.StopReason != "upstream_down" || stuck.Tickers.NotAttempted != 1 {
		t.Fatalf("stop_reason = %q, tickers = %+v; want upstream_down before NEW.US", stuck.StopReason, stuck.Tickers)
	}
	if want := "to the end of tickers.txt"; !strings.Contains(stuck.Next, want) {
		t.Errorf("next = %q, want it to contain %q", stuck.Next, want)
	}

	writeText(t, "NEW.US\n"+strings.Join(failing, "\n")+"\n", dir, "tickers.txt")
	if got := mustRun(t, d, Request{Dir: dir}).Tickers; got.OK != 1 || got.Failed != 10 {
		t.Errorf("tickers = %+v, want NEW.US to be ok", got)
	}
}
