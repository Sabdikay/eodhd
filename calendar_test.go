package eodhd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestCalendarService_GetEarnings(t *testing.T) {
	from := time.Date(2025, 2, 1, 23, 0, 0, 0, time.UTC)
	to := from.AddDate(0, 0, 7)
	for _, tc := range []struct {
		name     string
		symbols  []string
		from, to *time.Time
		want     url.Values
	}{
		{"defaults", nil, nil, nil, url.Values{}},
		{"symbols only", []string{"AAPL.US"}, nil, nil, url.Values{"symbols": {"AAPL.US"}}},
		{"from only", nil, &from, nil, url.Values{"from": {"2025-02-01"}}},
		{"to only", []string{}, nil, &to, url.Values{"to": {"2025-02-08"}}},
		{"full range and raw symbols", []string{"EX/A+B.US", "X&Y%Z.US"}, &from, &to, url.Values{"symbols": {"EX/A+B.US,X&Y%Z.US"}, "from": {"2025-02-01"}, "to": {"2025-02-08"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.Set("fmt", "json")
			tc.want.Set("api_token", "test-token")
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.EscapedPath() != "/api/calendar/earnings" || !reflect.DeepEqual(r.URL.Query(), tc.want) {
					t.Errorf("unexpected request %s %s (want query %v)", r.Method, r.URL, tc.want)
				}
				_, _ = io.WriteString(w, `{"earnings":[]}`)
			}))
			defer srv.Close()
			c, err := NewClient("test-token", SetBaseURL(srv.URL+"/api/"))
			if err != nil {
				t.Fatal(err)
			}
			data, resp, err := c.CalendarService.GetEarnings(t.Context(), tc.symbols, tc.from, tc.to)
			if err != nil || resp == nil || data == nil || len(data) != 0 {
				t.Fatalf("GetEarnings returned %+v, %v, %v", data, resp, err)
			}
		})
	}
}

func TestCalendarService_EarningsReports(t *testing.T) {
	c, _ := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-RateLimit-Limit", "100")
		_, _ = io.WriteString(w, `{"type":"Earnings","earnings":[
			{"code":"EX.US","report_date":"2025-02-04","date":"2024-12-31","before_after_market":"AfterMarket","currency":"USD","actual":0,"estimate":0.25,"difference":-0.25,"percent":-100},
			{"code":"PENDING.US","actual":null,"estimate":null,"difference":0,"percent":null,"currency":null,"before_after_market":null}
		]}`)
	})
	got, resp, err := c.CalendarService.GetEarnings(t.Context(), nil, nil, nil)
	if err != nil || resp == nil || resp.RateLimit != 100 || len(got) != 2 {
		t.Fatalf("GetEarnings returned %+v, %v, %v", got, resp, err)
	}
	actual, estimate, percent := 0.0, 0.25, -100.0
	want := []*EarningsReport{
		{Code: "EX.US", ReportDate: "2025-02-04", Date: "2024-12-31", BeforeAfterMarket: GetPtrString("AfterMarket"), Currency: GetPtrString("USD"), Actual: &actual, Estimate: &estimate, Difference: -0.25, Percent: &percent},
		{Code: "PENDING.US"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("unexpected earnings reports: %+v, %+v", got[0], got[1])
	}
}

func TestCalendarService_RejectsInvalidFilters(t *testing.T) {
	c, count := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `{"earnings":[]}`) })
	first := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	later := first.AddDate(0, 0, 1)
	for _, tc := range []struct {
		symbols  []string
		from, to *time.Time
	}{
		{[]string{"EX.US", " "}, nil, nil}, {[]string{"EX.US,X.US"}, nil, nil}, {nil, &later, &first},
	} {
		if data, resp, err := c.CalendarService.GetEarnings(t.Context(), tc.symbols, tc.from, tc.to); data != nil || resp != nil || err == nil {
			t.Errorf("expected validation error; got %+v, %v, %v", data, resp, err)
		}
	}
	if n := count.Load(); n != 0 {
		t.Errorf("%d requests for invalid filters", n)
	}
}

func TestCalendarService_EarningsErrors(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
	}{
		{http.StatusUnprocessableEntity, "bad dates"}, {http.StatusOK, `{"earnings": [`},
	} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			c, _ := newErrorPathClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, tc.body)
			})
			data, resp, err := c.CalendarService.GetEarnings(t.Context(), nil, nil, nil)
			if data != nil || resp == nil || resp.StatusCode != tc.code || err == nil {
				t.Fatalf("got %+v, %v, %v", data, resp, err)
			}
			if tc.code == http.StatusOK {
				var syntax *json.SyntaxError
				if !errors.As(err, &syntax) {
					t.Errorf("want JSON syntax error; got %v", err)
				}
			} else {
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.StatusCode != tc.code || apiErr.Body != tc.body {
					t.Errorf("want API error retaining response; got %v", err)
				}
			}
		})
	}
}
