// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/paulschick/eodhd"
)

// testToken stands for the user's secret. No output or file may contain it.
const testToken = "secret-token-1234"

// twoDays is a made-up reply with two trading days.
const twoDays = `[{"date":"2020-01-02","open":296.24,"high":300.6,"low":295.19,"close":300.35,"adjusted_close":72.4683,"volume":135480400},` +
	`{"date":"2020-01-03","open":0.000012,"high":300.58,"low":296.5,"close":297.43,"adjusted_close":71.7638,"volume":146322800.5}]`

// fakeAPI answers requests for daily prices and records them.
type fakeAPI struct {
	server *httptest.Server

	mu       sync.Mutex
	requests []*http.Request
	// reply answers the request for one ticker.
	reply func(w http.ResponseWriter, ticker string)
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	api := &fakeAPI{reply: func(w http.ResponseWriter, _ string) { _, _ = w.Write([]byte(twoDays)) }}
	api.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.mu.Lock()
		api.requests = append(api.requests, r)
		api.mu.Unlock()
		api.reply(w, tickerOf(r))
	}))
	t.Cleanup(api.server.Close)
	return api
}

func tickerOf(r *http.Request) string { return strings.TrimPrefix(r.URL.Path, "/eod/") }

// requested returns the tickers requested since the last call, in order.
func (api *fakeAPI) requested() []string {
	api.mu.Lock()
	defer api.mu.Unlock()
	var tickers []string
	for _, r := range api.requests {
		tickers = append(tickers, tickerOf(r))
	}
	api.requests = nil
	return tickers
}

// newDownloader returns a Downloader for api whose clock stands at now, and its log.
func newDownloader(t *testing.T, api *fakeAPI, now time.Time) (*Downloader, *bytes.Buffer) {
	t.Helper()
	client, err := eodhd.NewClient(testToken, eodhd.SetBaseURL(api.server.URL))
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	d := New(client, &log)
	d.now = func() time.Time { return now }
	return d, &log
}

var testNow = time.Date(2021, 3, 4, 15, 0, 0, 0, time.UTC)

