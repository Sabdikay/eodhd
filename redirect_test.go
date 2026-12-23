// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// The request URL holds the token, and Go sends that URL to the target of a
// redirect in the Referer header unless the client prevents it.
func TestClient_Do_RedirectDoesNotSendTheToken(t *testing.T) {
	const token = "secret-token"
	var target *http.Request
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		target = r.Clone(context.Background())
		_, _ = w.Write([]byte(`[{"date":"2024-01-02","close":1.5}]`))
	}))
	defer other.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("api_token"); got != token {
			t.Errorf("api_token = %q, want the token in the first request", got)
		}
		http.Redirect(w, r, other.URL+"/moved", http.StatusFound)
	}))
	defer api.Close()

	c, err := NewClient(token, SetBaseURL(api.URL))
	if err != nil {
		t.Fatal(err)
	}
	bars, _, err := c.OhlcvService.GetOhlcv(context.Background(), "AAPL", nil, GetFormatJson(), nil, nil)
	if err != nil {
		t.Fatalf("the redirect was not followed: %v", err)
	}
	if len(bars) != 1 || bars[0].Close != 1.5 {
		t.Errorf("bars = %v, want the one from the redirect target", bars)
	}
	if strings.Contains(target.URL.String(), token) {
		t.Errorf("the target received the token in its URL: %s", target.URL)
	}
	for name, values := range target.Header {
		if strings.Contains(strings.Join(values, " "), token) {
			t.Errorf("the target received the token in the %s header: %s", name, values)
		}
	}
}

func TestClient_Do_RedirectLoopEnds(t *testing.T) {
	const token = "secret-token"
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, r.URL.String(), http.StatusFound)
	}))
	defer srv.Close()

	c, err := NewClient(token, SetBaseURL(srv.URL))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = c.OhlcvService.GetOhlcv(context.Background(), "AAPL", nil, GetFormatJson(), nil, nil)
	if err == nil {
		t.Fatal("err = nil, want an error after too many redirects")
	}
	if strings.Contains(err.Error(), token) {
		t.Errorf("the error holds the token: %v", err)
	}
	if got := hits.Load(); got != 10 {
		t.Errorf("server saw %d requests, want 10", got)
	}
}
