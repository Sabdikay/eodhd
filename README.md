# eodhd

[![CI](https://github.com/paulschick/eodhd/actions/workflows/ci.yml/badge.svg?branch=master)](https://github.com/paulschick/eodhd/actions/workflows/ci.yml)
[![Coverage](https://codecov.io/gh/paulschick/eodhd/graph/badge.svg?branch=master)](https://app.codecov.io/gh/paulschick/eodhd)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Go Reference](https://pkg.go.dev/badge/github.com/paulschick/eodhd.svg)](https://pkg.go.dev/github.com/paulschick/eodhd)

Go API wrapper for the [EODHD (End of Day Historical Data)](https://eodhd.com/financial-apis/) financial API, with built-in rate limiting, automatic retries, and support for both CSV and JSON response formats.

## Why this client

- **Rate limiting from EODHD's own headers.** The client reads your per-minute limit from the first response that reports it, then paces later requests and retries against it.
- **`Retry-After` support.** Retries of `429` and `503` responses wait as long as the server asks, up to 60 seconds.
- **Context cancellation.** Cancelling a call's `context.Context` ends the rate-limit wait, the request in flight, and any pending retry.
- **Token redaction.** The client masks your API token in the errors and response URLs it returns.
- **Tested.** CI runs the test suite with Go's race detector on every pull request.

## Installation

```bash
go get github.com/paulschick/eodhd
```

## Quick Start

```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/paulschick/eodhd"
)

func main() {
	client, err := eodhd.NewClient(os.Getenv("EODHD_API_TOKEN"))
	if err != nil {
		log.Fatal(err)
	}

	from := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	bars, resp, err := client.OhlcvService.GetOhlcv(
		context.Background(),
		"AAPL",
		eodhd.GetPtrString("US"),
		eodhd.GetFormatJson(),
		&from,
		nil,
	)
	if err != nil {
		log.Fatal(err)
	}

	fmt.Printf("Fetched %d bars (rate limit remaining: %d/%d)\n",
		len(bars), resp.RateLimitRemaining, resp.RateLimit)
}
```

## Supported Endpoints

| Service | Method | Description |
|---------|--------|-------------|
| `client.OhlcvService` | `GetOhlcv(ctx, symbol, countryCode, format, from, to)` | Historical end-of-day OHLCV bars for a single ticker |
| `client.SplitService` | `GetSplits(ctx, symbol, countryCode, format, from, to)` | Historical stock splits for a single ticker |
| `client.DividendService` | `GetDividends(ctx, symbol, countryCode, format, from, to)` | Historical dividends for a single ticker (defaults to JSON for full details) |
| `client.BulkEodService` | `GetBulkEod(ctx, exchange, format)` | Bulk end-of-day prices for an entire exchange |
| `client.TickerService` | `GetTickers(ctx, exchangeCode, format)` | List of all tickers traded on an exchange |
| `client.ExchangesService` | `GetExchanges(ctx)` | List of all supported financial exchanges |
| `client.SearchService` | `Search(ctx, query, options)` | Find active instruments by ticker, company name, or ISIN |

More runnable examples are available in [`cmd/examples/`](cmd/examples/).

## Configuration Options

### Response Formats

Most endpoints that accept a `*eodhd.RequestFormat` argument default to CSV when it is `nil`. Dividend history defaults to JSON; CSV includes only the ex-dividend date and split-adjusted amount.

- `eodhd.GetFormatCsv()` — CSV format
- `eodhd.GetFormatJson()` — JSON format

### Base URL

`SetBaseURL` points requests at another origin, such as an `httptest.Server`, a proxy or a mirror of the API instead of the default `https://eodhd.com/api/`. A trailing slash is added when missing. `NewClient` returns an error for an empty URL, one without a scheme and host, or one that includes a query, fragment, or credentials.

```go
srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
	_, _ = w.Write([]byte(`[{"Name":"US","Code":"US"}]`))
}))
defer srv.Close()

client, err := eodhd.NewClient(apiToken, eodhd.SetBaseURL(srv.URL+"/api"))
```

### Rate Limiting

Every `*eodhd.Response` carries the values of EODHD's rate-limit headers: `RateLimit` (from `X-RateLimit-Limit`, per minute) and `RateLimitRemaining` (from `X-RateLimit-Remaining`).

The client builds a token-bucket limiter from the first response that carries `X-RateLimit-Limit`, and waits on it before every later request. Retries count as requests too: each retry of a 429 or 5xx response waits on the limiter as well as on the retry backoff. The first request is not throttled, because the limit is only known from its response. `SetPercentOfRateLimit(p)` sets the fraction of the limit the limiter is configured with and sets its burst to `1 - p`. The defaults are `DefaultRateLimitPercent` (0.75) and `DefaultBurstPercent` (0.25). `NewClient` returns an error if `p` is outside `[0, 1]`. With `p = 0` the client does not throttle.

```go
client, err := eodhd.NewClient(
	apiToken,
	eodhd.SetPercentOfRateLimit(0.85), // limiter at 85% of the limit, burst 15%
)
```

The client retries `429` and `5xx` responses up to five times. It honors a valid `Retry-After` header on `429` and `503` responses, up to 60 seconds per retry. Otherwise, the default wait is a random 250 ms to 1 s multiplied by the retry number, starting at 1.

### Timeouts

Each HTTP attempt, including reading the response body, is limited to `DefaultTimeout` (60 seconds). `SetTimeout(d)` changes the limit, and `SetTimeout(0)` removes it. `NewClient` returns an error for a negative value. A request that times out returns an error and is not retried.

```go
client, err := eodhd.NewClient(apiToken, eodhd.SetTimeout(2*time.Minute))
```

### Cancellation

Every service method takes a `context.Context` as its first argument. Cancelling it, or reaching its deadline, ends the wait on the rate limiter, the request in flight and any pending retry. The returned error then matches the context's error with `errors.Is`. A limiter wait that would run past the deadline returns at once with an error that matches `context.DeadlineExceeded`.

```go
ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
defer cancel()

exchanges, _, err := client.ExchangesService.GetExchanges(ctx)
if errors.Is(err, context.DeadlineExceeded) {
	// the call took longer than 10 seconds
}
```

### API Errors

Use `errors.As` with `*eodhd.APIError` to inspect the HTTP status of an
API error without matching error strings.
For an API error the client also returns a response with the original HTTP
headers, including rate-limit values when the server sends them. A transport
error, such as a connection failure, may have no response.

```go
exchanges, resp, err := client.ExchangesService.GetExchanges(ctx)
if err != nil {
	var apiErr *eodhd.APIError
	if errors.As(err, &apiErr) && resp != nil {
		log.Printf("EODHD returned HTTP %d (rate limit remaining: %d)",
			apiErr.StatusCode, resp.RateLimitRemaining)
	}
	return err
}
log.Printf("Fetched %d exchanges", len(exchanges))
```

### API Token

EODHD accepts the token only as the `api_token` query parameter, so every request URL carries it over HTTPS. The client masks it as `api_token=REDACTED` everywhere it hands a URL back to you: in errors that include the request URL, such as connection failures, and in `resp.Request.URL`. If you build requests yourself with `NewGetRequest` or `Do`, or log URLs in your own transport, redact the token there too.

## Status and roadmap

The client covers seven endpoints today: historical OHLCV, stock splits, dividends, bulk end-of-day prices, tickers, exchanges, and ticker search.

These endpoints are next:

- Fundamentals ([#77](https://github.com/paulschick/eodhd/issues/77))
- Intraday prices ([#75](https://github.com/paulschick/eodhd/issues/75))
- Real-time prices ([#76](https://github.com/paulschick/eodhd/issues/76))

If you need one of them, or one that is not listed, [open an issue](https://github.com/paulschick/eodhd/issues).

## Contributing

Contributions from people and AI agents are welcome. A human maintainer reviews every change before it is merged. See [CONTRIBUTING.md](CONTRIBUTING.md) for the guidelines and the definition of done.

## API Documentation

For full endpoint specifications, exchange codes, and API token details, see the [EODHD Financial APIs Documentation](https://eodhd.com/financial-apis/).

## License

This project is licensed under the MIT License — see the [LICENSE](LICENSE) file for details.

---

If eodhd saves you time, a star helps other Go developers find it.