func mustRun(t *testing.T, d *Downloader, req Request) *Summary {
	t.Helper()
	summary, err := d.Run(t.Context(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	return summary
}

func readText(t *testing.T, path ...string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func writeText(t *testing.T, content string, path ...string) {
	t.Helper()
	name := filepath.Join(path...)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// savedManifest is the manifest as another program would read it.
type savedManifest struct {
	Version    int    `json:"version"`
	From       string `json:"from"`
	To         string `json:"to"`
	Status     string `json:"status"`
	StopReason string `json:"stop_reason"`
	Tickers    map[string]struct {
		Status    string `json:"status"`
		Rows      int    `json:"rows"`
		Bytes     int64  `json:"bytes"`
		FirstDate string `json:"first_date"`
		LastDate  string `json:"last_date"`
		FetchedAt string `json:"fetched_at"`
	} `json:"tickers"`
}

func readManifest(t *testing.T, dir string) savedManifest {
	t.Helper()
	var m savedManifest
	if err := json.Unmarshal([]byte(readText(t, dir, "manifest.json")), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func ptr(s string) *string { return &s }

func TestRun_WritesOneCSVFilePerTicker(t *testing.T) {
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	dir := filepath.Join(t.TempDir(), "new", "data")

	mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), To: ptr("2020-12-31"), Tickers: []string{"msft.us", "AAPL.US"}})

	want := "ticker,date,open,high,low,close,adjusted_close,volume\n" +
		"MSFT.US,2020-01-02,296.24,300.6,295.19,300.35,72.4683,135480400\n" +
		"MSFT.US,2020-01-03,0.000012,300.58,296.5,297.43,71.7638,146322800.5\n"
	if got := readText(t, dir, "csv", "MSFT.US.csv"); got != want {
		t.Errorf("CSV = %q, want %q", got, want)
	}
	if got := readText(t, dir, "tickers.txt"); got != "MSFT.US\nAAPL.US\n" {
		t.Errorf("tickers.txt = %q", got)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "csv"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("csv holds %v, want exactly the two CSV files", entries)
	}

	m := readManifest(t, dir)
	if m.Version != 1 || m.From != "2020-01-01" || m.To != "2020-12-31" || m.Status != "complete" || m.StopReason != "" {
		t.Errorf("manifest = %+v", m)
	}
	entry := m.Tickers["MSFT.US"]
	if entry.Status != "ok" || entry.Rows != 2 || entry.Bytes != int64(len(want)) || entry.FirstDate != "2020-01-02" ||
		entry.LastDate != "2020-01-03" || entry.FetchedAt != "2021-03-04T15:00:00Z" {
		t.Errorf("manifest entry = %+v", entry)
	}
}

func TestRun_RequestsJSONInListOrder(t *testing.T) {
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	var mu sync.Mutex
	open := 0
	api.reply = func(w http.ResponseWriter, ticker string) {
		mu.Lock()
		open++
		if open > 1 {
			t.Errorf("the request for %s overlaps another one", ticker)
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		open--
		mu.Unlock()
		_, _ = w.Write([]byte(twoDays))
	}
	dir := t.TempDir()
	writeText(t, "ZZZ.US\nM&M.NSE\nBRK-B.US\n", dir, "tickers.txt")

	mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"0700.HK"}})

	for _, r := range api.requests {
		query := r.URL.Query()
		if query.Get("fmt") != "json" || query.Get("from") != "2020-01-01" || query.Get("to") != "2021-03-03" || query.Get("api_token") != testToken {
			t.Errorf("query for %s = %v", r.URL.Path, query)
		}
	}
	want := []string{"ZZZ.US", "M&M.NSE", "BRK-B.US", "0700.HK"}
	if got := api.requested(); !slices.Equal(got, want) {
		t.Errorf("requested %v, want %v", got, want)
	}
}

func TestRun_SavesTheManifestBeforeAndAfterEachTicker(t *testing.T) {
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	dir := t.TempDir()
	var seen []string
	api.reply = func(w http.ResponseWriter, _ string) {
		m := readManifest(t, dir)
		seen = append(seen, strings.Join([]string{m.Status, m.Tickers["A.US"].Status, m.Tickers["B.US"].Status}, " "))
		_, _ = w.Write([]byte(twoDays))
	}

	mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US"}})

	want := []string{"unfinished not_attempted not_attempted", "unfinished ok not_attempted"}
	if !slices.Equal(seen, want) {
		t.Errorf("manifest during the requests = %q, want %q", seen, want)
	}
}

func TestRun_AFailedTickerEndsTheRun(t *testing.T) {
	cases := map[string]func(w http.ResponseWriter){
		"not found": func(w http.ResponseWriter) { http.Error(w, "no such ticker "+testToken, http.StatusNotFound) },
		"not JSON":  func(w http.ResponseWriter) { _, _ = w.Write([]byte("<html>" + testToken)) },
		"no rows":   func(w http.ResponseWriter) { _, _ = w.Write([]byte("[]")) },
		"null row":  func(w http.ResponseWriter) { _, _ = w.Write([]byte("[null]")) },
		"token as a date": func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`[{"date":"` + testToken + `","close":1,"adjusted_close":1}]`))
		},
	}
	for name, reply := range cases {
		t.Run(name, func(t *testing.T) {
			api := newFakeAPI(t)
			d, log := newDownloader(t, api, testNow)
			api.reply = func(w http.ResponseWriter, ticker string) {
				if ticker == "B.US" {
					reply(w)
					return
				}
				_, _ = w.Write([]byte(twoDays))
			}
			dir := t.TempDir()

			summary, err := d.Run(t.Context(), Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US", "C.US"}})

			if err == nil || summary != nil {
				t.Fatalf("Run = %v, %v; want an error only", summary, err)
			}
			if got := api.requested(); !slices.Equal(got, []string{"A.US", "B.US"}) {
				t.Errorf("requested %v, want the run to end at B.US", got)
			}
			m := readManifest(t, dir)
			if m.Status != "unfinished" || m.Tickers["A.US"].Status != "ok" || m.Tickers["B.US"].Status != "not_attempted" {
				t.Errorf("manifest = %+v", m)
			}
			text := err.Error() + log.String() + readText(t, dir, "manifest.json") + readText(t, dir, "tickers.txt")
			if strings.Contains(text, testToken) {
				t.Errorf("the token leaked: %s", text)
			}
			if _, err := os.Stat(filepath.Join(dir, "csv", "B.US.csv")); !os.IsNotExist(err) {
				t.Errorf("B.US.csv: %v, want no file", err)
			}
		})
	}
}
