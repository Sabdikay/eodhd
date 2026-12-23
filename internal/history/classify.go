// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/paulschick/eodhd"
)

// result is what the reply to one ticker's request means.
type result struct {
	status TickerStatus
	// bars is set for StatusOK. It is then not empty, and every bar has its
	// DateParsed set.
	bars []*eodhd.Ohlcv
	// stop is not empty if the run has to end, because it was cancelled or
	// because the reply rules out success for every other ticker too. The
	// status is then StatusNotAttempted.
	stop StopReason
}

// classify decides what a reply means. The client's error stays here: it can
// hold the reply, and a server may have put the token in there.
func (r *run) classify(bars []*eodhd.Ohlcv, err error) result {
	if err == nil {
		return r.checkBars(bars)
	}
	if apiErr, ok := errors.AsType[*eodhd.APIError](err); ok {
		return classifyStatusCode(apiErr.StatusCode)
	}
	_, badSyntax := errors.AsType[*json.SyntaxError](err)
	_, badType := errors.AsType[*json.UnmarshalTypeError](err)
	if badSyntax || badType {
		return result{status: StatusBadData}
	}
	return result{status: StatusNetwork}
}

func classifyStatusCode(code int) result {
	switch code {
	case http.StatusUnauthorized:
		return result{status: StatusNotAttempted, stop: StopBadKey}
	case http.StatusPaymentRequired:
		return result{status: StatusNotAttempted, stop: StopQuotaSpent}
	case http.StatusForbidden:
		return result{status: StatusNotEntitled}
	case http.StatusNotFound:
		return result{status: StatusNotFound}
	case http.StatusTooManyRequests:
		return result{status: StatusRateLimited}
	default:
		return result{status: StatusUpstreamError}
	}
}

// checkBars rejects all the bars if one of them is wrong. The client decodes a
// null row as a nil bar and a null price as 0, and reports no error for either.
func (r *run) checkBars(bars []*eodhd.Ohlcv) result {
	// On the free plan, the last row can hold a warning and nothing else.
	if n := len(bars); n > 0 && bars[n-1] != nil && *bars[n-1] == (eodhd.Ohlcv{}) {
		bars = bars[:n-1]
	}
	if len(bars) == 0 {
		return result{status: StatusEmpty}
	}
	var previous Date
	for _, bar := range bars {
		if bar == nil || bar.ParseDate() != nil || bar.Close == 0 || bar.AdjClose == 0 {
			return result{status: StatusBadData}
		}
		date := dateOf(*bar.DateParsed)
		if !date.after(previous) || r.manifest.From.after(date) || date.after(r.manifest.To) {
			return result{status: StatusBadData}
		}
		previous = date
	}
	return result{status: StatusOK, bars: bars}
}

// isFailure reports whether the status is a kind of failure. A ticker without a
// manifest entry has none.
func (s TickerStatus) isFailure() bool {
	return s != "" && s != StatusOK && s != StatusNotAttempted
}

// upstreamFault reports whether a failure may be the fault of the network or
// the API, and not of the ticker.
func (s TickerStatus) upstreamFault() bool {
	return s == StatusRateLimited || s == StatusUpstreamError || s == StatusNetwork
}
