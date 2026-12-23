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
	DatasetUnfinished DatasetStatus = "unfinished"
	DatasetComplete   DatasetStatus = "complete"
	DatasetPartial    DatasetStatus = "partial"
	DatasetStopped    DatasetStatus = "stopped"
)

// StopReason says why a run ended early. It is empty for a run that did not.
type StopReason string

const (
	StopBadKey       StopReason = "bad_key"
	StopQuotaSpent   StopReason = "quota_spent"
	StopUpstreamDown StopReason = "upstream_down"
	StopDiskError    StopReason = "disk_error"
	StopCancelled    StopReason = "cancelled"
)

// TickerStatus says what a dataset holds for one ticker. Every value except
// StatusOK and StatusNotAttempted is a kind of failure.
type TickerStatus string

const (
	StatusOK            TickerStatus = "ok"
	StatusNotAttempted  TickerStatus = "not_attempted"
	StatusNotFound      TickerStatus = "not_found"
	StatusNotEntitled   TickerStatus = "not_entitled"
	StatusEmpty         TickerStatus = "empty"
	StatusBadData       TickerStatus = "bad_data"
	StatusRateLimited   TickerStatus = "rate_limited"
	StatusUpstreamError TickerStatus = "upstream_error"
	StatusNetwork       TickerStatus = "network"
)

const manifestVersion = 1

type manifest struct {
	Version    int                    `json:"version"`
	From       Date                   `json:"from"`
	To         Date                   `json:"to"`
	Status     DatasetStatus          `json:"status"`
	StopReason StopReason             `json:"stop_reason"`
	Tickers    map[string]tickerEntry `json:"tickers"`
}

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

func loadManifestIfAny(root *os.Root) (*manifest, error) {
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
	return replaceFile(root, manifestFile, content)
}

func encodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	err := encoder.Encode(v)
	return buf.Bytes(), err
}
