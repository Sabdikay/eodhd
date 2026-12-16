// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// newRetryLimiterServer answers 429 on the given request numbers and 200 with
// an empty JSON array otherwise. Every response reports a limit of 60 per
// minute, which is 1 request per second at 100%.
func newRetryLimiterServer(t *testing.T, failOn ...int32) (*httptest.Server, *int32) {
	t.Helper()
	var n int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(RateLimitHeader, "60")
		k := atomic.AddInt32(&n, 1)
		for _, f := range failOn {
			if k == f {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

func newFastRetryClient(t *testing.T) *Client {
	t.Helper()
	c, err := NewClient("t", SetPercentOfRateLimit(1))
	if err != nil {
		t.Fatal(err)
	}
	// Remove the retry backoff so that only the limiter can space the attempts.
	c.client.Backoff = func(_, _ time.Duration, _ int, _ *http.Response) time.Duration { return time.Millisecond }
	return c
}

func doJSON(ctx context.Context, c *Client, u string) error {
	req, err := c.NewGetRequest(ctx, u+"/x?fmt=json", nil)
	if err != nil {
		return err
	}
	var out []*Ohlcv
	_, err = c.Do(req, &out)
	return err
}

func TestClient_Do_RetriesWaitOnLimiter(t *testing.T) {
	srv, n := newRetryLimiterServer(t, 2, 3) // 1st call primes the limiter, then 2 failures
	c := newFastRetryClient(t)

	if err := doJSON(context.Background(), c, srv.URL); err != nil {
		t.Fatal(err) // learns the limit
	}
	start := time.Now()
	if err := doJSON(context.Background(), c, srv.URL); err != nil {
		t.Fatal(err) // 429, 429, 200
	}
	if got := atomic.LoadInt32(n); got != 4 {
		t.Fatalf("server saw %d requests, want 4", got)
	}
	if el := time.Since(start); el < 1800*time.Millisecond {
		t.Fatalf("3 attempts took %v; retries were not rate limited", el)
	}
}

func TestClient_Do_RetryLimiterWaitHonorsContext(t *testing.T) {
	srv, n := newRetryLimiterServer(t, 2, 3, 4, 5, 6, 7)
	c := newFastRetryClient(t)

	if err := doJSON(context.Background(), c, srv.URL); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	err := doJSON(ctx, c, srv.URL)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want one that matches context.DeadlineExceeded", err)
	}
	// The limiter allows one attempt per second, so the deadline ends the
	// call long before all six retries are sent.
	if got := atomic.LoadInt32(n); got > 3 {
		t.Fatalf("server saw %d requests, want at most 3", got)
	}
}
