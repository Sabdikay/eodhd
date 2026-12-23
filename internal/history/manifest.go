// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// DatasetStatus says how the last run on a dataset ended.
type DatasetStatus string

const (
	// DatasetUnfinished means a run started and did not end cleanly. It occurs
	// only in the manifest, never in a Summary.
	DatasetUnfinished DatasetStatus = "unfinished"
	// DatasetComplete means every listed ticker is ok.
	DatasetComplete DatasetStatus = "complete"
	// DatasetPartial means the run reached the end of the list and some tickers failed.
	DatasetPartial DatasetStatus = "partial"
	// DatasetStopped means the run ended early for the reason in StopReason.
	DatasetStopped DatasetStatus = "stopped"
)

// StopReason says why a run ended early. It is empty for a run that did not.
type StopReason string

const (
	// StopBadKey means the API refused the token.
	StopBadKey StopReason = "bad_key"
	// StopQuotaSpent means the plan has no API calls left.
	StopQuotaSpent StopReason = "quota_spent"
	// StopUpstreamDown means many requests in a row failed in the network or the API.
	StopUpstreamDown StopReason = "upstream_down"
	// StopDiskError means a file could not be written.
	StopDiskError StopReason = "disk_error"
	// StopCancelled means the caller ended the run.
	StopCancelled StopReason = "cancelled"
)

// TickerStatus says what a dataset holds for one ticker. Every value except
// StatusOK and StatusNotAttempted is a kind of failure.
type TickerStatus string

const (
	// StatusOK means the ticker's file is complete.
	StatusOK TickerStatus = "ok"
	// StatusNotAttempted means no result has been recorded for the ticker yet.
	StatusNotAttempted TickerStatus = "not_attempted"
	// StatusNotFound means the API does not know the ticker.
	StatusNotFound TickerStatus = "not_found"
	// StatusNotEntitled means the plan does not include the ticker.
	StatusNotEntitled TickerStatus = "not_entitled"
	// StatusEmpty means the API has no prices for the ticker in the date range.
	StatusEmpty TickerStatus = "empty"
	// StatusBadData means the response could not be read or held impossible values.
	StatusBadData TickerStatus = "bad_data"
	// StatusRateLimited means the API kept refusing the request as one too many.
	StatusRateLimited TickerStatus = "rate_limited"
	// StatusUpstreamError means the API answered with an unexpected status.
	StatusUpstreamError TickerStatus = "upstream_error"
	// StatusNetwork means no complete response arrived.
	StatusNetwork TickerStatus = "network"
)

// manifestVersion is the only manifest layout this package reads and writes.
const manifestVersion = 1

// manifest records what a dataset holds. It is stored as manifest.json.
type manifest struct {
	Version    int                    `json:"version"`
	From       Date                   `json:"from"`
	To         Date                   `json:"to"`
	Status     DatasetStatus          `json:"status"`
	StopReason StopReason             `json:"stop_reason"`
	Tickers    map[string]tickerEntry `json:"tickers"`
}

// tickerEntry records the result for one ticker. The fields after Status are
// set only for StatusOK.
type tickerEntry struct {
	Status    TickerStatus `json:"status"`
	Rows      int          `json:"rows,omitzero"`
	Bytes     int64        `json:"bytes,omitzero"`
	FirstDate Date         `json:"first_date,omitzero"`
	LastDate  Date         `json:"last_date,omitzero"`
	FetchedAt time.Time    `json:"fetched_at,omitzero"`
}

func newManifest(from, to Date) *manifest {
	return &manifest{Version: manifestVersion, From: from, To: to, Tickers: map[string]tickerEntry{}}
}

// loadManifest reads the manifest in root. It returns nil if there is none.
func loadManifest(root *os.Root) (*manifest, error) {
	content, err := readFile(root, manifestFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m manifest
	if err := json.Unmarshal(content, &m); err != nil {
		return nil, err
	}
	if m.Version != manifestVersion {
		return nil, fmt.Errorf("it has version %d, and this command reads version %d", m.Version, manifestVersion)
	}
	if m.From.IsZero() || m.To.IsZero() || m.From.after(m.To) {
		return nil, errors.New("it has no valid date range")
	}
	if m.Tickers == nil {
		m.Tickers = map[string]tickerEntry{}
	}
	return &m, nil
}

func (m *manifest) save(root *os.Root) error {
	content, err := encodeJSON(m)
	if err != nil {
		return err
	}
	return writeFile(root, manifestFile, content)
}

// encodeJSON returns v as one line of JSON. It leaves "&" readable, which
// occurs in tickers and paths; none of the output is ever part of a web page.
func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(v)
	return buf.Bytes(), err
}
