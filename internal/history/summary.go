// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import "path/filepath"

// Summary describes the dataset after a run, for a program to read. It covers
// the listed tickers only and never contains prices.
type Summary struct {
	Status       DatasetStatus `json:"status"`
	StopReason   StopReason    `json:"stop_reason"`
	From         Date          `json:"from"`
	To           Date          `json:"to"`
	CSVGlob      string        `json:"csv_glob"`
	ManifestPath string        `json:"manifest"`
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

func (r *run) summarize() *Summary {
	return &Summary{
		Status:       r.manifest.Status,
		StopReason:   r.manifest.StopReason,
		From:         r.manifest.From,
		To:           r.manifest.To,
		CSVGlob:      filepath.Join(r.dir, csvDir, "*"+csvSuffix),
		ManifestPath: filepath.Join(r.dir, manifestFile),
	}
}
