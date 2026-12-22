// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"fmt"
	"math"
	"net/url"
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

// EODHD uses decimal share counts, not the wider syntax accepted by ParseFloat.
var splitShareCount = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// Ratio returns the number of new shares per old share. A reverse split
// returns a value below one. Both share counts must be positive decimals (for example,
// "3/2" or "1.000000/8.000000") with a representable positive ratio.
func (s *Split) Ratio() (float64, error) {
	newText, oldText, ok := strings.Cut(s.Split, "/")
	if ok && splitShareCount.MatchString(newText) && splitShareCount.MatchString(oldText) {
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
	if strings.TrimSpace(symbol) == "" {
		return nil, nil, fmt.Errorf("symbol is required")
	}
	country := defaultCountryCode
	if countryCode != nil {
		country = *countryCode
		if strings.TrimSpace(country) == "" {
			return nil, nil, fmt.Errorf("country code must not be blank")
		}
	}
	segment, err := escapePathSegment(symbol + "." + country)
	if err != nil {
		return nil, nil, err
	}
	u := s.c.GetBaseUrl().JoinPath("splits", segment)
	q := url.Values{}
	q.Set("api_token", s.c.GetApiToken())
	if format == nil {
		format = GetFormatCsv()
	}
	q.Set("fmt", string(*format))
	if from != nil {
		q.Set("from", from.Format(urlDateFormat))
	}
	if to != nil {
		q.Set("to", to.Format(urlDateFormat))
	}
	if from != nil && to != nil && q.Get("from") > q.Get("to") {
		return nil, nil, fmt.Errorf("from date must not be after to date")
	}
	u.RawQuery = q.Encode()
	req, err := s.c.NewGetRequest(ctx, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	var data []*Split
	resp, err := s.c.Do(req, &data)
	if err != nil {
		return nil, resp, err
	}
	return data, resp, nil
}
