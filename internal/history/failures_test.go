// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paulschick/eodhd"
)

// replies answers each ticker with its own reply, and all others with twoDays.
func replies(byTicker map[string]func(http.ResponseWriter)) func(http.ResponseWriter, string) {
	return func(w http.ResponseWriter, ticker string) {
		if reply, ok := byTicker[ticker]; ok {
			reply(w)
			return
		}
		_, _ = io.WriteString(w, twoDays)
	}
}

// text replies with status 200 and body.
func text(body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { _, _ = io.WriteString(w, body) }
}

// status replies with an error status and a body that holds the token. The
// header keeps the client from waiting before it tries 429 and 5xx again.
func status(code int) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.Header().Set("Retry-After", "0")
		http.Error(w, "refused: api_token="+testToken, code)
	}
}

// cutOff promises more bytes than it sends, so the body ends too early.
func cutOff(w http.ResponseWriter) {
	w.Header().Set("Content-Length", "1000")
	_, _ = io.WriteString(w, `[{"date":"2020-01-02"`)
}

// wantNoToken checks what a run returned, printed and stored.
func wantNoToken(t *testing.T, summary *Summary, log string, dir string) {
	t.Helper()
	output, err := summary.JSON()
	if err != nil {
		t.Fatal(err)
	}
	all := string(output) + log + readText(t, dir, "manifest.json") + readText(t, dir, "tickers.txt")
	if strings.Contains(all, testToken) {
		t.Errorf("the token leaked: %s", all)
	}
}

func TestRun_RecordsEachKindOfFailureAndGoesOn(t *testing.T) {
	cases := map[string]struct {
		reply func(http.ResponseWriter)
		want  TickerStatus
	}{
		"404":                  {status(404), "not_found"},
		"403":                  {status(403), "not_entitled"},
		"no rows":              {text("[]"), "empty"},
		"429":                  {status(429), "rate_limited"},
		"503":                  {status(503), "upstream_error"},
		"400":                  {status(400), "upstream_error"},
		"302 without a target": {status(302), "upstream_error"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI(t)
			d, log := newDownloader(t, api, testNow)
			api.reply = replies(map[string]func(http.ResponseWriter){"B.US": tc.reply})
			dir := filepath.Join(t.TempDir(), "data")

			summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US", "C.US"}})

			if summary.Status != "partial" || summary.StopReason != "" {
				t.Errorf("status = %q, stop_reason = %q; want partial without a reason", summary.Status, summary.StopReason)
			}
			if want := (TickerCounts{Total: 3, OK: 2, Failed: 1}); summary.Tickers != want {
				t.Errorf("tickers = %+v, want %+v", summary.Tickers, want)
			}
			if len(summary.Failures) != 1 || summary.Failures[0].Kind != tc.want || summary.Failures[0].Count != 1 ||
				strings.Join(summary.Failures[0].Sample, " ") != "B.US" || summary.Failures[0].Hint == "" {
				t.Errorf("failures = %+v, want B.US as %s with a hint", summary.Failures, tc.want)
			}
			m := readManifest(t, dir)
			if m.Status != "partial" || m.StopReason != "" || m.Tickers["B.US"].Status != string(tc.want) || m.Tickers["C.US"].Status != "ok" {
				t.Errorf("manifest = %+v", m)
			}
			if _, err := os.Stat(filepath.Join(dir, "csv", "B.US.csv")); !os.IsNotExist(err) {
				t.Errorf("B.US.csv: %v, want no file", err)
			}
			wantNoToken(t, summary, log.String(), dir)
		})
	}
}

