// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

// EarningsReport is one reported or upcoming earnings announcement. ReportDate
// is the announcement date; Date is the end of the fiscal period it covers.
type EarningsReport struct {
	Code              string   `json:"code"`
	ReportDate        string   `json:"report_date"`
	Date              string   `json:"date"`
	BeforeAfterMarket *string  `json:"before_after_market"`
	Currency          *string  `json:"currency"`
	Actual            *float64 `json:"actual"`
	Estimate          *float64 `json:"estimate"`
	// Difference is the API's EPS surprise. It is zero even when Estimate is nil.
	Difference float64  `json:"difference"`
	Percent    *float64 `json:"percent"`
}

// CalendarService provides access to the EODHD earnings calendar.
type CalendarService struct {
	c RequestClient
}

// NewCalendarService creates a CalendarService backed by c.
func NewCalendarService(c RequestClient) *CalendarService {
	return &CalendarService{c: c}
}

// GetEarnings fetches earnings announcements within the optional report-date
// range. Supply one raw ticker per element (for example, "AAPL.US"), or no
// symbols to include all tickers. With both dates nil, EODHD returns today's
// announcements through seven days ahead, even when symbols are set.
func (s *CalendarService) GetEarnings(ctx context.Context, symbols []string, from, to *time.Time) ([]*EarningsReport, *Response, error) {
	u := s.c.GetBaseUrl().JoinPath("calendar", "earnings")
	q := url.Values{}
	q.Set("api_token", s.c.GetApiToken())
	q.Set("fmt", string(formatJson))
	if len(symbols) > 0 {
		for _, symbol := range symbols {
			if strings.TrimSpace(symbol) == "" || strings.Contains(symbol, ",") {
				return nil, nil, errors.New("each symbol must be a single nonblank ticker")
			}
		}
		q.Set("symbols", strings.Join(symbols, ","))
	}
	if from != nil {
		q.Set("from", from.Format(urlDateFormat))
	}
	if to != nil {
		q.Set("to", to.Format(urlDateFormat))
	}
	if from != nil && to != nil && q.Get("from") > q.Get("to") {
		return nil, nil, errors.New("from date must not be after to date")
	}
	u.RawQuery = q.Encode()
	req, err := s.c.NewGetRequest(ctx, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	var result struct {
		Earnings []*EarningsReport `json:"earnings"`
	}
	resp, err := s.c.Do(req, &result)
	if err != nil {
		return nil, resp, err
	}
	return result.Earnings, resp, nil
}
