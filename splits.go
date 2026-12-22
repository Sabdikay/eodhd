// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Split is a stock split on its ex-split date. Split contains the new and old
// share counts separated by a slash, as returned by EODHD.
type Split struct {
	Date  string `json:"date" csv:"Date"`
	Split string `json:"split" csv:"Stock Splits"`
}

var unsignedDecimal = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// Ratio returns the number of new shares per old share. A reverse split
// returns a value below one. Both share counts must be positive decimals (for example,
// "3/2" or "1.000000/8.000000") with a representable positive ratio.
func (s *Split) Ratio() (float64, error) {
	newText, oldText, ok := strings.Cut(s.Split, "/")
	if ok && unsignedDecimal.MatchString(newText) && unsignedDecimal.MatchString(oldText) {
		newShares, errNew := strconv.ParseFloat(newText, 64)
		oldShares, errOld := strconv.ParseFloat(oldText, 64)
		if errNew == nil && errOld == nil && newShares > 0 && oldShares > 0 {
			ratio := newShares / oldShares
			if ratio > 0 && !math.IsInf(ratio, 0) {
				return ratio, nil
			}
		}
	}
	return 0, fmt.Errorf("invalid split ratio %q", s.Split)
}

// SplitService provides access to historical stock splits.
type SplitService struct {
	c RequestClient
}

// NewSplitService creates a SplitService backed by c.
func NewSplitService(c RequestClient) *SplitService {
	return &SplitService{c: c}
}

// GetSplits fetches a symbol's stock splits between the optional inclusive
// dates. A nil countryCode selects US, and a nil format selects CSV.
// Pass raw symbol and countryCode values; they are escaped for the request.
func (s *SplitService) GetSplits(ctx context.Context, symbol string, countryCode *string, format *RequestFormat, from, to *time.Time) ([]*Split, *Response, error) {
	if format == nil {
		format = GetFormatCsv()
	}
	var data []*Split
	resp, err := getCorporateActions(ctx, s.c, "splits", symbol, countryCode, *format, from, to, &data)
	if err != nil {
		return nil, resp, err
	}
	return data, resp, nil
}
