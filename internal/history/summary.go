// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const (
	// maxSample is how many tickers a sample names.
	maxSample = 5
	// lateStartDays is how long after From a first bar may come before the
	// ticker counts as starting late. Weekends and holidays need a few days.
	lateStartDays = 10
)

// Summary describes the dataset after a run, for a program to read. It covers
// the listed tickers only and never contains prices.
type Summary struct {
	Status       DatasetStatus `json:"status"`
	StopReason   StopReason    `json:"stop_reason"`
	From         Date          `json:"from"`
	To           Date          `json:"to"`
	CSVGlob      string        `json:"csv_glob"`
	ManifestPath string        `json:"manifest"`
	Tickers      TickerCounts  `json:"tickers"`
	Rows         int           `json:"rows"`
	Bytes        int64         `json:"bytes"`
	Failures     []Failure     `json:"failures"`
	StartsLate   StartsLate    `json:"starts_late"`
	LastDate     LastDate      `json:"last_date"`
	// UnlistedFiles counts the CSV files of tickers that are no longer listed.
	// CSVGlob still matches them.
	UnlistedFiles int `json:"unlisted_files"`
	// Next says what the caller can do now.
	Next  string   `json:"next"`
	Notes []string `json:"notes"`
}

// TickerCounts splits the listed tickers by result. Total is the sum of the others.
type TickerCounts struct {
	Total int `json:"total"`
	// OK counts tickers that this run downloaded, and AlreadyHad those that
	// were ok before it.
	OK           int `json:"ok"`
	AlreadyHad   int `json:"already_had"`
	Failed       int `json:"failed"`
	NotAttempted int `json:"not_attempted"`
}

// Failure describes all the tickers that failed in the same way.
type Failure struct {
	Kind   TickerStatus `json:"kind"`
	Count  int          `json:"count"`
	Sample []string     `json:"sample"`
	Hint   string       `json:"hint"`
}

// StartsLate describes the tickers whose prices begin well after From, such as
// new listings.
type StartsLate struct {
	Count  int      `json:"count"`
	Sample []string `json:"sample"`
}

// LastDate describes the last days of the series. Others counts the tickers
// that do not end on MostCommon, such as delisted ones.
type LastDate struct {
	MostCommon Date     `json:"most_common"`
	Others     int      `json:"others"`
	Sample     []string `json:"sample"`
}

// JSON returns the summary as one line of JSON.
func (s *Summary) JSON() ([]byte, error) { return encodeJSON(s) }

// finish ends the run: it settles the dataset status, saves the manifest and
// describes the result. The reason is empty if the run reached the end of the
// list. If the manifest cannot be saved, its last saved state stays on the disk,
// and only the summary gives the reason.
func (r *run) finish(reason StopReason) *Summary {
	r.settle(reason)
	if err := r.saveManifest(); err != nil && reason != StopDiskError {
		r.settle(r.diskError(err))
	}
	return r.summarize()
}

func (r *run) settle(reason StopReason) {
	r.manifest.StopReason = reason
	switch {
	case reason != "":
		r.manifest.Status = DatasetStopped
	case slices.ContainsFunc(r.pending, r.failed):
		r.manifest.Status = DatasetPartial
	default:
		r.manifest.Status = DatasetComplete
	}
}

func (r *run) failed(ticker string) bool { return r.manifest.Tickers[ticker].Status != StatusOK }

// summarize describes the dataset as the manifest records it now.
func (r *run) summarize() *Summary {
	s := &Summary{
		Status:        r.manifest.Status,
		StopReason:    r.manifest.StopReason,
		From:          r.manifest.From,
		To:            r.manifest.To,
		CSVGlob:       filepath.Join(r.dir, csvDir, "*"+csvSuffix),
		ManifestPath:  filepath.Join(r.dir, manifestFile),
		UnlistedFiles: r.countUnlistedFiles(),
		Notes: []string{
			"open, high, low and close are raw; adjusted_close reflects splits and dividends; volume reflects splits",
			"missing days inside a series are not detected",
		},
	}

	byStatus := map[TickerStatus][]string{} // the listed tickers, in list order
	for _, ticker := range r.list.tickers {
		entry := r.manifest.Tickers[ticker]
		byStatus[entry.Status] = append(byStatus[entry.Status], ticker)
		s.Rows += entry.Rows
		s.Bytes += entry.Bytes
	}
	held := byStatus[StatusOK]
	s.Tickers.Total = len(r.list.tickers)
	s.Tickers.AlreadyHad = len(r.list.tickers) - len(r.pending)
	s.Tickers.OK = len(held) - s.Tickers.AlreadyHad
	s.Failures = failures(byStatus)
	for _, failure := range s.Failures {
		s.Tickers.Failed += failure.Count
	}
	s.Tickers.NotAttempted = len(byStatus[StatusNotAttempted])
	s.Next = nextStep(s.Status, s.StopReason, s.Tickers.Failed)
	s.StartsLate = r.startsLate(held)
	s.LastDate = r.lastDate(held)
	return s
}

