// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// A client built for a fake server needs to point at it: SetBaseURL is the
// exported way, because setBaseUrl is not reachable from another package.
func TestSetBaseURL(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`[{"Name":"US","Code":"US"}]`))
	}))
	defer srv.Close()

	c, err := NewClient("token", SetBaseURL(srv.URL+"/api"))
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if got, want := c.GetBaseUrl().String(), srv.URL+"/api/"; got != want {
		t.Fatalf("base URL = %q, want %q", got, want)
	}

	exchanges, resp, err := c.ExchangesService.GetExchanges(context.Background())
	if err != nil {
		t.Fatalf("GetExchanges: %v", err)
	}
	if got, want := gotPath, "/api/exchanges-list/"; got != want {
		t.Fatalf("request path = %q, want %q", got, want)
	}
	if resp == nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("response = %+v, want status 200", resp)
	}
	if len(exchanges) != 1 || exchanges[0].Code != "US" {
		t.Fatalf("exchanges = %+v, want the US exchange", exchanges)
	}

	for _, bad := range []string{
		"",
		"not a url",
		"/relative/only",
		"://bad",
		"https://example.com/api?key=abc",
		"https://example.com/api#fragment",
		"https://user:pass@example.com/api",
	} {
		if _, err := NewClient("token", SetBaseURL(bad)); err == nil {
			t.Errorf("NewClient accepted base URL %q", bad)
		}
	}
}

// One SetBaseURL option may be shared by clients built concurrently, so the
// option must not write to its captured argument. Run with -race.
func TestSetBaseURLSharedOptionConcurrent(t *testing.T) {
	opt := SetBaseURL(" https://example.com/api ")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, err := NewClient("token", opt)
			if err != nil {
				t.Errorf("NewClient: %v", err)
				return
			}
			if got, want := c.GetBaseUrl().String(), "https://example.com/api/"; got != want {
				t.Errorf("base URL = %q, want %q", got, want)
			}
		}()
	}
	wg.Wait()
}
