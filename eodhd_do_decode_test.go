// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/go-retryablehttp"
)

// A 200 with a body the library cannot decode still carries a status code and
// rate-limit headers, so Do must return the response with the error (#53).
func TestClient_Do_DecodeFailureKeepsResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set(RateLimitRemainingHeader, "3")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>maintenance page</html>"))
	}))
	defer srv.Close()

	c, err := NewClient("token", SetPercentOfRateLimit(0))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := c.setBaseUrl(srv.URL); err != nil {
		t.Fatalf("setBaseUrl: %v", err)
	}

	req, err := retryablehttp.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/api/ohlcv?fmt=json", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}

	var out map[string]any
	res, err := c.Do(req, &out)
	if err == nil {
		t.Fatal("Do decoded an HTML body as JSON")
	}
	if res == nil {
		t.Fatal("Do returned a nil response, so the status and rate-limit headers are lost")
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if res.RateLimitRemaining != 3 {
		t.Fatalf("rate limit remaining = %d, want 3", res.RateLimitRemaining)
	}
	var syntaxErr *json.SyntaxError
	if !errors.As(err, &syntaxErr) {
		t.Fatalf("error = %v, want wrapped *json.SyntaxError", err)
	}
	if !strings.HasPrefix(err.Error(), "eodhd: decode json response:") {
		t.Fatalf("error = %q, want the decode json prefix", err)
	}
}

// A 200 with an empty CSV body must keep the response just like a failed JSON
// decode: the status and rate-limit headers are still available (#53).
func TestClient_Do_EmptyCSVBodyKeepsResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(RateLimitRemainingHeader, "5")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c, err := NewClient("token", SetPercentOfRateLimit(0))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := c.setBaseUrl(srv.URL); err != nil {
		t.Fatalf("setBaseUrl: %v", err)
	}

	req, err := retryablehttp.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/api/ohlcv", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}

	var out []map[string]any
	res, err := c.Do(req, &out)
	if err == nil {
		t.Fatal("Do decoded an empty CSV body")
	}
	if res == nil {
		t.Fatal("Do returned a nil response, so the status and rate-limit headers are lost")
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.StatusCode)
	}
	if res.RateLimitRemaining != 5 {
		t.Fatalf("rate limit remaining = %d, want 5", res.RateLimitRemaining)
	}
	if !strings.HasPrefix(err.Error(), "eodhd: decode csv response:") {
		t.Fatalf("error = %q, want the wrapped CSV decode prefix", err)
	}
}