// hints says what to do about each kind of failure. Its order is the order of
// the failures in a Summary.
var hints = []struct {
	kind TickerStatus
	text string
}{
	{StatusNotFound, "Check the code and the exchange. Share classes look like BRK-B.US"},
	{StatusNotEntitled, "The API plan does not include these tickers. Change the plan, or remove them from tickers.txt"},
	{StatusEmpty, "There are no prices in this date range. The ticker may have a new name"},
	{StatusBadData, "The reply was not readable, or held a wrong date or a zero price. If it happens again, remove the ticker from tickers.txt"},
	{StatusRateLimited, "The API refused too many requests. Wait a few minutes, then run the command again"},
	{StatusUpstreamError, "The API answered with an error. Run the command again later"},
	{StatusNetwork, "Run the command again"},
}

// failures groups the failed tickers by kind.
func failures(byStatus map[TickerStatus][]string) []Failure {
	groups := []Failure{}
	for _, hint := range hints {
		if failed := byStatus[hint.kind]; len(failed) > 0 {
			groups = append(groups, Failure{Kind: hint.kind, Count: len(failed), Sample: sample(failed), Hint: hint.text})
		}
	}
	return groups
}

// stopAdvice says what to do after a run that ended early.
var stopAdvice = map[StopReason]string{
	StopBadKey:       "The API refused the token. Set EODHD_API_TOKEN to a valid token, then run the command again to continue.",
	StopQuotaSpent:   "The API plan has no calls left. Wait until the quota resets or raise it, then run the command again to continue.",
	StopUpstreamDown: "The last " + strconv.Itoa(maxFaultsInARow) + " tickers all failed in the network or the API. Check the connection, wait a few minutes, then run the command again to continue. If the same tickers fail every time, move them to the end of tickers.txt or remove them.",
	StopDiskError:    "A file could not be written. The message on stderr names the file and the reason. Free some space or correct the permissions, then run the command again to continue.",
	StopCancelled:    "The run was cancelled. Run the command again to continue.",
}

func nextStep(status DatasetStatus, reason StopReason, failed int) string {
	switch {
	case status == DatasetStopped:
		return stopAdvice[reason]
	case status == DatasetComplete:
		return "Nothing is left to download. For newer prices or other dates, copy tickers.txt to a new directory and run the command there."
	case failed == 1:
		return "Run the command again to retry 1 ticker (1 API call), or remove it from tickers.txt."
	default:
		return fmt.Sprintf("Run the command again to retry %d tickers (1 API call each), or remove bad ones from tickers.txt.", failed)
	}
}

func (r *run) startsLate(held []string) StartsLate {
	limit := r.manifest.From.addDays(lateStartDays)
	late := []string{}
	for _, ticker := range held {
		if r.manifest.Tickers[ticker].FirstDate.after(limit) {
			late = append(late, ticker)
		}
	}
	return StartsLate{Count: len(late), Sample: sample(late)}
}

// lastDate finds the most common last day. Of equally common days it takes the latest.
func (r *run) lastDate(held []string) LastDate {
	counts := map[Date]int{}
	for _, ticker := range held {
		counts[r.manifest.Tickers[ticker].LastDate]++
	}
	var common Date
	for date, count := range counts {
		if count > counts[common] || count == counts[common] && date.after(common) {
			common = date
		}
	}
	others := []string{}
	for _, ticker := range held {
		if r.manifest.Tickers[ticker].LastDate != common {
			others = append(others, ticker)
		}
	}
	return LastDate{MostCommon: common, Others: len(others), Sample: sample(others)}
}

func sample(tickers []string) []string { return tickers[:min(len(tickers), maxSample)] }

// countUnlistedFiles counts the files in the CSV directory that are named like
// a ticker's file but whose ticker is not listed. If the directory cannot be
// read, there is nothing that CSVGlob could match either.
func (r *run) countUnlistedFiles() int {
	entries, err := fs.ReadDir(r.root.FS(), csvDir)
	if err != nil {
		return 0
	}
	listed := map[string]bool{}
	for _, ticker := range r.list.tickers {
		listed[ticker] = true
	}
	count := 0
	for _, entry := range entries {
		ticker, isCSV := strings.CutSuffix(entry.Name(), csvSuffix)
		if isCSV && !entry.IsDir() && validTicker(ticker) && !listed[ticker] {
			count++
		}
	}
	return count
}
