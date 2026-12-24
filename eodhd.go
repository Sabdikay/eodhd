// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package eodhd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gocarina/gocsv"
	"github.com/hashicorp/go-cleanhttp"
	"github.com/hashicorp/go-retryablehttp"
	"golang.org/x/time/rate"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// RequestFormat represents the response serialization format requested from the EODHD API.
type RequestFormat string

const (
	defaultBaseUrl     = "https://eodhd.com/api/"
	defaultCountryCode = "US"
	urlDateFormat      = "2006-01-02"
	userAgent          = "go-eodhd"
)

const (
	formatJson RequestFormat = "json"
	formatCSV  RequestFormat = "csv"
)

// DefaultRateLimitPercent and DefaultBurstPercent are the limiter settings a new
// Client uses unless SetPercentOfRateLimit overrides them.
const (
	DefaultRateLimitPercent = 0.75
	DefaultBurstPercent     = 0.25
)

// DefaultTimeout is the time limit a new Client puts on each HTTP attempt,
// including reading the response body, unless SetTimeout overrides it.
const DefaultTimeout = 60 * time.Second

// maxRetryDelay caps the wait before a single retry, independently of the HTTP timeout.
const maxRetryDelay = 60 * time.Second

// GetFormatCsv returns a pointer to the CSV request format.
func GetFormatCsv() *RequestFormat {
	f := formatCSV
	return &f
}

// GetFormatJson returns a pointer to the JSON request format.
func GetFormatJson() *RequestFormat {
	f := formatJson
	return &f
}

// RequestClient defines the HTTP client operations used by API services.
type RequestClient interface {
	NewGetRequest(ctx context.Context, requestUrl string, headers *map[string]string) (*retryablehttp.Request, error)
	Do(req *retryablehttp.Request, data interface{}) (*Response, error)
	GetApiToken() string
	GetBaseUrl() *url.URL
}

// Client manages communication with the EODHD API and retries requests that fail with 429 or 5xx.
type Client struct {
	client        *retryablehttp.Client
	baseUrl       *url.URL
	apiToken      string
	countryCode   string
	defaultFormat RequestFormat
	UserAgent     string

	limiter           atomic.Pointer[rate.Limiter]
	maxPercentOfLimit float64
	limiterBurst      float64

	// services
	OhlcvService     *OhlcvService
	ExchangesService *ExchangesService
	TickerService    *TickerService
	BulkEodService   *BulkEodService
	SearchService    *SearchService
	SplitService     *SplitService
	DividendService  *DividendService
	CalendarService  *CalendarService
}

// NewClient creates a new EODHD API client with the given API token and optional configuration.
// Reuse the client across requests to take advantage of its connection pool.
func NewClient(token string, options ...ClientOption) (*Client, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("api token must not be empty")
	}

	client := &Client{
		apiToken:          token,
		countryCode:       defaultCountryCode,
		defaultFormat:     formatCSV,
		UserAgent:         userAgent,
		maxPercentOfLimit: DefaultRateLimitPercent,
		limiterBurst:      DefaultBurstPercent,
	}
	err := client.setBaseUrl(defaultBaseUrl)
	if err != nil {
		return nil, err
	}

	httpClient := cleanhttp.DefaultPooledClient()
	httpClient.Timeout = DefaultTimeout
	httpClient.CheckRedirect = checkRedirect
	client.client = &retryablehttp.Client{
		CheckRetry: func(ctx context.Context, resp *http.Response, err error) (bool, error) {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			if err != nil {
				return false, err
			}
			if resp.StatusCode == 429 || resp.StatusCode >= 500 {
				return true, nil
			}
			return false, nil
		},
		Backoff: func(minWait, maxWait time.Duration, attemptNum int, resp *http.Response) time.Duration {
			return min(retryablehttp.RateLimitLinearJitterBackoff(minWait, maxWait, attemptNum, resp), maxRetryDelay)
		},
		ErrorHandler: retryablehttp.PassthroughErrorHandler,
		// EODHD counts every attempt against the per-minute quota, so each
		// retry waits on the limiter as the first attempt does in Do.
		PrepareRetry: func(req *http.Request) error {
			if limiter := client.limiter.Load(); limiter != nil {
				return waitForLimiter(req.Context(), limiter)
			}
			return nil
		},
		HTTPClient:   httpClient,
		RetryWaitMin: 250 * time.Millisecond,
		RetryWaitMax: 1 * time.Second,
		RetryMax:     5,
	}

	client.OhlcvService = NewOhlcvService(client)
	client.ExchangesService = NewExchangesService(client)
	client.TickerService = NewTickerService(client)
	client.BulkEodService = NewBulkEodService(client)
	client.SearchService = NewSearchService(client)
	client.SplitService = NewSplitService(client)
	client.DividendService = NewDividendService(client)
	client.CalendarService = NewCalendarService(client)

	err = client.applyOptions(options...)
	if err != nil {
		return nil, err
	}

	return client, nil
}