// One bad row rejects the ticker, because the client reports no error for it.
func TestRun_RejectsBadData(t *testing.T) {
	const first, last = "2020-02-03", "2020-02-28"
	row := func(date, prices string) string { return `{"date":"` + date + `",` + prices + `}` }
	cases := map[string]string{
		"null row":               `[null]`,
		"null row after a bar":   `[` + bar(first) + `,null]`,
		"invalid date":           `[` + bar(first) + `,` + bar("2020-02-30") + `]`,
		"no date":                `[{"close":1,"adjusted_close":1}]`,
		"token as a date":        `[` + bar(testToken) + `]`,
		"descending dates":       `[` + bar("2020-02-05") + `,` + bar("2020-02-04") + `]`,
		"same date twice":        `[` + bar(first) + `,` + bar(first) + `]`,
		"before the first day":   `[` + bar("2020-02-02") + `,` + bar(first) + `]`,
		"after the last day":     `[` + bar(last) + `,` + bar("2020-02-29") + `]`,
		"zero close":             `[` + row(first, `"close":0,"adjusted_close":1`) + `]`,
		"zero adjusted close":    `[` + bar(first) + `,` + row(last, `"close":1,"adjusted_close":0`) + `]`,
		"null close":             `[` + row(first, `"close":null,"adjusted_close":1`) + `]`,
		"missing adjusted close": `[` + row(first, `"close":1`) + `]`,
		"an object":              `{"error":"` + testToken + `"}`,
		"wrong type":             `[{"date":5}]`,
		"number too large":       `[` + row(first, `"close":1e999,"adjusted_close":1`) + `]`,
		"HTML page":              `<html>` + testToken,
		"JSON that ends early":   `[` + bar(first),
		"empty body":             ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI(t)
			d, log := newDownloader(t, api, testNow)
			api.reply = replies(map[string]func(http.ResponseWriter){
				"BAD.US":  text(body),
				"GOOD.US": text(`[` + bar(first) + `,` + bar(last) + `]`),
			})
			dir := filepath.Join(t.TempDir(), "data")

			summary := mustRun(t, d, Request{Dir: dir, From: ptr(first), To: ptr(last), Tickers: []string{"BAD.US", "GOOD.US"}})

			if summary.Status != "partial" || len(summary.Failures) != 1 || summary.Failures[0].Kind != "bad_data" {
				t.Errorf("status = %s, failures = %+v; want partial with bad_data", summary.Status, summary.Failures)
			}
			m := readManifest(t, dir)
			if m.Tickers["BAD.US"].Status != "bad_data" || m.Tickers["GOOD.US"].Status != "ok" {
				t.Errorf("manifest = %+v, want bad_data and ok", m)
			}
			if got := api.requested(); len(got) != 2 {
				t.Errorf("requested %v, want one request for each ticker", got)
			}
			wantNoToken(t, summary, log.String(), dir)
		})
	}
}

func TestRun_GroupsFailuresInAFixedOrder(t *testing.T) {
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	byTicker := map[string]func(http.ResponseWriter){"N.US": cutOff, "U.US": status(503), "B.US": text("[null]"), "E.US": text("[]"), "P.US": status(403)}
	tickers := []string{"N.US", "U.US", "B.US", "E.US", "P.US"}
	for _, ticker := range []string{"X7.US", "X6.US", "X5.US", "X4.US", "X3.US", "X2.US", "X1.US"} {
		byTicker[ticker] = status(404)
		tickers = append(tickers, ticker)
	}
	api.reply = replies(byTicker)

	summary := mustRun(t, d, Request{Dir: t.TempDir(), From: ptr("2020-01-01"), Tickers: tickers})

	var got []string
	for _, failure := range summary.Failures {
		got = append(got, fmt.Sprintf("%s %d %v", failure.Kind, failure.Count, failure.Sample))
	}
	want := []string{
		"not_found 7 [X7.US X6.US X5.US X4.US X3.US]",
		"not_entitled 1 [P.US]",
		"empty 1 [E.US]",
		"bad_data 1 [B.US]",
		"upstream_error 1 [U.US]",
		"network 1 [N.US]",
	}
	if !slices.Equal(got, want) {
		t.Errorf("failures = %q, want %q", got, want)
	}
	if want := "Run the command again to retry 12 tickers (1 API call each), or remove bad ones from tickers.txt."; summary.Next != want {
		t.Errorf("next = %q, want %q", summary.Next, want)
	}
	if got := summary.LastDate; !got.MostCommon.IsZero() || got.Others != 0 || got.Sample == nil {
		t.Errorf("last_date = %+v, want no date and an empty sample", got)
	}
}

