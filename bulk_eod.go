// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"fmt"
	"github.com/google/go-querystring/query"
	"net/url"
	"strings"
)

// BulkEod represents a single end-of-day record returned by the Bulk EOD endpoint.
type BulkEod struct {
	Code          string  `csv:"Code" json:"code"`
	Exchange      string  `csv:"Ex" json:"exchange_short_name"`
	Date          string  `csv:"Date" json:"date"`
	Open          float64 `csv:"Open" json:"open"`
	High          float64 `csv:"High" json:"high"`
	Low           float64 `csv:"Low" json:"low"`
	Close         float64 `csv:"Close" json:"close"`
	AdjustedClose float64 `csv:"Adjusted_close" json:"adjusted_close"`
	Volume        float64 `csv:"Volume" json:"volume"`
}

// BulkEodParams holds query parameters for the Bulk EOD endpoint.
type BulkEodParams struct {
	ApiToken string        `url:"api_token"`
	Format   RequestFormat `url:"fmt"`
	Exchange string        `url:"-"`
}

// NewBulkEodParams builds BulkEodParams with default exchange ("US") and format (CSV) when nil.
func NewBulkEodParams(apiToken string, exchange *string, format *RequestFormat) *BulkEodParams {
	var (
		exch       string
		formatType RequestFormat
	)

	if exchange == nil {
		exch = "US"
	} else {
		exch = *exchange
	}
	if format == nil {
		formatType = formatCSV
	} else {
		formatType = *format
	}

	return &BulkEodParams{
		ApiToken: apiToken,
		Format:   formatType,
		Exchange: exch,
	}
}

// GetEncoded encodes the BulkEodParams into a URL query string.
func (b *BulkEodParams) GetEncoded() (string, error) {
	q, err := query.Values(b)
	if err != nil {
		return "", err
	}
	return q.Encode(), nil
}

// BuildPath constructs the full Bulk EOD request URL from baseUrl.
func (b *BulkEodParams) BuildPath(baseUrl *url.URL) (string, error) {
	segment, err := escapePathSegment(b.Exchange)
	if err != nil {
		return "", err
	}
	bURLCopy := *baseUrl
	bURL := &bURLCopy
	bURL = bURL.JoinPath("eod-bulk-last-day", segment)
	encoded, err := b.GetEncoded()
	if err != nil {
		return "", err
	}
	bURL.RawQuery = encoded
	return bURL.String(), nil
}

// BulkEodService provides access to the EODHD Bulk EOD endpoint.
type BulkEodService struct {
	c RequestClient
}

// NewBulkEodService creates a new BulkEodService backed by c.
func NewBulkEodService(c RequestClient) *BulkEodService {
	return &BulkEodService{
		c: c,
	}
}

// GetBulkEod fetches the last day's bulk end-of-day data for the given exchange and format.
// exchange is path-escaped by the library, so pass raw values, not pre-escaped ones.
// Cancelling ctx ends the rate-limit wait, the request and any pending retry.
func (b *BulkEodService) GetBulkEod(ctx context.Context, exchange *string, format *RequestFormat) ([]*BulkEod, *Response, error) {
	if exchange != nil && strings.TrimSpace(*exchange) == "" {
		return nil, nil, fmt.Errorf("exchange must not be blank")
	}

	params := NewBulkEodParams(b.c.GetApiToken(), exchange, format)
	u, err := params.BuildPath(b.c.GetBaseUrl())
	if err != nil {
		return nil, nil, err
	}

	req, err := b.c.NewGetRequest(ctx, u, nil)
	if err != nil {
		return nil, nil, err
	}

	var data []*BulkEod
	res, err := b.c.Do(req, &data)
	if err != nil {
		return nil, res, err
	}

	return data, res, nil
}
