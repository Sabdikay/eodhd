// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestRequiredServiceParameters(t *testing.T) {
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte("[]"))
	}))
	defer srv.Close()

	client, err := NewClient("test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.setBaseUrl(srv.URL); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	format := GetFormatJson()
	blank := GetPtrString(" \t")
	from := time.Date(2024, 2, 2, 0, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, -1)

	cases := []struct {
		name string
		call func() (*Response, error)
		want string
	}{
		{"blank symbol", func() (*Response, error) {
			_, response, err := client.OhlcvService.GetOhlcv(ctx, " \t", nil, format, nil, nil)
			return response, err
		}, "symbol"},
		{"blank country code", func() (*Response, error) {
			_, response, err := client.OhlcvService.GetOhlcv(ctx, "AAPL", blank, format, nil, nil)
			return response, err
		}, "country code"},
		{"reversed dates", func() (*Response, error) {
			_, response, err := client.OhlcvService.GetOhlcv(ctx, "AAPL", nil, format, &from, &to)
			return response, err
		}, "from date"},
		{"blank ticker exchange", func() (*Response, error) {
			_, response, err := client.TickerService.GetTickers(ctx, " \t", format)
			return response, err
		}, "exchange code"},
		{"blank bulk exchange", func() (*Response, error) {
			_, response, err := client.BulkEodService.GetBulkEod(ctx, blank, format)
			return response, err
		}, "exchange"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response, err := tc.call()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to identify %s", err, tc.want)
			}
			if response != nil {
				t.Errorf("response = %v, want nil", response)
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("sent %d HTTP requests for invalid inputs, want zero", got)
	}
}

func TestTickerParams_BuildPathRequiresExchange(t *testing.T) {
	baseURL := &url.URL{Scheme: "https", Host: "example.test"}
	for _, exchange := range []*string{nil, GetPtrString(" \t")} {
		params := &TickerParams{ExchangeCode: exchange}
		if _, err := params.BuildPath(baseURL); err == nil || !strings.Contains(err.Error(), "exchange code") {
			t.Errorf("BuildPath error = %v, want exchange code error", err)
		}
	}
}
