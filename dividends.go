// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"time"
)

// Dividend is a cash distribution on its ex-dividend date, in the payment currency.
// The declaration, record and payment dates and the period may be unknown.
type Dividend struct {
	Date            string  `json:"date" csv:"Date"`
	DeclarationDate *string `json:"declarationDate" csv:"-"`
	RecordDate      *string `json:"recordDate" csv:"-"`
	PaymentDate     *string `json:"paymentDate" csv:"-"`
	Period          *string `json:"period" csv:"-"`
	// Value is the split-adjusted dividend per share.
	Value float64 `json:"value" csv:"Dividends"`
	// UnadjustedValue is the amount actually paid per share at the time.
	UnadjustedValue float64 `json:"unadjustedValue" csv:"-"`
	Currency        string  `json:"currency" csv:"-"`
}

// DividendService provides access to historical dividends.
type DividendService struct {
	c RequestClient
}

// NewDividendService creates a DividendService backed by c.
func NewDividendService(c RequestClient) *DividendService {
	return &DividendService{c: c}
}

// GetDividends fetches dividends within the optional, inclusive ex-dividend date range.
// A nil countryCode selects US. Pass raw symbol and countryCode values, not escaped ones.
// A nil format selects JSON because CSV supplies only Date and Value.
func (s *DividendService) GetDividends(ctx context.Context, symbol string, countryCode *string, format *RequestFormat, from, to *time.Time) ([]*Dividend, *Response, error) {
	if format == nil {
		format = GetFormatJson()
	}
	data := []*Dividend{}
	resp, err := getCorporateActions(ctx, s.c, "div", symbol, countryCode, *format, from, to, &data)
	if err != nil {
		return nil, resp, err
	}
	return data, resp, nil
}
