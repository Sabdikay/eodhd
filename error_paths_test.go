// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/time/rate"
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
		{"search nil context", func() error {
			_, _, err := client.SearchService.Search(nilCtx, "AAPL", nil)
			return err
		}},
		{"splits nil context", func() error {
			_, _, err := client.SplitService.GetSplits(nilCtx, "AAPL", nil, format, nil, nil)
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

// serviceCalls calls every service method once with valid arguments and
// reports whether the call returned data.
func serviceCalls(client *Client) map[string]func() (bool, *Response, error) {
	ctx := context.Background()
	format := GetFormatJson()
	return map[string]func() (bool, *Response, error){
		"ohlcv": func() (bool, *Response, error) {
			data, resp, err := client.OhlcvService.GetOhlcv(ctx, "AAPL", nil, format, nil, nil)
			return data != nil, resp, err
		},
		"exchanges": func() (bool, *Response, error) {
			data, resp, err := client.ExchangesService.GetExchanges(ctx)
			return data != nil, resp, err
		},
		"tickers": func() (bool, *Response, error) {
			data, resp, err := client.TickerService.GetTickers(ctx, "US", format)
			return data != nil, resp, err
		},
		"bulk": func() (bool, *Response, error) {
			data, resp, err := client.BulkEodService.GetBulkEod(ctx, nil, format)
			return data != nil, resp, err
		},
		"search": func() (bool, *Response, error) {
			data, resp, err := client.SearchService.Search(ctx, "AAPL", nil)
			return data != nil, resp, err
		},
		"splits": func() (bool, *Response, error) {
			data, resp, err := client.SplitService.GetSplits(ctx, "AAPL", nil, format, nil, nil)
			return data != nil, resp, err
		},
	}
}

func TestServices_APIErrorKeepsResponse(t *testing.T) {
	client, _ := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "access denied", http.StatusForbidden)
	})
	for name, call := range serviceCalls(client) {
		t.Run(name, func(t *testing.T) {
			hasData, resp, err := call()
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden {
				t.Errorf("error = %v, want an APIError with status 403", err)
			}
			if resp == nil || resp.StatusCode != http.StatusForbidden {
				t.Errorf("response = %v, want status 403", resp)
			}
			if hasData {
				t.Error("returned data with an API error")
			}
		})
	}
}

// The first element decodes before the second fails, so a service that passed
// partial data through would be caught here.
func TestServices_DecodeErrorDiscardsPartialData(t *testing.T) {
	client, _ := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{}, 1]`))
	})
	for name, call := range serviceCalls(client) {
		t.Run(name, func(t *testing.T) {
			hasData, resp, err := call()
			if err == nil || !strings.HasPrefix(err.Error(), "eodhd: decode json response:") {
				t.Errorf("error = %v, want a JSON decode error", err)
			}
			if resp == nil || resp.StatusCode != http.StatusOK {
				t.Errorf("response = %v, want status 200", resp)
			}
			if hasData {
				t.Error("returned partial data with a decode error")
			}
		})
	}
}

func TestClient_Do_RetryPolicy(t *testing.T) {
	cases := []struct {
		name         string
		failures     int64
		status       int
		wantRequests int64
		wantErr      bool
	}{
		{"recovers from 429", 1, http.StatusTooManyRequests, 2, false},
		{"recovers from 503", 2, http.StatusServiceUnavailable, 3, false},
		{"gives up after five retries", 100, http.StatusBadGateway, 6, true},
		{"does not retry 404", 100, http.StatusNotFound, 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var served atomic.Int64
			client, requests := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
				if served.Add(1) <= tc.failures {
					w.WriteHeader(tc.status)
					return
				}
				_, _ = w.Write([]byte("[]"))
			})
			client.client.RetryWaitMin = time.Millisecond
			client.client.RetryWaitMax = time.Millisecond

			_, _, err := client.ExchangesService.GetExchanges(context.Background())
			if tc.wantErr {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.status {
					t.Errorf("error = %v, want an APIError with status %d", err, tc.status)
				}
			} else if err != nil {
				t.Errorf("error = %v, want nil", err)
			}
			if got := requests.Load(); got != tc.wantRequests {
				t.Errorf("server received %d requests, want %d", got, tc.wantRequests)
			}
		})
	}
}

func TestWaitForLimiter_RefusalWithoutDeadline(t *testing.T) {
	err := waitForLimiter(context.Background(), rate.NewLimiter(1, 0))
	if err == nil {
		t.Fatal("error = nil, want the limiter's refusal")
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want no context error", err)
	}
}

func TestResponse_SetHeaderValues_IgnoresMalformed(t *testing.T) {
	header := make(http.Header)
	header.Set(RateLimitHeader, "unlimited")
	header.Set(RateLimitRemainingHeader, "1.5")
	resp := &Response{Response: &http.Response{Header: header}}
	resp.SetHeaderValues()
	if resp.RateLimit != 0 || resp.RateLimitRemaining != 0 {
		t.Errorf("limit = %d, remaining = %d, want 0 and 0", resp.RateLimit, resp.RateLimitRemaining)
	}
}

func TestClient_GetBaseUrl_ReturnsCopy(t *testing.T) {
	client, err := NewClient("test-token")
	if err != nil {
		t.Fatal(err)
	}
	client.GetBaseUrl().Host = "changed.example"
	if got := client.GetBaseUrl().String(); got != defaultBaseUrl {
		t.Errorf("base URL = %q, want %q", got, defaultBaseUrl)
	}
}
