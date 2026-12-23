// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

// Package history downloads years of daily prices for a list of tickers into a
// dataset: a directory with one CSV file per ticker, the ticker list, and a
// manifest that records what was downloaded.
package history

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/paulschick/eodhd"
)

// Request says what one run has to download.
type Request struct {
	// Dir is the dataset directory. It is created if it does not exist.
	Dir string
	// From and To are the first and last day, as YYYY-MM-DD. Nil means the
	// caller gave none: an existing dataset keeps its own dates, and a new one
	// needs From and ends yesterday.
	From, To *string
	// Tickers are added to the dataset's ticker list if it lacks them.
	Tickers []string
}

// Downloader runs downloads. Create one with New.
type Downloader struct {
	client *eodhd.Client
	log    io.Writer
	now    func() time.Time
	// retryWaits holds the wait before each retry of a network failure.
	retryWaits []time.Duration
}

// New returns a Downloader that sends its requests with client and writes
// progress to log. A nil client means that there is no API token. It is enough
// for a dataset that is already complete.
func New(client *eodhd.Client, log io.Writer) *Downloader {
	return &Downloader{client: client, log: log, now: time.Now, retryWaits: []time.Duration{time.Second, 3 * time.Second}}
}

// Run downloads what the dataset does not hold yet and describes the result.
// It returns an *InputError or a *StartError if it could not start. In both
// cases it has not changed or created anything. It returns no other errors: a
// run that started always has a Summary, also if ctx ended it or if a file
// could not be written. The log then names the file.
func (d *Downloader) Run(ctx context.Context, req Request) (*Summary, error) {
	r := &run{Downloader: d}
	defer r.close()
	if err := r.prepare(req); err != nil {
		return nil, err
	}
	if r.root == nil {
		if err := r.createDir(); err != nil {
			return nil, startErrorf("cannot create the directory %s: %v", r.dir, err)
		}
	}
	removeOldTempFiles(r.root, r.now())
	if r.upToDate() {
		return r.summarize(), nil
	}
	if err := r.begin(); err != nil {
		return r.finish(r.diskError(err)), nil
	}
	stop, err := r.download(ctx)
	if err != nil {
		stop = r.diskError(err)
	}
	return r.finish(stop), nil
}

// run is the state of one call to Run.
type run struct {
	*Downloader

	dir      string   // absolute
	root     *os.Root // dir, or nil while it does not exist
	manifest *manifest
	// gitignoreDue is true for a new dataset until the question of its
	// .gitignore is settled.
	gitignoreDue bool
	ownDir       bool // the directory holds nothing of the user's except, at most, a ticker list
	list         tickerList
	// pending holds the listed tickers to download, in list order, except that
	// those that failed in the last run come last. Tickers that fail every time
	// could otherwise stop each run before it reaches the others.
	pending []string
}

func (r *run) close() {
	if r.root != nil {
		_ = r.root.Close()
	}
}

// prepare checks everything that can keep the run from starting. It only reads.
func (r *run) prepare(req Request) error {
	from, to, err := parseDates(req)
	if err != nil {
		return err
	}
	if r.dir, err = filepath.Abs(req.Dir); err != nil {
		return startErrorf("cannot find the directory %s: %v", req.Dir, err)
	}
	r.root, err = os.OpenRoot(r.dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return startErrorf("cannot open the directory %s: %v", r.dir, err)
	}
	r.manifest, err = loadManifest(r.root)
	if err != nil {
		return startErrorf("cannot read %s: %v\nRepair the file, or use a new directory.", filepath.Join(r.dir, manifestFile), err)
	}
	if err := r.settleDates(from, to); err != nil {
		return err
	}
	if r.ownDir, err = isOwnDir(r.root); err != nil {
		return startErrorf("cannot read the directory %s: %v", r.dir, err)
	}
	content, err := readFile(r.root, tickersFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return startErrorf("cannot read %s: %v", filepath.Join(r.dir, tickersFile), err)
	}
	if r.list, err = newTickerList(content, req.Tickers); err != nil {
		return err
	}
	var failedBefore []string
	for _, ticker := range r.list.tickers {
		switch {
		case r.has(ticker):
		case r.manifest.Tickers[ticker].Status.isFailure():
			failedBefore = append(failedBefore, ticker)
		default:
			r.pending = append(r.pending, ticker)
		}
	}
	r.pending = append(r.pending, failedBefore...)
	if len(r.pending) > 0 && r.client == nil {
		return startErrorf("no API token: set the EODHD_API_TOKEN environment variable")
	}
	return nil
}

func parseDates(req Request) (from, to Date, err error) {
	if req.From != nil {
		if from, err = ParseDate(*req.From); err != nil {
			return from, to, inputErrorf("-from: %v", err)
		}
	}
	if req.To != nil {
		if to, err = ParseDate(*req.To); err != nil {
			return from, to, inputErrorf("-to: %v", err)
		}
	}
	if req.From != nil && req.To != nil && from.after(to) {
		return from, to, inputErrorf("-from %s is after -to %s", from, to)
	}
	return from, to, nil
}

// settleDates makes sure that r.manifest exists and holds the run's dates. A
// zero from or to was not given by the caller.
func (r *run) settleDates(from, to Date) error {
	if r.manifest != nil {
		const mismatch = "%s %s differs from this dataset, which has %s; use a new directory for other dates"
		if !from.IsZero() && from != r.manifest.From {
			return inputErrorf(mismatch, "-from", from, r.manifest.From)
		}
		if !to.IsZero() && to != r.manifest.To {
			return inputErrorf(mismatch, "-to", to, r.manifest.To)
		}
		return nil
	}

	yesterday := dateOf(r.now().UTC()).addDays(-1)
	if to.IsZero() {
		to = yesterday
	}
	switch {
	case from.IsZero():
		return inputErrorf("a new dataset needs -from, such as -from 2020-01-01")
	case to.after(yesterday):
		return inputErrorf("-to %s is too late; the latest value is yesterday, %s (UTC)", to, yesterday)
	case from.after(to):
		return inputErrorf("-from %s is after the last day, %s", from, to)
	}
	r.gitignoreDue = true
	r.manifest = newManifest(from, to)
	return nil
}

// has reports whether the dataset already holds the ticker. The size check
// finds files that were deleted or cut short after the manifest was written.
func (r *run) has(ticker string) bool {
	entry := r.manifest.Tickers[ticker]
	if entry.Status != StatusOK {
		return false
	}
	info, err := r.root.Stat(csvPath(ticker))
	return err == nil && info.Mode().IsRegular() && info.Size() == entry.Bytes
}

// upToDate reports whether the run has nothing to download or to record. It can
// then succeed on a disk that is full or read-only.
func (r *run) upToDate() bool {
	return r.manifest.Status == DatasetComplete && len(r.pending) == 0 && !r.list.changed
}
