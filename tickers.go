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

// Ticker represents a security listed on an exchange returned by the Tickers endpoint.
type Ticker struct {
	Code     string  `json:"Code" csv:"Code"`
	Name     string  `json:"Name" csv:"Name"`
	Country  string  `json:"Country" csv:"Country"`
	Exchange string  `json:"Exchange" csv:"Exchange"`
	Currency string  `json:"Currency" csv:"Currency"`
	Type     string  `json:"Type" csv:"Type"`
	Isin     *string `json:"Isin,omitempty" csv:"Isin,omitempty"`
}

// TickerParams holds query parameters for the exchange symbol list endpoint.
type TickerParams struct {
	ApiToken     string         `url:"api_token"`
	Format       *RequestFormat `url:"fmt"`
	ExchangeCode *string        `url:"-"`
}

// NewTickerParamsDefault returns TickerParams configured for the "US" exchange in CSV format.
func NewTickerParamsDefault(apiToken string) *TickerParams {
	return &TickerParams{
		ApiToken:     apiToken,
		Format:       GetFormatCsv(),
		ExchangeCode: GetPtrString("US"),
	}
}

// NewTickerParams constructs TickerParams for the given API token, exchange code, and format.
func NewTickerParams(apiToken, exchangeCode string, format RequestFormat) *TickerParams {
	return &TickerParams{
		ApiToken:     apiToken,
		Format:       &format,
		ExchangeCode: &exchangeCode,
	}
}

// GetEncoded encodes the TickerParams into a URL query string.
func (t *TickerParams) GetEncoded() (string, error) {
	q, err := query.Values(t)
	if err != nil {
		return "", err
	}
	return q.Encode(), nil
}

// BuildPath constructs the full exchange-symbol-list request URL from baseUrl.
func (t *TickerParams) BuildPath(baseUrl *url.URL) (string, error) {
	if t.ExchangeCode == nil || strings.TrimSpace(*t.ExchangeCode) == "" {
		return "", fmt.Errorf("exchange code is required")
	}

	segment, err := escapePathSegment(*t.ExchangeCode)
	if err != nil {
		return "", err
	}
	bURLCopy := *baseUrl
	bURL := &bURLCopy
	bURL = bURL.JoinPath("exchange-symbol-list", segment)
	encoded, err := t.GetEncoded()
	if err != nil {
		return "", err
	}
	bURL.RawQuery = encoded
	return bURL.String(), nil
}

// TickerService provides access to the EODHD exchange symbol list endpoint.
type TickerService struct {
	c RequestClient
}

// NewTickerService creates a new TickerService backed by c.
func NewTickerService(c RequestClient) *TickerService {
	return &TickerService{
		c: c,
	}
}

// GetTickers fetches all tickers listed on exchangeCode in the requested format.
// exchangeCode is path-escaped by the library, so pass raw values, not pre-escaped ones.
// Cancelling ctx ends the rate-limit wait, the request and any pending retry.
func (t *TickerService) GetTickers(ctx context.Context, exchangeCode string, format *RequestFormat) ([]*Ticker, *Response, error) {
	if strings.TrimSpace(exchangeCode) == "" {
		return nil, nil, fmt.Errorf("exchange code is required")
	}

	var reqForm RequestFormat
	if format == nil {
		reqForm = formatCSV
	} else {
		reqForm = *format
	}

	params := NewTickerParams(t.c.GetApiToken(), exchangeCode, reqForm)
	u, err := params.BuildPath(t.c.GetBaseUrl())
	if err != nil {
		return nil, nil, err
	}

	req, err := t.c.NewGetRequest(ctx, u, nil)
	if err != nil {
		return nil, nil, err
	}

	var data []*Ticker
	res, err := t.c.Do(req, &data)
	if err != nil {
		return nil, res, err
	}

	return data, res, nil
}
