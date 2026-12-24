// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestDividendService_GetDividends(t *testing.T) {
	day := time.Date(2026, 5, 11, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, path, body string
		country          *string
		format           *RequestFormat
		from, to         *time.Time
		query            url.Values
		want             []*Dividend
	}{
		{
			name: "default JSON with nullable fields", path: "/api/div/EX%2FA.US",
			body: `[{"date":"2026-05-11","declarationDate":"2026-04-30","recordDate":"2026-05-11","paymentDate":"2026-05-14","period":"Quarterly","value":0.25,"unadjustedValue":0.5,"currency":"USD"},
				{"date":"2026-02-13","declarationDate":null,"recordDate":null,"paymentDate":null,"period":null,"value":0.2,"unadjustedValue":0.4,"currency":"CAD"}]`,
			query: url.Values{"api_token": {"test-token"}, "fmt": {"json"}},
			want: []*Dividend{
				{Date: "2026-05-11", DeclarationDate: GetPtrString("2026-04-30"), RecordDate: GetPtrString("2026-05-11"), PaymentDate: GetPtrString("2026-05-14"), Period: GetPtrString("Quarterly"), Value: 0.25, UnadjustedValue: 0.5, Currency: "USD"},
				{Date: "2026-02-13", Value: 0.2, UnadjustedValue: 0.4, Currency: "CAD"},
			},
		},
		{
			name: "CSV with same-day range", path: "/api/div/EX%2FA.X%2FY",
			country: GetPtrString("X/Y"), format: GetFormatCsv(), from: &day, to: &day,
			query: url.Values{"api_token": {"test-token"}, "fmt": {"csv"}, "from": {"2026-05-11"}, "to": {"2026-05-11"}},
			body:  "Date,Dividends\n2026-05-11,0.25\n", want: []*Dividend{{Date: "2026-05-11", Value: 0.25}},
		},
		{
			name: "empty JSON with open start", path: "/api/div/EX%2FA.US", to: &day,
			query: url.Values{"api_token": {"test-token"}, "fmt": {"json"}, "to": {"2026-05-11"}},
			body:  "[]", want: []*Dividend{},
		},
		{
			name: "empty CSV with open end", path: "/api/div/EX%2FA.US", from: &day, format: GetFormatCsv(),
			query: url.Values{"api_token": {"test-token"}, "fmt": {"csv"}, "from": {"2026-05-11"}},
			body:  "Date,Dividends\n", want: []*Dividend{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.EscapedPath() != tc.path || !reflect.DeepEqual(r.URL.Query(), tc.query) {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL)
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			c, err := NewClient("test-token", SetBaseURL(server.URL+"/api"))
			if err != nil {
				t.Fatal(err)
			}
			got, resp, err := c.DividendService.GetDividends(t.Context(), "EX/A", tc.country, tc.format, tc.from, tc.to)
			if err != nil || resp == nil {
				t.Fatalf("GetDividends: response %v, error %v", resp, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("GetDividends = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDividendService_ValidationAndAPIError(t *testing.T) {
	c, requests := newErrorPathClient(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	day := time.Date(2026, 5, 11, 0, 0, 0, 0, time.UTC)
	tomorrow := day.AddDate(0, 0, 1)
	for _, tc := range []struct {
		symbol   string
		country  *string
		from, to *time.Time
	}{
		{" ", nil, nil, nil}, {"AAPL", GetPtrString("  "), nil, nil}, {"AAPL", nil, &tomorrow, &day},
	} {
		if got, resp, err := c.DividendService.GetDividends(t.Context(), tc.symbol, tc.country, nil, tc.from, tc.to); got != nil || resp != nil || err == nil {
			t.Fatalf("invalid request: got %v, %v, %v", got, resp, err)
		}
	}
	if requests.Load() != 0 {
		t.Fatal("validation sent a request")
	}
	got, resp, err := c.DividendService.GetDividends(t.Context(), "UNKNOWN", nil, nil, nil, nil)
	var apiErr *APIError
	if got != nil || resp == nil || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("HTTP 404: got %v, %v, %v", got, resp, err)
	}
}

func TestDividendService_DecodeErrorPreservesResponse(t *testing.T) {
	var jsonErr *json.SyntaxError
	var csvErr *csv.ParseError
	for _, tc := range []struct {
		name, body string
		format     *RequestFormat
		target     any
	}{
		{"JSON", `[{"date":`, nil, &jsonErr},
		{"CSV", "Date,Dividends\n2026-05-11,\"0.25\n", GetFormatCsv(), &csvErr},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, tc.body) })
			data, resp, err := c.DividendService.GetDividends(t.Context(), "AAPL", nil, tc.format, nil, nil)
			if data != nil || resp == nil || resp.StatusCode != http.StatusOK || !errors.As(err, tc.target) {
				t.Fatalf("malformed %s: got %v, %v, %v", tc.name, data, resp, err)
			}
		})
	}
}

func TestDividendService_ContextCanceled(t *testing.T) {
	c, requests := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "[]") })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	data, resp, err := c.DividendService.GetDividends(ctx, "AAPL", nil, nil, nil, nil)
	if data != nil || resp != nil || !errors.Is(err, context.Canceled) || requests.Load() != 0 {
		t.Fatalf("canceled request: got %v, %v, %v; sent %d", data, resp, err, requests.Load())
	}
}
