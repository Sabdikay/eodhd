// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// newDataset downloads the tickers into a new directory and returns it.
func newDataset(t *testing.T, d *Downloader, tickers ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: tickers})
	return dir
}

func TestRun_ACompleteDatasetNeedsNoRequestsAndNoToken(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	dir := newDataset(t, d, "AAPL.US", "MSFT.US")
	api.requested()
	before := readText(t, dir, "manifest.json")

	summary := mustRun(t, New(nil, io.Discard), Request{Dir: dir})

	if got := api.requested(); len(got) > 0 {
		t.Errorf("requested %v, want nothing", got)
	}
	if summary.Status != "complete" {
		t.Errorf("status = %q", summary.Status)
	}
	if after := readText(t, dir, "manifest.json"); after != before {
		t.Errorf("manifest changed from %s to %s", before, after)
	}
}

// The dataset may be on a read-only or full disk by the time it is used.
func TestRun_ACompleteDatasetNeedsNoWrites(t *testing.T) {
	needsLock(t)
	t.Parallel()
	d, log := newDownloader(t, newFakeAPI(t), testNow)
	dir := newDataset(t, d, "AAPL.US", "MSFT.US")
	log.Reset()
	defer lock(t, dir)()

	summary := mustRun(t, d, Request{Dir: dir})

	if want := (TickerCounts{Total: 2, AlreadyHad: 2}); summary.Status != "complete" || summary.StopReason != "" || summary.Tickers != want {
		t.Errorf("status = %q, stop_reason = %q, tickers = %+v; want complete and %+v", summary.Status, summary.StopReason, summary.Tickers, want)
	}
	if log.Len() > 0 {
		t.Errorf("stderr = %q, want nothing", log)
	}
}

func TestRun_FetchesOnlyWhatIsMissing(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(t *testing.T, dir string)
		want   []string
	}{
		"new ticker in the list": {func(t *testing.T, dir string) { writeText(t, "NEW.US\nA.US\nB.US\n", dir, "tickers.txt") }, []string{"NEW.US"}},
		"deleted file": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "csv", "B.US.csv")); err != nil {
				t.Fatal(err)
			}
		}, []string{"B.US"}},
		"file with another size": {func(t *testing.T, dir string) { writeText(t, "ticker,date\n", dir, "csv", "A.US.csv") }, []string{"A.US"}},
		"deleted csv directory": {func(t *testing.T, dir string) {
			if err := os.RemoveAll(filepath.Join(dir, "csv")); err != nil {
				t.Fatal(err)
			}
		}, []string{"A.US", "B.US"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, _ := newDownloader(t, api, testNow)
			dir := newDataset(t, d, "A.US", "B.US")
			api.requested()
			tc.change(t, dir)

			// Without a token there is something to download but no way to do it.
			var start *StartError
			if _, err := New(nil, io.Discard).Run(t.Context(), Request{Dir: dir}); !errors.As(err, &start) {
				t.Errorf("without a token: %v, want a *StartError", err)
			}
			mustRun(t, d, Request{Dir: dir})

			if got := api.requested(); !slices.Equal(got, tc.want) {
				t.Errorf("requested %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRun_ALaterRunKeepsTheDatesAndRetriesTheFailures(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	beforeMidnight := time.Date(2021, 3, 4, 23, 59, 0, 0, time.UTC)
	d, _ := newDownloader(t, api, beforeMidnight)
	ok := api.reply
	api.reply = replies(map[string]func(http.ResponseWriter){"B.US": status(404)})
	dir := newDataset(t, d, "A.US", "B.US")
	if m := readManifest(t, dir); m.Status != "partial" {
		t.Fatalf("status after the first run = %q, want partial", m.Status)
	}
	api.requested()

	api.reply = ok
	d.now = func() time.Time { return beforeMidnight.Add(48 * time.Hour) }
	summary := mustRun(t, d, Request{Dir: dir})

	if from, to := summary.From.String(), summary.To.String(); from != "2020-01-01" || to != "2021-03-03" {
		t.Errorf("dates = %s to %s, want 2020-01-01 to 2021-03-03", from, to)
	}
	query := api.requests[0].URL.Query()
	if query.Get("from") != "2020-01-01" || query.Get("to") != "2021-03-03" {
		t.Errorf("query = %v, want the original dates", query)
	}
	if got := api.requested(); !slices.Equal(got, []string{"B.US"}) {
		t.Errorf("requested %v, want only B.US", got)
	}
	if summary.Status != "complete" || summary.Tickers != (TickerCounts{Total: 2, OK: 1, AlreadyHad: 1}) || len(summary.Failures) > 0 {
		t.Errorf("summary = %+v, want a complete dataset without failures", summary)
	}
	// The dataset's own dates may be repeated.
	mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), To: ptr("2021-03-03")})
}

