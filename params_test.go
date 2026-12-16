// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"net/url"
	"testing"
)

func TestParams_BuildPath_EscapesPathSegments(t *testing.T) {
	base, _ := url.Parse("https://eodhd.com/api/")
	cases := []struct {
		name   string
		params Params
		want   string
	}{
		{"ohlcv_plain", &OhlcvParams{Symbol: "AAPL", CountryCode: "US", ApiToken: "t", Format: GetFormatCsv()}, "/api/eod/AAPL.US"},
		{"ohlcv_slash", &OhlcvParams{Symbol: "BRK/B", CountryCode: "US", ApiToken: "t", Format: GetFormatCsv()}, "/api/eod/BRK%2FB.US"},
		{"ohlcv_dotdot", &OhlcvParams{Symbol: "../../x", CountryCode: "US", ApiToken: "t", Format: GetFormatCsv()}, "/api/eod/..%2F..%2Fx.US"},
		{"ohlcv_percent", &OhlcvParams{Symbol: "50%zz", CountryCode: "US", ApiToken: "t", Format: GetFormatCsv()}, "/api/eod/50%25zz.US"},
		{"tickers_plain", NewTickerParams("t", "US", formatCSV), "/api/exchange-symbol-list/US"},
		{"tickers_dotdot", NewTickerParams("t", "../eod/AAPL.US", formatCSV), "/api/exchange-symbol-list/..%2Feod%2FAAPL.US"},
		{"bulk_plain", NewBulkEodParams("t", nil, nil), "/api/eod-bulk-last-day/US"},
		{"bulk_dotdot", NewBulkEodParams("t", GetPtrString("../user"), nil), "/api/eod-bulk-last-day/..%2Fuser"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.params.BuildPath(base)
			if err != nil {
				t.Fatal(err)
			}
			u, err := url.Parse(got)
			if err != nil {
				t.Fatal(err)
			}
			if u.EscapedPath() != tc.want {
				t.Errorf("path = %q, want %q (full URL %s)", u.EscapedPath(), tc.want, got)
			}
		})
	}
}

func TestParams_BuildPath_RejectsDotSegments(t *testing.T) {
	base, _ := url.Parse("https://eodhd.com/api/")
	cases := []struct {
		name   string
		params Params
	}{
		{"tickers_dot", NewTickerParams("t", ".", formatCSV)},
		{"tickers_dotdot", NewTickerParams("t", "..", formatCSV)},
		{"bulk_dotdot", NewBulkEodParams("t", GetPtrString(".."), nil)},
		{"ohlcv_empty", &OhlcvParams{ApiToken: "t", Format: GetFormatCsv()}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.params.BuildPath(base)
			if err == nil {
				t.Fatalf("BuildPath = %q, want an error", got)
			}
		})
	}
}
