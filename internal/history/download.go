// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/paulschick/eodhd"
)

const (
	progressInterval        = 10 * time.Second
	maxUpstreamFaultsInARow = 10
)

func (r *run) markUnfinished() {
	r.manifest.Status = DatasetUnfinished
	r.manifest.StopReason = ""
	for _, ticker := range r.pending {
		r.manifest.Tickers[ticker] = tickerEntry{Status: StatusNotAttempted}
	}
}

func (r *run) writeInitialFiles() error {
	if r.list.changed {
		if err := replaceFile(r.root, tickersFile, r.list.content); err != nil {
			return err
		}
	}
	if err := r.saveManifestAndGitignore(); err != nil {
		return err
	}
	return r.root.MkdirAll(csvDir, 0o755)
}

func (r *run) saveManifestAndGitignore() error {
	if r.gitignoreDue {
		if err := r.writeGitignore(); err != nil {
			return err
		}
		r.gitignoreDue = false
	}
	return r.manifest.save(r.root)
}

func (r *run) reportDiskError(err error) StopReason {
	_, _ = fmt.Fprintf(r.log, "The run stopped, because it could not write to %s: %v\n", r.dir, err)
	return StopDiskError
}

func (r *run) writeGitignore() error {
	if !r.ownDir {
		_, _ = fmt.Fprintf(r.log, "No %s was written, because %s holds other files. Take care not to commit the data.\n", gitignoreFile, r.dir)
		return nil
	}
	return replaceFile(r.root, gitignoreFile, []byte(gitignoreContent))
}

func (r *run) createDir() error {
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	var err error
	r.root, err = os.OpenRoot(r.dir)
	return err
}

func (r *run) download(ctx context.Context) (StopReason, error) {
	reported := r.now()
	faultsInARow := 0
	for i, ticker := range r.pending {
		res := r.fetch(ctx, ticker)
		if res.stop != "" {
			return res.stop, nil
		}
		if err := r.recordOrRollBack(ticker, res); err != nil {
			return "", err
		}

		if res.status.upstreamFault() {
			faultsInARow++
		} else {
			faultsInARow = 0
		}
		if faultsInARow == maxUpstreamFaultsInARow {
			return StopUpstreamDown, nil
		}
		if ctx.Err() != nil {
			return StopCancelled, nil
		}
		if now := r.now(); now.Sub(reported) >= progressInterval {
			reported = now
			total := len(r.list.tickers)
			_, _ = fmt.Fprintf(r.log, "%d of %d tickers done\n", total-len(r.pending)+i+1, total)
		}
	}
	return "", nil
}

func (r *run) recordOrRollBack(ticker string, res result) error {
	entry := tickerEntry{Status: res.status}
	if res.status == StatusOK {
		var err error
		if entry, err = r.store(ticker, res.bars); err != nil {
			return err
		}
	}
	r.manifest.Tickers[ticker] = entry
	err := r.saveManifestAndGitignore()
	if err != nil {
		r.manifest.Tickers[ticker] = tickerEntry{Status: StatusNotAttempted}
	}
	return err
}

func (r *run) fetch(ctx context.Context, ticker string) result {
	cancelled := result{status: StatusNotAttempted, stop: StopCancelled}
	for attempt := 0; ; attempt++ {
		bars, err := r.request(ctx, ticker)
		// This tests the run's context and not the error, because a request
		// that timed out also matches context.DeadlineExceeded.
		if err != nil && ctx.Err() != nil {
			return cancelled
		}
		res := r.classify(bars, err)
		if res.status != StatusNetwork || attempt == len(r.retryWaits) {
			return res
		}
		if !waited(ctx, r.retryWaits[attempt]) {
			return cancelled
		}
	}
}

func waited(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func (r *run) request(ctx context.Context, ticker string) ([]*eodhd.Ohlcv, error) {
	code, exchange, _ := strings.Cut(ticker, ".")
	from, to := r.manifest.From.midnightUTC, r.manifest.To.midnightUTC
	bars, _, err := r.client.OhlcvService.GetOhlcv(ctx, code, &exchange, eodhd.GetFormatJson(), &from, &to)
	return bars, err
}

func (r *run) store(ticker string, bars []*eodhd.Ohlcv) (tickerEntry, error) {
	content, err := encodeCSV(ticker, bars)
	if err != nil {
		return tickerEntry{}, err
	}
	if err := replaceFile(r.root, csvPath(ticker), content); err != nil {
		return tickerEntry{}, err
	}
	return tickerEntry{
		Status:    StatusOK,
		Rows:      len(bars),
		Bytes:     int64(len(content)),
		FirstDate: dateInZoneOf(*bars[0].DateParsed),
		LastDate:  dateInZoneOf(*bars[len(bars)-1].DateParsed),
		FetchedAt: r.now().UTC().Truncate(time.Second),
	}, nil
}

func encodeCSV(ticker string, bars []*eodhd.Ohlcv) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"ticker", "date", "open", "high", "low", "close", "adjusted_close", "volume"})
	for _, bar := range bars {
		row := []string{ticker, bar.Date}
		for _, value := range []float64{bar.Open, bar.High, bar.Low, bar.Close, bar.AdjClose, bar.Volume} {
			row = append(row, strconv.FormatFloat(value, 'f', -1, 64))
		}
		_ = w.Write(row)
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}
