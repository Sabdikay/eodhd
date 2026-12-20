// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"fmt"
	"github.com/google/go-querystring/query"
	"net/url"
	"strings"
	"time"
)

// OhlcvParams holds query parameters for the historical OHLCV EOD endpoint.
type OhlcvParams struct {
	Symbol      string         `url:"-"`
	CountryCode string         `url:"-"`
	Format      *RequestFormat `url:"fmt"`
	FromTime    *time.Time     `url:"-"`
	ToTime      *time.Time     `url:"-"`
	From        *string        `url:"from,omitempty"`
	To          *string        `url:"to,omitempty"`
	ApiToken    string         `url:"api_token"`
}

// GetEncoded encodes the OhlcvParams into a URL query string.
func (o *OhlcvParams) GetEncoded() (string, error) {
	if o.FromTime != nil {
		from := o.FromTime.Format(urlDateFormat)
		o.From = &from
	}
	if o.ToTime != nil {
		to := o.ToTime.Format(urlDateFormat)
		o.To = &to
	}
	q, err := query.Values(o)
	if err != nil {
		return "", err
	}
	return q.Encode(), nil
}

// BuildPath constructs the full OHLCV request URL from baseUrl.
func (o *OhlcvParams) BuildPath(baseUrl *url.URL) (string, error) {
	segment, err := escapePathSegment(o.Symbol + "." + o.CountryCode)
	if err != nil {
		return "", err
	}
	bURLCopy := *baseUrl
	bURL := &bURLCopy
	bURL = bURL.JoinPath("eod", segment)
	encoded, err := o.GetEncoded()
	if err != nil {
		return "", err
	}
	bURL.RawQuery = encoded
	return bURL.String(), nil
}

// Ohlcv represents the OHLCV response for both JSON and CSV formats for historical EOD data.
type Ohlcv struct {
	Date     string  `csv:"Date" json:"date"`
	Open     float64 `csv:"Open" json:"open"`
	High     float64 `csv:"High" json:"high"`
	Low      float64 `csv:"Low" json:"low"`
	Close    float64 `csv:"Close" json:"close"`
	AdjClose float64 `csv:"Adjusted_close" json:"adjusted_close"`
	Volume   float64 `csv:"Volume" json:"volume"`

	// Set via ParseDate from standard urlDateFormat
	DateParsed *time.Time `csv:"-" json:"-"`
}

// ParseDate parses o.Date (YYYY-MM-DD) and stores the result in o.DateParsed.
func (o *Ohlcv) ParseDate() error {
	// responses for EOD data use the same format as the url date, which is YYYY-MM-DD
	t, err := time.Parse(urlDateFormat, o.Date)
	if err != nil {
		return err
	}
	o.DateParsed = &t
	return nil
}

// OhlcvService provides access to the EODHD historical OHLCV endpoint.
type OhlcvService struct {
	c RequestClient
}

// NewOhlcvService creates a new OhlcvService backed by c.
func NewOhlcvService(c RequestClient) *OhlcvService {
	return &OhlcvService{
		c: c,
	}
}

// GetOhlcv fetches historical end-of-day OHLCV bars for symbol on countryCode within the optional date range.
// symbol and countryCode are path-escaped by the library, so pass raw values, not pre-escaped ones.
// Cancelling ctx ends the rate-limit wait, the request and any pending retry.
func (o *OhlcvService) GetOhlcv(ctx context.Context, symbol string, countryCode *string, format *RequestFormat, from, to *time.Time) ([]*Ohlcv, *Response, error) {
	if strings.TrimSpace(symbol) == "" {
		return nil, nil, fmt.Errorf("symbol is required")
	}
	if countryCode != nil && strings.TrimSpace(*countryCode) == "" {
		return nil, nil, fmt.Errorf("country code must not be blank")
	}
	if from != nil && to != nil && from.Format(urlDateFormat) > to.Format(urlDateFormat) {
		return nil, nil, fmt.Errorf("from date must not be after to date")
	}

	var f *RequestFormat
	if format == nil {
		f = GetFormatCsv()
	} else {
		f = format
	}
	var country *string
	if countryCode == nil {
		country = GetPtrString("US")
	} else {
		country = countryCode
	}

	params := &OhlcvParams{
		ApiToken:    o.c.GetApiToken(),
		FromTime:    from,
		ToTime:      to,
		Format:      f,
		Symbol:      symbol,
		CountryCode: *country,
	}

	reqUrl, err := params.BuildPath(o.c.GetBaseUrl())
	if err != nil {
		return nil, nil, err
	}

	req, err := o.c.NewGetRequest(ctx, reqUrl, nil)
	if err != nil {
		return nil, nil, err
	}

	var data []*Ohlcv
	resp, err := o.c.Do(req, &data)
	if err != nil {
		return nil, resp, err
	}

	return data, resp, nil
}
