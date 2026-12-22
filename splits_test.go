package eodhd

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSplitService_GetSplits(t *testing.T) {
	day := time.Date(2024, 6, 10, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, path, body string
		country          *string
		format           *RequestFormat
		from, to         *time.Time
		query            url.Values
		want             []*Split
	}{
		{
			name: "default CSV", path: "/api/splits/EX%2FA.US",
			body:  "Date,Stock Splits\n2024-06-10,10.000000/1.000000\n",
			query: url.Values{"api_token": {"test-token"}, "fmt": {"csv"}},
			want:  []*Split{{Date: "2024-06-10", Split: "10.000000/1.000000"}},
		},
		{
			name: "JSON date range", path: "/api/splits/EX%2FA.XETRA",
			body:    `[{"date":"2024-06-10","split":"1.0/8.0"}]`,
			country: GetPtrString("XETRA"), format: GetFormatJson(), from: &day, to: &day,
			query: url.Values{"api_token": {"test-token"}, "fmt": {"json"}, "from": {"2024-06-10"}, "to": {"2024-06-10"}},
			want:  []*Split{{Date: "2024-06-10", Split: "1.0/8.0"}},
		},
		{
			name: "empty history", path: "/api/splits/EX%2FA.US", body: `[]`,
			format: GetFormatJson(), to: &day,
			query: url.Values{"api_token": {"test-token"}, "fmt": {"json"}, "to": {"2024-06-10"}},
			want:  []*Split{},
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
			data, resp, err := c.SplitService.GetSplits(t.Context(), "EX/A", tc.country, tc.format, tc.from, tc.to)
			if err != nil || resp == nil || !reflect.DeepEqual(data, tc.want) {
				t.Fatalf("GetSplits: got %+v, response %v, err %v; want %+v", data, resp, err, tc.want)
			}
		})
	}
}

func TestSplitService_ValidationAndAPIError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "symbol not found", http.StatusNotFound) }))
	defer server.Close()
	c, err := NewClient("test-token", SetBaseURL(server.URL))
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	later := day.AddDate(0, 0, 1)
	for _, tc := range []struct {
		symbol   string
		country  *string
		from, to *time.Time
	}{
		{" ", nil, nil, nil}, {"AAPL", GetPtrString(" "), nil, nil}, {"AAPL", nil, &later, &day},
	} {
		data, resp, err := c.SplitService.GetSplits(t.Context(), tc.symbol, tc.country, nil, tc.from, tc.to)
		if data != nil || resp != nil || err == nil {
			t.Fatalf("expected validation before request: got %v, %v, %v", data, resp, err)
		}
	}
	data, resp, err := c.SplitService.GetSplits(t.Context(), "UNKNOWN", nil, nil, nil, nil)
	var apiErr *APIError
	if data != nil || resp == nil || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusNotFound {
		t.Fatalf("expected API error and response, got %v, %v, %v", data, resp, err)
	}
}

func TestSplit_Ratio(t *testing.T) {
	for text, want := range map[string]float64{"3.000000/2.000000": 1.5, "1.000000/8.000000": 0.125, "10000.000000/6641.000000": 10000.0 / 6641.0, "1.5/2.5": 0.6, "3/2": 1.5, "0002/0.25": 8} {
		if got, err := (&Split{Split: text}).Ratio(); err != nil || got != want {
			t.Errorf("Ratio(%q) = %v, %v; want %v", text, got, err, want)
		}
	}
	for _, text := range []string{"", "3", "/2", "3/", "a/2", "1/b", "1/2/3", "1/0", "NaN/1", "1/Inf", "1/-2",
		"0x1p2/1", "1_000/1", "1e2/1", "1/1e2", "1/+2", "1./2", ".1/2", "1/2.3.4", "1/ 2", "0/2",
	} {
		if _, err := (&Split{Split: text}).Ratio(); err == nil {
			t.Errorf("Ratio(%q) should fail", text)
		}
	}
	for name, text := range map[string]string{
		"operand overflow": strings.Repeat("9", 310) + "/1",
		"ratio overflow":   strings.Repeat("9", 308) + "/0.01",
		"ratio underflow":  "0." + strings.Repeat("0", 199) + "1/" + strings.Repeat("9", 200),
	} {
		if _, err := (&Split{Split: text}).Ratio(); err == nil {
			t.Errorf("%s: Ratio(%q) should fail", name, text)
		}
	}
}
