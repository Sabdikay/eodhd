// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func wantDiskError(t *testing.T, summary *Summary, log, file string, want TickerCounts) {
	t.Helper()
	if summary.Status != "stopped" || summary.StopReason != "disk_error" {
		t.Errorf("status = %q, stop_reason = %q; want stopped, disk_error", summary.Status, summary.StopReason)
	}
	if summary.Tickers != want {
		t.Errorf("tickers = %+v, want %+v", summary.Tickers, want)
	}
	if !strings.Contains(summary.Next, "stderr") {
		t.Errorf("next = %q, want it to point to stderr", summary.Next)
	}
	if !strings.Contains(log, file) {
		t.Errorf("stderr = %q, want it to name %s", log, file)
	}
	if strings.Contains(log, testToken) {
		t.Errorf("the token leaked: %s", log)
	}
}

func blockWithDirectory(t *testing.T, path ...string) {
	t.Helper()
	name := filepath.Join(path...)
	if err := os.RemoveAll(name); err != nil {
		t.Error(err)
	}
	if err := os.MkdirAll(filepath.Join(name, "x"), 0o755); err != nil {
		t.Error(err)
	}
}

func removeBlock(t *testing.T, path ...string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(path...)); err != nil {
		t.Error(err)
	}
}

func needsLock(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions do not stop this user")
	}
}

func lock(t *testing.T, dir string) (unlock func()) {
	t.Helper()
	set := func(mode os.FileMode) {
		if err := os.Chmod(dir, mode); err != nil {
			t.Error(err)
		}
	}
	set(0o555)
	unlock = func() { set(0o755) }
	t.Cleanup(unlock)
	return unlock
}

type onWrite func(message string)

func (f onWrite) Write(p []byte) (int, error) {
	f(string(p))
	return len(p), nil
}

func TestRun_StopsWhenACSVFileCannotBeWritten(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, log := newDownloader(t, api, testNow)
	dir := newDataset(t, d, "A.US")
	api.requested()
	blockWithDirectory(t, dir, "csv", "B.US.csv")

	summary := mustRun(t, d, Request{Dir: dir, Tickers: []string{"B.US", "C.US"}})

	wantDiskError(t, summary, log.String(), "B.US.csv", TickerCounts{Total: 3, AlreadyHad: 1, NotAttempted: 2})
	if m := readManifest(t, dir); m.Status != "stopped" || m.StopReason != "disk_error" || m.Tickers["B.US"].Status != "not_attempted" {
		t.Errorf("manifest = %+v, want it stopped, with B.US not attempted", m)
	}
	removeBlock(t, dir, "csv", "B.US.csv")
	if summary = mustRun(t, d, Request{Dir: dir}); summary.Status != "complete" || summary.StopReason != "" {
		t.Errorf("the next run gives %+v, want complete", summary)
	}
	if got := api.requested(); !slices.Equal(got, []string{"B.US", "B.US", "C.US"}) {
		t.Errorf("requested %v, want B.US twice and then C.US", got)
	}
}

func TestRun_ATickerThatTheManifestCannotRecordIsNotAttempted(t *testing.T) {
	t.Parallel()
	counts := TickerCounts{Total: 3, Downloaded: 1, NotAttempted: 2}
	run := func(t *testing.T, onLog func(dir string)) (dir string) {
		api := newFakeAPI(t)
		d, _ := newDownloader(t, api, testNow)
		dir = filepath.Join(t.TempDir(), "data")
		var log strings.Builder
		d.log = onWrite(func(message string) { log.WriteString(message); onLog(dir) })
		whenStored(d, dir, "B.US", func() { blockWithDirectory(t, dir, "manifest.json") })

		summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US", "C.US"}})

		wantDiskError(t, summary, log.String(), "manifest.json", counts)
		if summary.Rows != 2 {
			t.Errorf("rows = %d, want only the 2 of A.US", summary.Rows)
		}
		if got := api.requested(); !slices.Equal(got, []string{"A.US", "B.US"}) {
			t.Errorf("requested %v, want the run to end at B.US", got)
		}
		return dir
	}
	t.Run("the manifest stays unwritable", func(t *testing.T) {
		t.Parallel()
		run(t, func(string) {})
	})
	t.Run("the last save succeeds", func(t *testing.T) {
		t.Parallel()
		dir := run(t, func(dir string) { removeBlock(t, dir, "manifest.json") })
		m := readManifest(t, dir)
		if m.StopReason != "disk_error" || m.Tickers["A.US"].Status != "ok" || m.Tickers["B.US"].Status != "not_attempted" {
			t.Errorf("manifest = %+v, want A.US ok and B.US not attempted", m)
		}
	})
}

