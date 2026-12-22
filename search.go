// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// SearchOptions filters ticker search results. The zero value uses the API defaults.
type SearchOptions struct {
	// Limit is the maximum number of results (1–500). Zero uses the API's default of 15.
	Limit int
	// Type is an optional asset type filter, such as "stock" or "etf".
	Type string
	// Exchange is an optional exchange code filter, such as "US".
	Exchange string
}

// SearchResult is an instrument matching a ticker search.
type SearchResult struct {
	Code              string  `json:"Code"`
	Exchange          string  `json:"Exchange"`
	Name              string  `json:"Name"`
	Type              string  `json:"Type"`
	Country           string  `json:"Country"`
	Currency          string  `json:"Currency"`
	ISIN              *string `json:"ISIN"` // Nil when the API does not supply an ISIN.
	IsPrimary         bool    `json:"isPrimary"`
	PreviousClose     float64 `json:"previousClose"`
	PreviousCloseDate string  `json:"previousCloseDate"`
}

// SearchService provides access to the EODHD ticker search endpoint.
type SearchService struct {
	c RequestClient
}

// NewSearchService creates a ticker search service backed by c.
func NewSearchService(c RequestClient) *SearchService {
	return &SearchService{c: c}
}

// Search finds active instruments by ticker, company name, or ISIN.
// Pass a raw query (not URL-escaped), and nil options to use server defaults.
// Results are always requested as JSON.
func (s *SearchService) Search(ctx context.Context, query string, options *SearchOptions) ([]*SearchResult, *Response, error) {
	if strings.TrimSpace(query) == "" {
		return nil, nil, fmt.Errorf("search query is required")
	}

	segment, err := escapePathSegment(query)
	if err != nil {
		return nil, nil, err
	}
	params := url.Values{"api_token": {s.c.GetApiToken()}, "fmt": {string(formatJson)}}
	if options != nil {
		if options.Limit < 0 || options.Limit > 500 {
			return nil, nil, fmt.Errorf("search limit must be between 1 and 500, or zero for the default")
		}
		if options.Limit != 0 {
			params.Set("limit", strconv.Itoa(options.Limit))
		}
		if options.Type != "" {
			params.Set("type", options.Type)
		}
		if options.Exchange != "" {
			params.Set("exchange", options.Exchange)
		}
	}

	u := s.c.GetBaseUrl().JoinPath("search", segment)
	u.RawQuery = params.Encode()
	req, err := s.c.NewGetRequest(ctx, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	var data []*SearchResult
	resp, err := s.c.Do(req, &data)
	if err != nil {
		return nil, resp, err
	}
	return data, resp, nil
}
