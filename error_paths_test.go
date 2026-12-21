// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// newErrorPathClient returns a client pointed at a server that runs handler,
// and a counter of the requests that reached the server.
func newErrorPathClient(t *testing.T, handler http.HandlerFunc) (*Client, *atomic.Int64) {
	t.Helper()
	var requests atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler(w, r)
	}))
	t.Cleanup(srv.Close)

	client, err := NewClient("test-token", SetBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	return client, &requests
}

func TestServices_RejectInvalidRequestsBeforeSending(t *testing.T) {
	client, requests := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[]"))
	})
	ctx := context.Background()
	var nilCtx context.Context
	format := GetFormatJson()

	cases := []struct {
		name string
		call func() error
	}{
		{"tickers dot segment", func() error {
			_, _, err := client.TickerService.GetTickers(ctx, "..", format)
			return err
		}},
		{"bulk dot segment", func() error {
			_, _, err := client.BulkEodService.GetBulkEod(ctx, GetPtrString(".."), format)
			return err
		}},
		{"tickers nil context", func() error {
			_, _, err := client.TickerService.GetTickers(nilCtx, "US", format)
			return err
		}},
		{"bulk nil context", func() error {
			_, _, err := client.BulkEodService.GetBulkEod(nilCtx, nil, format)
			return err
		}},
		{"ohlcv nil context", func() error {
			_, _, err := client.OhlcvService.GetOhlcv(nilCtx, "AAPL", nil, format, nil, nil)
			return err
		}},
		{"exchanges nil context", func() error {
			_, _, err := client.ExchangesService.GetExchanges(nilCtx)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.call(); err == nil {
				t.Error("error = nil, want an error")
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("sent %d requests, want 0", got)
	}
}

func TestTickerService_GetTickers_NilFormatUsesCSV(t *testing.T) {
	client, _ := newErrorPathClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("fmt"); got != "csv" {
			t.Errorf("fmt = %q, want csv", got)
		}
		_, _ = w.Write([]byte("Code,Name\nAAPL,Apple Inc\n"))
	})

	tickers, _, err := client.TickerService.GetTickers(context.Background(), "US", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tickers) != 1 || tickers[0].Code != "AAPL" {
		t.Errorf("tickers = %+v, want one AAPL ticker", tickers)
	}
}

func TestClient_Do_TruncatedBodyKeepsResponse(t *testing.T) {
	client, _ := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(RateLimitRemainingHeader, "42")
		w.Header().Set("Content-Length", "100")
		_, _ = w.Write([]byte("[]"))
	})

	_, resp, err := client.ExchangesService.GetExchanges(context.Background())
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("error = %v, want io.ErrUnexpectedEOF", err)
	}
	if resp == nil {
		t.Fatal("response = nil, want the status and headers that arrived")
	}
	if resp.StatusCode != http.StatusOK || resp.RateLimitRemaining != 42 {
		t.Errorf("status = %d, remaining = %d, want 200 and 42", resp.StatusCode, resp.RateLimitRemaining)
	}
}

func TestClient_Do_CancelledContextAtLimiter(t *testing.T) {
	client, requests := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(RateLimitHeader, "60")
		_, _ = w.Write([]byte("[]"))
	})
	// The first response configures the limiter.
	if _, _, err := client.ExchangesService.GetExchanges(context.Background()); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := client.ExchangesService.GetExchanges(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("server received %d requests, want 1", got)
	}
}

func TestAPIError_Error(t *testing.T) {
	cases := []struct {
		name string
		err  APIError
		want string
	}{
		{"empty body", APIError{StatusCode: 404}, "eodhd api error: status 404"},
		{"body", APIError{StatusCode: 402, Body: "limit reached\n"}, "eodhd api error: status 402: limit reached"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}
