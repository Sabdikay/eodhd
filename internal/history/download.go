// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/paulschick/eodhd"
)

const (
	csvHeader = "ticker,date,open,high,low,close,adjusted_close,volume\n"
	// progressInterval is the shortest time between two progress lines.
	progressInterval = 10 * time.Second
	// maxFaultsInARow is how many tickers in a row may fail in the network or
	// the API before the run ends.
	maxFaultsInARow = 10
)

var errCancelled = errors.New("the run was cancelled")

// begin makes the first writes of the run. Afterwards the manifest says that
// the run is unfinished, which stays true if the process is killed.
func (r *run) begin() error {
	if r.root == nil {
		if err := r.createDir(); err != nil {
			return startErrorf("cannot create the directory %s: %v", r.dir, err)
		}
	}
	if r.list.changed {
		if err := writeFile(r.root, tickersFile, r.list.content); err != nil {
			return err
		}
	}
	if r.isNew {
		if err := r.writeGitignore(); err != nil {
			return err
		}
	}
	r.manifest.Status = DatasetUnfinished
	r.manifest.StopReason = ""
	for _, ticker := range r.pending {
		r.manifest.Tickers[ticker] = tickerEntry{Status: StatusNotAttempted}
	}
	if err := r.manifest.save(r.root); err != nil {
		return err
	}
	return r.root.MkdirAll(csvDir, 0o755)
}

// writeGitignore keeps the dataset out of the user's repository. In a directory
// that holds anything else, the rule could hide the user's own files.
func (r *run) writeGitignore() error {
	if !r.ownDir {
		_, _ = fmt.Fprintf(r.log, "No %s was written, because %s holds other files. Take care not to commit the data.\n", gitignoreFile, r.dir)
		return nil
	}
	return writeFile(r.root, gitignoreFile, []byte("*\n"))
}

func (r *run) createDir() error {
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	var err error
	r.root, err = os.OpenRoot(r.dir)
	return err
}

// download fetches the pending tickers one at a time and records each result.
// If going on is pointless, it returns early with the reason. The caller then
// has to save the manifest.
func (r *run) download(ctx context.Context) (StopReason, error) {
	reported := r.now()
	faultsInARow := 0
	for i, ticker := range r.pending {
		res, err := r.fetch(ctx, ticker)
		if err != nil {
			return "", err
		}
		if res.stop != "" {
			return res.stop, nil
		}
		entry := tickerEntry{Status: res.status}
		if res.status == StatusOK {
			if entry, err = r.store(ticker, res.bars); err != nil {
				return "", err
			}
		}
		r.manifest.Tickers[ticker] = entry

		if res.status.upstreamFault() {
			faultsInARow++
		} else {
			faultsInARow = 0
		}
		if faultsInARow == maxFaultsInARow {
			return StopUpstreamDown, nil
		}
		if err := r.manifest.save(r.root); err != nil {
			return "", err
		}
		if now := r.now(); now.Sub(reported) >= progressInterval {
			reported = now
			total := len(r.list.tickers)
			_, _ = fmt.Fprintf(r.log, "%d of %d tickers done\n", total-len(r.pending)+i+1, total)
		}
	}
	return "", nil
}

// fetch requests a ticker's bars and judges the reply. It tries again after a
// network failure, which the client does not do itself. It returns an error
// only if ctx is done.
func (r *run) fetch(ctx context.Context, ticker string) (result, error) {
	for attempt := 0; ; attempt++ {
		bars, err := r.request(ctx, ticker)
		// This tests the run's context and not the error, because a request
		// that timed out also matches context.DeadlineExceeded.
		if err != nil && ctx.Err() != nil {
			return result{}, errCancelled
		}
		res := r.classify(bars, err)
		if res.status != StatusNetwork || attempt == len(r.retryWaits) {
			return res, nil
		}
		// If ctx ends the wait, the next request fails at once.
		wait(ctx, r.retryWaits[attempt])
	}
}

// wait returns after d, or as soon as ctx is done.
func wait(ctx context.Context, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// request asks the API for a ticker's bars. It asks for JSON because the client
// reads an HTML page as CSV with no rows, and reports no error.
func (r *run) request(ctx context.Context, ticker string) ([]*eodhd.Ohlcv, error) {
	code, exchange, _ := strings.Cut(ticker, ".")
	from, to := r.manifest.From.midnight, r.manifest.To.midnight
	bars, _, err := r.client.OhlcvService.GetOhlcv(ctx, code, &exchange, eodhd.GetFormatJson(), &from, &to)
	return bars, err
}

// store writes the bars of a ticker that is StatusOK and returns its manifest entry.
func (r *run) store(ticker string, bars []*eodhd.Ohlcv) (tickerEntry, error) {
	content := encodeCSV(ticker, bars)
	if err := writeFile(r.root, csvPath(ticker), content); err != nil {
		return tickerEntry{}, err
	}
	return tickerEntry{
		Status:    StatusOK,
		Rows:      len(bars),
		Bytes:     int64(len(content)),
		FirstDate: dateOf(*bars[0].DateParsed),
		LastDate:  dateOf(*bars[len(bars)-1].DateParsed),
		FetchedAt: r.now().UTC().Truncate(time.Second),
	}, nil
}

// encodeCSV needs no quoting: tickers, dates and numbers hold no commas or quotes.
func encodeCSV(ticker string, bars []*eodhd.Ohlcv) []byte {
	var buf bytes.Buffer
	buf.WriteString(csvHeader)
	for _, bar := range bars {
		buf.WriteString(ticker)
		buf.WriteByte(',')
		buf.WriteString(bar.Date)
		for _, value := range []float64{bar.Open, bar.High, bar.Low, bar.Close, bar.AdjClose, bar.Volume} {
			buf.WriteByte(',')
			buf.Write(strconv.AppendFloat(buf.AvailableBuffer(), value, 'f', -1, 64))
		}
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}