func (c *Client) applyOptions(options ...ClientOption) error {
	for _, fn := range options {
		if fn != nil {
			err := fn(c)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// GetApiToken returns the API token configured on the client.
func (c *Client) GetApiToken() string {
	return c.apiToken
}

// GetCountryCode returns the default country code configured on the client.
func (c *Client) GetCountryCode() string {
	return c.countryCode
}

// GetBaseUrl returns a copy of the base URL used for API requests.
func (c *Client) GetBaseUrl() *url.URL {
	u := *c.baseUrl
	return &u
}

// GetDefaultFormat returns the default response format configured on the client.
func (c *Client) GetDefaultFormat() RequestFormat {
	return c.defaultFormat
}

func (c *Client) setBaseUrl(urlStr string) error {
	if !strings.HasSuffix(urlStr, "/") {
		urlStr += "/"
	}

	baseURL, err := url.Parse(urlStr)
	if err != nil {
		return err
	}

	c.baseUrl = baseURL
	return nil
}

// NewGetRequest constructs a retryable HTTP GET request with the client's User-Agent and optional headers.
// Do honors ctx: cancelling it ends the rate-limit wait, the request and any pending retry.
func (c *Client) NewGetRequest(ctx context.Context, requestUrl string, headers *map[string]string) (*retryablehttp.Request, error) {
	reqHeaders := make(http.Header)
	if c.UserAgent != "" {
		reqHeaders.Set("User-Agent", c.UserAgent)
	}

	if headers != nil {
		for k, v := range *headers {
			reqHeaders.Set(k, v)
		}
	}

	req, err := retryablehttp.NewRequestWithContext(ctx, http.MethodGet, requestUrl, nil)
	if err != nil {
		return nil, redactTokenInError(err)
	}

	for k, v := range reqHeaders {
		req.Header[k] = v
	}

	return req, nil
}

// newRateLimiter builds a limiter from EODHD's per-minute limit, scaled by the
// client's maxPercentOfLimit and limiterBurst. It returns nil when the scaled
// limit is not positive, such as with SetPercentOfRateLimit(0), because a
// limiter with a zero limit would refuse every request once its burst is spent.
func (c *Client) newRateLimiter(limitAmt int) *rate.Limiter {
	rl := float64(limitAmt) / 60.0

	limit := rate.Limit(rl * c.maxPercentOfLimit)
	if limit <= 0 {
		return nil
	}
	burst := 1

	if int(rl*c.limiterBurst) > 1 {
		burst = int(rl * c.limiterBurst)
	}

	return rate.NewLimiter(limit, burst)
}

// maxRedirects is the limit that net/http uses when CheckRedirect is not set.
const maxRedirects = 10

// checkRedirect removes the Referer header, in which net/http would send the
// previous URL, and with it the API token, to the target of a redirect.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	req.Header.Del("Referer")
	return nil
}

// apiTokenValue matches the value of the api_token query parameter in a URL.
var apiTokenValue = regexp.MustCompile(`(api_token=)[^&#]*`)

// redactAPIToken replaces the api_token value in a URL or query string with REDACTED.
func redactAPIToken(rawURL string) string {
	return apiTokenValue.ReplaceAllString(rawURL, "${1}REDACTED")
}

// redactTokenInError returns err with the api_token value masked when err is
// a *url.Error, whose message otherwise includes the full request URL. It
// returns a copy, so errors.As and errors.Is still reach the cause.
func redactTokenInError(err error) error {
	urlErr, ok := err.(*url.Error)
	if !ok {
		return err
	}
	redacted := *urlErr
	redacted.URL = redactAPIToken(urlErr.URL)
	return &redacted
}

// Response wraps an http.Response with parsed EODHD rate-limit header values.
type Response struct {
	*http.Response

	RateLimit          int
	RateLimitRemaining int
}

const (
	// RateLimitHeader is the HTTP header containing the per-minute API rate limit.
	RateLimitHeader = "X-RateLimit-Limit"
	// RateLimitRemainingHeader is the HTTP header containing the remaining requests in the current window.
	RateLimitRemainingHeader = "X-RateLimit-Remaining"
)

// newResponse wraps response. It replaces response.Request with a copy whose
// URL has the api_token value masked, so a caller that logs the request URL
// does not leak the token. The request that was sent is not changed.
func newResponse(response *http.Response) *Response {
	if req := response.Request; req != nil && req.URL != nil {
		redacted := req.Clone(req.Context())
		redacted.URL.RawQuery = redactAPIToken(redacted.URL.RawQuery)
		response.Request = redacted
	}
	r := &Response{Response: response}
	r.SetHeaderValues()
	return r
}

// SetHeaderValues parses rate limit headers from the underlying HTTP response.
func (r *Response) SetHeaderValues() {
	if limit := r.Header.Get(RateLimitHeader); limit != "" {
		if v, err := strconv.Atoi(limit); err == nil {
			r.RateLimit = v
		}
	}
	if remaining := r.Header.Get(RateLimitRemainingHeader); remaining != "" {
		if v, err := strconv.Atoi(remaining); err == nil {
			r.RateLimitRemaining = v
		}
	}
}

// APIError represents a non-2xx HTTP response returned by the EODHD API.
type APIError struct {
	StatusCode int
	Body       string
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("eodhd api error: status %d", e.StatusCode)
	}
	return fmt.Sprintf("eodhd api error: status %d: %s", e.StatusCode, strings.TrimSpace(e.Body))
}

// Do executes req and unmarshals the CSV or JSON response body into data.
// It returns an *APIError when the API responds with a non-2xx status.
// The returned *Response is non-nil whenever an HTTP response is received,
// including when reading or decoding the body fails.
// The returned Response's Request.URL, and errors that carry the request URL
// such as transport failures, have the api_token value replaced with REDACTED.
//
// The first response that carries an X-RateLimit-Limit header configures the
// client's rate limiter. Every later call waits on that limiter before it sends
// its request, and again before each retry, because EODHD counts retries
// against the same quota. If the context ends first, or its deadline comes
// before the limiter would allow the request, Do returns an error that matches
// the context's error with errors.Is.
func (c *Client) Do(req *retryablehttp.Request, data interface{}) (*Response, error) {
	if limiter := c.limiter.Load(); limiter != nil {
		if err := waitForLimiter(req.Context(), limiter); err != nil {
			return nil, err
		}
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, redactTokenInError(err)
	}

	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	response := newResponse(resp)

	// The limit is only known from response headers, so the limiter is built
	// from the first response that reports one.
	if c.limiter.Load() == nil {
		if limiter := c.newRateLimiter(response.RateLimit); limiter != nil {
			c.limiter.CompareAndSwap(nil, limiter)
		}
	}

	reqFormat := req.URL.Query().Get("fmt")
	format := formatCSV
	if reqFormat != "" {
		format = RequestFormat(reqFormat)
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		// The response headers are still worth reading: a body that stops
		// short says nothing about the status or the rate limit.
		return response, err
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return response, &APIError{
			StatusCode: resp.StatusCode,
			Body:       string(bodyBytes),
		}
	}

	// A body that does not decode still came with a status and rate-limit
	// headers, so the response goes back with the error, as on the APIError
	// path. A caller that only needs the status no longer has to guard nil.
	if format == formatCSV {
		if isMarkup(bodyBytes) {
			return response, fmt.Errorf("eodhd: decode %s response: the body is HTML or XML", format)
		}
		err = gocsv.UnmarshalBytes(bodyBytes, data)
		if err != nil {
			return response, fmt.Errorf("eodhd: decode %s response: %w", format, err)
		}
	} else {
		err = json.Unmarshal(bodyBytes, data)
		if err != nil {
			return response, fmt.Errorf("eodhd: decode %s response: %w", format, err)
		}
	}

	return response, err
}

func isMarkup(body []byte) bool {
	text := bytes.TrimPrefix(body, []byte("\uFEFF"))
	return bytes.HasPrefix(bytes.TrimSpace(text), []byte("<"))
}

// waitForLimiter waits until limiter allows one request. The limiter refuses
// at once, with an error of its own, when ctx's deadline comes before the
// request would be allowed. That error is wrapped with
// context.DeadlineExceeded, so callers can match it with errors.Is.
func waitForLimiter(ctx context.Context, limiter *rate.Limiter) error {
	err := limiter.Wait(ctx)
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if _, ok := ctx.Deadline(); ok {
		return fmt.Errorf("%w: %v", context.DeadlineExceeded, err)
	}
	return err
}