func TestRun_ASingleFailureIsNamedInTheSingular(t *testing.T) {
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	api.reply = replies(map[string]func(http.ResponseWriter){"B.US": status(404)})

	summary := mustRun(t, d, Request{Dir: t.TempDir(), From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US"}})

	if want := "Run the command again to retry 1 ticker (1 API call), or remove it from tickers.txt."; summary.Next != want {
		t.Errorf("next = %q, want %q", summary.Next, want)
	}
}

// The longest tickers fill every sample, and every kind of failure occurs.
func TestRun_TheSummaryStaysShort(t *testing.T) {
	const failing, late, limit = 1000, 20, 6000
	kinds := []func(http.ResponseWriter){status(404), status(403), text("[]"), text("[null]"), status(429), status(503), cutOff}
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	byTicker := map[string]func(http.ResponseWriter){}
	var list strings.Builder
	for i := range failing + late {
		ticker := fmt.Sprintf("%032d.LONGEXCHANGE", i) // 45 characters, the most that are allowed
		list.WriteString(ticker + "\n")
		byTicker[ticker] = kinds[i%len(kinds)]
		if i >= failing {
			byTicker[ticker] = text(`[` + bar([]string{"2020-06-01", "2020-06-02"}[i%2]) + `]`)
		}
	}
	api.reply = replies(byTicker)
	dir := filepath.Join(t.TempDir(), "data")
	writeText(t, list.String(), dir, "tickers.txt")

	summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01")})

	if want := (TickerCounts{Total: failing + late, OK: late, Failed: failing}); summary.Tickers != want {
		t.Errorf("tickers = %+v, want %+v", summary.Tickers, want)
	}
	if len(summary.Failures) != len(kinds) || len(summary.StartsLate.Sample) != 5 || len(summary.LastDate.Sample) != 5 {
		t.Errorf("summary = %+v, want every kind of failure and full samples", summary)
	}
	output, err := summary.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(output, &parsed); err != nil {
		t.Errorf("the summary is not valid JSON: %v", err)
	}
	quotedDir := strings.Trim(jsonString(dir), `"`)
	if got := len(strings.ReplaceAll(string(output), quotedDir, "")); got >= limit {
		t.Errorf("the summary has %d characters without the directory, want fewer than %d", got, limit)
	} else {
		t.Logf("%d characters", got)
	}
}

func TestRun_RetriesNetworkFailuresTwice(t *testing.T) {
	cases := map[string]struct {
		replies      []func(http.ResponseWriter) // the last one repeats
		wantStatus   string
		wantRequests int
		timeout      time.Duration // of one request, if not 0
	}{
		"cut-off body":              {[]func(http.ResponseWriter){cutOff}, "network", 3, 0},
		"no reply":                  {[]func(http.ResponseWriter){func(http.ResponseWriter) { panic(http.ErrAbortHandler) }}, "network", 3, 0},
		"timeout":                   {[]func(http.ResponseWriter){func(http.ResponseWriter) { time.Sleep(300 * time.Millisecond) }}, "network", 3, 100 * time.Millisecond},
		"second attempt succeeds":   {[]func(http.ResponseWriter){cutOff, text(twoDays)}, "ok", 2, 0},
		"third attempt succeeds":    {[]func(http.ResponseWriter){cutOff, cutOff, text(twoDays)}, "ok", 3, 0},
		"second attempt finds none": {[]func(http.ResponseWriter){cutOff, status(404)}, "not_found", 2, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI(t)
			d, _ := newDownloader(t, api, testNow)
			if tc.timeout > 0 {
				if err := eodhd.SetTimeout(tc.timeout)(d.client); err != nil {
					t.Fatal(err)
				}
			}
			var attempts atomic.Int32
			api.reply = func(w http.ResponseWriter, _ string) {
				tc.replies[min(int(attempts.Add(1)), len(tc.replies))-1](w)
			}
			dir := filepath.Join(t.TempDir(), "data")

			mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US"}})

			if got := readManifest(t, dir).Tickers["A.US"].Status; got != tc.wantStatus {
				t.Errorf("status = %q, want %q", got, tc.wantStatus)
			}
			if got := len(api.requested()); got != tc.wantRequests {
				t.Errorf("the server got %d requests, want %d", got, tc.wantRequests)
			}
		})
	}
}

// A cancelled run says nothing about the ticker, so it must not record one.
func TestRun_CancellingIsNotANetworkFailure(t *testing.T) {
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
			api := newFakeAPI(t)
			d, _ := newDownloader(t, api, testNow)
			d.retryWaits = []time.Duration{10 * time.Second}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			api.reply = replies(map[string]func(http.ResponseWriter){"B.US": reply(cancel)})
			dir := filepath.Join(t.TempDir(), "data")

			start := time.Now()
			_, _ = d.Run(ctx, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US", "C.US"}})

			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("the run took %s, want the wait to end at once", took)
			}
			if got := api.requested(); !slices.Equal(got, []string{"A.US", "B.US"}) {
				t.Errorf("requested %v, want the run to end at B.US", got)
			}
			m := readManifest(t, dir)
			if m.Tickers["A.US"].Status != "ok" || m.Tickers["B.US"].Status != "not_attempted" || m.Tickers["C.US"].Status != "not_attempted" {
				t.Errorf("manifest = %+v, want A.US ok and the others not attempted", m)
			}
		})
	}
}