func TestRun_AFailedLastSaveIsADiskErrorWhateverTheResult(t *testing.T) {
	t.Parallel()
	needsLock(t)
	cases := map[string]struct {
		last   func(http.ResponseWriter)
		counts TickerCounts
	}{
		"complete": {text(twoDays), TickerCounts{Total: 2, Downloaded: 2}},
		"partial":  {status(404), TickerCounts{Total: 2, Downloaded: 1, Failed: 1}},
		"stopped":  {status(401), TickerCounts{Total: 2, Downloaded: 1, NotAttempted: 1}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, log := newDownloader(t, api, testNow)
			dir := filepath.Join(t.TempDir(), "data")
			unlock := func() {}
			api.reply = replies(map[string]func(http.ResponseWriter){"B.US": func(w http.ResponseWriter) {
				if name == "stopped" {
					unlock = lock(t, dir)
				}
				tc.last(w)
			}})
			before := ""
			d.now = func() time.Time {
				if content, err := os.ReadFile(filepath.Join(dir, "manifest.json")); err == nil && before == "" &&
					strings.Count(string(content), "not_attempted") == 0 {
					before = string(content)
					unlock = lock(t, dir)
				}
				return testNow
			}

			summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US", "B.US"}})

			wantDiskError(t, summary, log.String(), "manifest.json", tc.counts)
			if m := readManifest(t, dir); m.Status != "unfinished" || m.StopReason != "" || m.Tickers["A.US"].Status != "ok" {
				t.Errorf("manifest = %+v, want its last saved state", m)
			}
			unlock()
		})
	}
}

func TestRun_StopsWhenTheFirstWritesFail(t *testing.T) {
	t.Parallel()
	t.Run("the csv directory", func(t *testing.T) {
		t.Parallel()
		api := newFakeAPI(t)
		d, log := newDownloader(t, api, testNow)
		dir := t.TempDir()
		writeText(t, "mine", dir, "csv")

		summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{"A.US"}})

		wantDiskError(t, summary, log.String(), "csv", TickerCounts{Total: 1, NotAttempted: 1})
		if m := readManifest(t, dir); m.Status != "stopped" || m.StopReason != "disk_error" {
			t.Errorf("manifest = %+v, want stopped, disk_error", m)
		}
		if got := readText(t, dir, "csv"); got != "mine" {
			t.Errorf("the user's file now holds %q", got)
		}
	})

	t.Run("the ticker list of a dataset", func(t *testing.T) {
		t.Parallel()
		needsLock(t)
		api := newFakeAPI(t)
		d, log := newDownloader(t, api, testNow)
		api.reply = replies(map[string]func(http.ResponseWriter){"B.US": status(404)})
		dir := newDataset(t, d, "A.US", "B.US")
		api.requested()
		lock(t, dir)

		summary := mustRun(t, d, Request{Dir: dir, Tickers: []string{"C.US"}})

		wantDiskError(t, summary, log.String(), "tickers.txt", TickerCounts{Total: 3, AlreadyHad: 1, NotAttempted: 2})
		if len(summary.Failures) > 0 || len(api.requested()) > 0 {
			t.Errorf("failures = %+v, want none, and no requests", summary.Failures)
		}
	})

	t.Run("the manifest of a dataset that became complete", func(t *testing.T) {
		t.Parallel()
		needsLock(t)
		api := newFakeAPI(t)
		d, log := newDownloader(t, api, testNow)
		api.reply = replies(map[string]func(http.ResponseWriter){"B.US": status(404)})
		dir := newDataset(t, d, "A.US", "B.US")
		writeText(t, "A.US\n", dir, "tickers.txt")
		lock(t, dir)

		summary := mustRun(t, d, Request{Dir: dir})

		wantDiskError(t, summary, log.String(), "manifest.json", TickerCounts{Total: 1, AlreadyHad: 1})
	})
}

func TestRun_SaysEachThingOnceWhenTheManifestCannotBeSaved(t *testing.T) {
	t.Parallel()
	needsLock(t)
	d, log := newDownloader(t, newFakeAPI(t), testNow)
	dir := t.TempDir()
	writeText(t, "A.US\n", dir, "tickers.txt")
	writeText(t, "mine", dir, "main.go")
	lock(t, dir)

	mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01")})

	if got := strings.Count(log.String(), "No .gitignore was written"); got != 1 {
		t.Errorf("the note about .gitignore occurs %d times, want once: %s", got, log)
	}
	if got := strings.Count(log.String(), "could not write"); got != 1 {
		t.Errorf("the disk error is reported %d times, want once: %s", got, log)
	}
}

func TestRun_TheFirstManifestComesWithAGitignoreAfterADiskError(t *testing.T) {
	t.Parallel()
	needsLock(t)
	d, _ := newDownloader(t, newFakeAPI(t), testNow)
	dir := t.TempDir()
	writeText(t, "A.US\n", dir, "tickers.txt")
	unlock := lock(t, dir)
	d.log = onWrite(func(string) { unlock() })

	summary := mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01")})

	if summary.StopReason != "disk_error" {
		t.Errorf("stop_reason = %q, want disk_error", summary.StopReason)
	}
	if m := readManifest(t, dir); m.StopReason != "disk_error" {
		t.Errorf("manifest = %+v, want disk_error", m)
	}
	if got := gitignoreIn(t, dir); got != "*\n" {
		t.Errorf(".gitignore = %q, want a rule for everything", got)
	}
}
