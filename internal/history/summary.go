// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"io/fs"
	"path/filepath"
	"strings"
)

const (
	// maxSample is how many tickers a sample names.
	maxSample = 5
	// lateStartDays is how long after From a first bar may come before the
	// ticker counts as starting late. Weekends and holidays need a few days.
	lateStartDays = 10

	nextComplete = "Nothing is left to download. For newer prices or other dates, copy tickers.txt to a new directory and run the command there."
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
// describes the result.
func (r *run) finish() (*Summary, error) {
	r.manifest.Status = DatasetComplete
	if err := r.manifest.save(r.root); err != nil {
		return nil, err
	}
	return r.summarize(), nil
}

// summarize describes the dataset as the manifest records it now.
func (r *run) summarize() *Summary {
	s := &Summary{
		Status:        r.manifest.Status,
		StopReason:    r.manifest.StopReason,
		From:          r.manifest.From,
		To:            r.manifest.To,
		CSVGlob:       filepath.Join(r.dir, csvDir, "*"+csvSuffix),
		ManifestPath:  filepath.Join(r.dir, manifestFile),
		Failures:      []Failure{},
		UnlistedFiles: r.countUnlistedFiles(),
		Next:          nextComplete,
		Notes: []string{
			"open, high, low and close are raw; adjusted_close reflects splits and dividends; volume reflects splits",
			"missing days inside a series are not detected",
		},
	}

	var held []string // the listed tickers that are ok, in list order
	for _, ticker := range r.list.tickers {
		if entry := r.manifest.Tickers[ticker]; entry.Status == StatusOK {
			held = append(held, ticker)
			s.Rows += entry.Rows
			s.Bytes += entry.Bytes
		}
	}
	s.Tickers.Total = len(r.list.tickers)
	s.Tickers.AlreadyHad = len(r.list.tickers) - len(r.pending)
	s.Tickers.OK = len(held) - s.Tickers.AlreadyHad
	s.StartsLate = r.startsLate(held)
	s.LastDate = r.lastDate(held)
	return s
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