// Yesterday depends on UTC, not on the time zone of the machine.
func TestRun_TheLastDayIsYesterdayInUTC(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	west := time.FixedZone("west", -10*60*60)
	d, _ := newDownloader(t, api, time.Date(2021, 3, 4, 20, 0, 0, 0, west)) // 2021-03-05 06:00 UTC
	summary := mustRun(t, d, Request{Dir: t.TempDir(), From: ptr("2020-01-01"), Tickers: []string{"A.US"}})
	if got := summary.To.String(); got != "2021-03-04" {
		t.Errorf("to = %s, want 2021-03-04", got)
	}

	mustRun(t, d, Request{Dir: t.TempDir(), From: ptr("2020-01-01"), To: ptr("2021-03-04"), Tickers: []string{"A.US"}})
	var input *InputError
	_, err := d.Run(t.Context(), Request{Dir: t.TempDir(), From: ptr("2020-01-01"), To: ptr("2021-03-05"), Tickers: []string{"A.US"}})
	if !errors.As(err, &input) {
		t.Errorf("today as the last day: %v, want an *InputError", err)
	}
}

func TestRun_WritesGitignoreOnlyInADirectoryOfItsOwn(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		files map[string]string
		want  string // content of .gitignore after the run
	}{
		"new directory":           {nil, "*\n"},
		"only a ticker list":      {map[string]string{"tickers.txt": "A.US\n"}, "*\n"},
		"another file":            {map[string]string{"tickers.txt": "A.US\n", "main.go": "package main\n"}, ""},
		"another directory":       {map[string]string{"src/main.go": "package main\n"}, ""},
		"the user's own ignores":  {map[string]string{".gitignore": "*.tmp\n"}, "*.tmp\n"},
		"a file and own ignores ": {map[string]string{".gitignore": "*.tmp\n", "main.go": "package main\n"}, "*.tmp\n"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, log := newDownloader(t, api, testNow)
			dir := filepath.Join(t.TempDir(), "data")
			for file, content := range tc.files {
				writeText(t, content, dir, file)
			}
			api.reply = func(reply func(http.ResponseWriter, string)) func(http.ResponseWriter, string) {
				return func(w http.ResponseWriter, ticker string) {
					if got := gitignoreIn(t, dir); got != tc.want {
						t.Errorf("during the download, .gitignore = %q, want %q", got, tc.want)
					}
					reply(w, ticker)
				}
			}(api.reply)

			mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US"}})

			if got := gitignoreIn(t, dir); got != tc.want {
				t.Errorf(".gitignore = %q, want %q", got, tc.want)
			}
			if told, written := strings.Contains(log.String(), ".gitignore"), tc.want == "*\n"; told == written {
				t.Errorf("stderr = %q, want a note about .gitignore only if none was written", log)
			}

			// The question is settled by the first run.
			log.Reset()
			mustRun(t, d, Request{Dir: dir, Tickers: []string{"B.US"}})
			if log.Len() > 0 {
				t.Errorf("stderr of the second run = %q", log)
			}
		})
	}
}

// gitignoreIn returns the content of dir's .gitignore, or an empty string if there is none.
func gitignoreIn(t *testing.T, dir string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if err != nil && !os.IsNotExist(err) {
		t.Error(err)
	}
	return string(content)
}

func TestRun_RemovingABadTickerCompletesTheDataset(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	api.reply = replies(map[string]func(http.ResponseWriter){"BAD.US": status(404)})
	dir := newDataset(t, d, "A.US", "BAD.US")
	writeText(t, "A.US\n", dir, "tickers.txt")

	summary := mustRun(t, New(nil, io.Discard), Request{Dir: dir})

	if summary.Status != "complete" || summary.Tickers != (TickerCounts{Total: 1, AlreadyHad: 1}) || len(summary.Failures) > 0 {
		t.Errorf("summary = %+v, want a complete dataset without failures", summary)
	}
	if m := readManifest(t, dir); m.Status != "complete" || m.Tickers["BAD.US"].Status != "not_found" {
		t.Errorf("manifest = %+v, want complete, with the entry of BAD.US kept", m)
	}
}
