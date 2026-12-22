// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSearchService_Search(t *testing.T) {
	for _, tt := range []struct {
		name    string
		query   string
		path    string
		options *SearchOptions
	}{
		{"filters with company name", "Apple Inc", "/api/search/Apple%20Inc", &SearchOptions{Limit: 10, Type: "stock", Exchange: "US"}},
		{"default options", "US0378331005", "/api/search/US0378331005", nil},
		{"escapes the query as one segment", "A/B%25", "/api/search/A%2FB%2525", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.EscapedPath() != tt.path {
					t.Errorf("request = %s %s, want GET %s", r.Method, r.URL.EscapedPath(), tt.path)
				}
				q := r.URL.Query()
				if q.Get("api_token") != "test-token" || q.Get("fmt") != "json" {
					t.Errorf("missing token or JSON format: %v", q)
				}
				if tt.options == nil {
					if q.Has("limit") || q.Has("type") || q.Has("exchange") {
						t.Errorf("unexpected filters: %v", q)
					}
				} else if q.Get("limit") != "10" || q.Get("type") != "stock" || q.Get("exchange") != "US" {
					t.Errorf("incorrect filters: %v", q)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`[{"Code":"AAPL","Exchange":"US","Name":"Apple Inc.","Type":"Common Stock","Country":"USA","Currency":"USD","ISIN":"US0378331005","isPrimary":true,"previousClose":326.57,"previousCloseDate":"2026-09-10"}]`))
			}))
			defer srv.Close()

			c, err := NewClient("test-token")
			if err != nil {
				t.Fatal(err)
			}
			if err := c.setBaseUrl(srv.URL + "/api/"); err != nil {
				t.Fatal(err)
			}

			results, resp, err := c.SearchService.Search(context.Background(), tt.query, tt.options)
			if err != nil {
				t.Fatal(err)
			}
			if resp == nil || len(results) != 1 || results[0] == nil {
				t.Fatalf("unexpected results: %+v; response: %+v", results, resp)
			}
			isin := "US0378331005"
			want := SearchResult{
				Code: "AAPL", Exchange: "US", Name: "Apple Inc.", Type: "Common Stock", Country: "USA", Currency: "USD",
				ISIN: &isin, IsPrimary: true, PreviousClose: 326.57, PreviousCloseDate: "2026-09-10",
			}
			if !reflect.DeepEqual(results[0], &want) {
				t.Errorf("result = %+v, want %+v", *results[0], want)
			}
		})
	}
}

func TestSearchService_SearchNullISIN(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"Code":"EXAMPLE","ISIN":null}]`))
	}))
	defer srv.Close()

	c, err := NewClient("test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.setBaseUrl(srv.URL + "/api/"); err != nil {
		t.Fatal(err)
	}

	results, _, err := c.SearchService.Search(context.Background(), "EXAMPLE", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0] == nil {
		t.Fatalf("unexpected results: %+v", results)
	}
	if results[0].ISIN != nil {
		t.Errorf("ISIN = %q, want nil", *results[0].ISIN)
	}
}

func TestSearchService_RejectsInvalidInputBeforeRequest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid input sent a request")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	c, err := NewClient("test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.setBaseUrl(srv.URL); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		query   string
		limit   int
		message string
	}{
		{"", 0, "search query is required"},
		{"  \t", 0, "search query is required"},
		{".", 0, "path segment"},
		{"..", 0, "path segment"},
		{"AAPL", -1, "search limit"},
		{"AAPL", 501, "search limit"},
	} {
		t.Run(fmt.Sprintf("%q/%d", tt.query, tt.limit), func(t *testing.T) {
			results, resp, err := c.SearchService.Search(context.Background(), tt.query, &SearchOptions{Limit: tt.limit})
			if err == nil || !strings.Contains(err.Error(), tt.message) || results != nil || resp != nil {
				t.Fatalf("got (%v, %v, %v), want an error containing %q and no response", results, resp, err, tt.message)
			}
		})
	}
}
