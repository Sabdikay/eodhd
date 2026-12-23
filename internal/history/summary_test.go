// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"bufio"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// jsonString returns s as a JSON string, for paths that hold backslashes.
func jsonString(s string) string { return strconv.Quote(s) }

// bar is a made-up row for one day.
func bar(date string) string {
	return fmt.Sprintf(`{"date":%q,"open":1,"high":1,"low":1,"close":1,"adjusted_close":1,"volume":1}`, date)
}

// The sizes of the CSV header and of one row that bar makes for a six-character ticker.
const (
	headerBytes = len("ticker,date,open,high,low,close,adjusted_close,volume\n")
	barBytes    = len("AAA.US,2020-01-02,1,1,1,1,1,1\n")
)

func TestRun_SummarizesTheListedTickers(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	replies := map[string]string{
		"AAA.US": bar("2020-01-02") + "," + bar("2020-01-03") + "," + bar("2020-12-31"),
		"BBB.US": bar("2020-01-11") + "," + bar("2020-12-31"), // 10 days after from
		"CCC.US": bar("2020-01-12") + "," + bar("2020-12-31"), // 11 days after from
		"DDD.US": bar("2020-01-02") + "," + bar("2020-06-30"),
		"EEE.US": bar("2020-01-02"),
		"XXX.US": bar("2020-02-02"),
	}
	api.reply = func(w http.ResponseWriter, ticker string) { _, _ = w.Write([]byte("[" + replies[ticker] + "]")) }
	dir := filepath.Join(t.TempDir(), "data")
	mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), To: ptr("2020-12-31"), Tickers: []string{"XXX.US", "AAA.US", "DDD.US"}})
	// XXX.US leaves the list. Its file and manifest entry stay but do not count.
	writeText(t, "DDD.US\nAAA.US\nBBB.US\nCCC.US\nEEE.US\n", dir, "tickers.txt")
	writeText(t, "not a ticker's file", dir, "csv", "notes.csv")
	writeText(t, "not a ticker's file", dir, "csv", ".YYY.US.csv.ABC.tmp")
	writeText(t, "not a file", dir, "csv", "ZZZ.US.csv", "x")

	summary := mustRun(t, d, Request{Dir: dir})

	output, err := summary.JSON()
	if err != nil {
		t.Fatal(err)
	}
	want := `{"status":"complete","stop_reason":"","from":"2020-01-01","to":"2020-12-31",` +
		`"csv_glob":` + jsonString(filepath.Join(dir, "csv", "*.csv")) + `,` +
		`"manifest":` + jsonString(filepath.Join(dir, "manifest.json")) + `,` +
		`"tickers":{"total":5,"ok":3,"already_had":2,"failed":0,"not_attempted":0},` +
		`"rows":10,"bytes":` + strconv.Itoa(5*headerBytes+10*barBytes) + `,` +
		`"failures":[],` +
		`"starts_late":{"count":1,"sample":["CCC.US"]},` +
		`"last_date":{"most_common":"2020-12-31","others":2,"sample":["DDD.US","EEE.US"]},` +
		`"unlisted_files":1,` +
		`"next":"Nothing is left to download. For newer prices or other dates, copy tickers.txt to a new directory and run the command there.",` +
		`"notes":["open, high, low and close are raw; adjusted_close reflects splits and dividends; volume reflects splits",` +
		`"missing days inside a series are not detected"]}` + "\n"
	if string(output) != want {
		t.Errorf("summary = %s\nwant      %s", output, want)
	}
	if entry := readManifest(t, dir).Tickers["XXX.US"]; entry.Status != "ok" || entry.Rows != 1 {
		t.Errorf("manifest entry of the removed ticker = %+v, want it kept", entry)
	}
}

func TestRun_SamplesHoldAtMostFiveTickers(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	var tickers []string
	for i := range 20 {
		tickers = append(tickers, fmt.Sprintf("T%02d.US", i))
	}
	api.reply = func(w http.ResponseWriter, ticker string) {
		last := "2020-03-01"
		if ticker >= "T12" {
			last = "2020-03-02"
		}
		_, _ = w.Write([]byte("[" + bar(last) + "]"))
	}

	summary := mustRun(t, d, Request{Dir: t.TempDir(), From: ptr("2020-01-01"), Tickers: tickers})

	if got := summary.StartsLate; got.Count != 20 || strings.Join(got.Sample, " ") != "T00.US T01.US T02.US T03.US T04.US" {
		t.Errorf("starts_late = %+v", got)
	}
	if got := summary.LastDate; got.Others != 8 || strings.Join(got.Sample, " ") != "T12.US T13.US T14.US T15.US T16.US" {
		t.Errorf("last_date = %+v", got)
	}
}

