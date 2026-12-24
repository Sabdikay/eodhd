// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Splits and dividends use the same symbol path and inclusive date filters.
func getCorporateActions(ctx context.Context, c RequestClient, endpoint, symbol string, countryCode *string, format RequestFormat, from, to *time.Time, data any) (*Response, error) {
	if strings.TrimSpace(symbol) == "" {
		return nil, fmt.Errorf("symbol is required")
	}
	country := defaultCountryCode
	if countryCode != nil {
		country = *countryCode
		if strings.TrimSpace(country) == "" {
			return nil, fmt.Errorf("country code must not be blank")
		}
	}
	segment, err := escapePathSegment(symbol + "." + country)
	if err != nil {
		return nil, err
	}
	u := c.GetBaseUrl().JoinPath(endpoint, segment)
	q := url.Values{}
	q.Set("api_token", c.GetApiToken())
	q.Set("fmt", string(format))
	if from != nil {
		q.Set("from", from.Format(urlDateFormat))
	}
	if to != nil {
		q.Set("to", to.Format(urlDateFormat))
	}
	if from != nil && to != nil && q.Get("from") > q.Get("to") {
		return nil, fmt.Errorf("from date must not be after to date")
	}
	u.RawQuery = q.Encode()
	req, err := c.NewGetRequest(ctx, u.String(), nil)
	if err != nil {
		return nil, err
	}
	return c.Do(req, data)
}