// Two days are equally common, so the later one wins, on every run.
func TestRun_TheMostCommonLastDateIsStable(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	api.reply = func(w http.ResponseWriter, ticker string) {
		_, _ = w.Write([]byte("[" + bar(map[string]string{"A.US": "2020-03-02", "B.US": "2020-03-03"}[ticker]) + "]"))
	}
	dir := newDataset(t, d, "A.US", "B.US")
	for range 20 {
		if got := mustRun(t, d, Request{Dir: dir}).LastDate; got.MostCommon.String() != "2020-03-03" || got.Others != 1 {
			t.Fatalf("last_date = %+v", got)
		}
	}
}

func TestRun_ReportsProgressAtMostEveryTenSeconds(t *testing.T) {
	t.Parallel()
	api := newFakeAPI(t)
	d, log := newDownloader(t, api, testNow)
	clock := testNow
	d.now = func() time.Time { return clock }
	api.reply = func(w http.ResponseWriter, _ string) {
		clock = clock.Add(4 * time.Second)
		_, _ = w.Write([]byte(twoDays))
	}
	var tickers []string
	for i := range 8 {
		tickers = append(tickers, fmt.Sprintf("T%d.US", i))
	}

	mustRun(t, d, Request{Dir: filepath.Join(t.TempDir(), "data"), From: ptr("2020-01-01"), Tickers: tickers})

	// The run takes 32 seconds. The replies arrive at 4, 8, 12, ... seconds.
	if want := "3 of 8 tickers done\n6 of 8 tickers done\n"; log.String() != want {
		t.Errorf("progress = %q, want %q", log, want)
	}
}

func TestRun_FiveHundredTickersKeepEveryRow(t *testing.T) {
	t.Parallel()
	const tickerCount, rowCount = 500, 2520
	var body strings.Builder
	day := time.Date(2010, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range rowCount {
		body.WriteString(map[bool]string{true: "[", false: ","}[i == 0])
		// 8642.13579 stands for a price: no output may contain it.
		fmt.Fprintf(&body, `{"date":%q,"open":8642.13579,"high":8642.13579,"low":8642.13579,"close":8642.13579,"adjusted_close":8642.13579,"volume":8642}`,
			day.AddDate(0, 0, i).Format(time.DateOnly))
	}
	body.WriteString("]")
	api := newFakeAPI(t)
	api.reply = func(w http.ResponseWriter, _ string) { _, _ = w.Write([]byte(body.String())) }
	d, log := newDownloader(t, api, testNow)
	clock := testNow
	d.now = func() time.Time { clock = clock.Add(time.Second); return clock }
	var list strings.Builder
	for i := range tickerCount {
		fmt.Fprintf(&list, "T%03d.US\n", i)
	}
	dir := t.TempDir()
	writeText(t, list.String(), dir, "tickers.txt")

	summary := mustRun(t, d, Request{Dir: dir, From: ptr("2010-01-01")})

	files, err := filepath.Glob(summary.CSVGlob)
	if err != nil || len(files) != tickerCount {
		t.Fatalf("csv_glob matches %d files (%v), want %d", len(files), err, tickerCount)
	}
	rows := 0
	for _, name := range files {
		rows += countRows(t, name)
	}
	if want := tickerCount * rowCount; rows != want || summary.Rows != want {
		t.Errorf("rows on disk = %d, in the summary = %d; want %d", rows, summary.Rows, want)
	}
	output, err := summary.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if log.Len() == 0 {
		t.Error("no progress was written, so the check for prices proves nothing")
	}
	if text := string(output) + log.String(); strings.Contains(text, "8642") {
		t.Errorf("a price is in the output: %s", text)
	}
}

// countRows returns the number of data rows in a CSV file.
func countRows(t *testing.T, name string) int {
	t.Helper()
	file, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	lines := 0
	for scanner := bufio.NewScanner(file); scanner.Scan(); {
		lines++
	}
	return lines - 1
}
