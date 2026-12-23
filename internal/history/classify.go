// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/paulschick/eodhd"
)

type result struct {
	status TickerStatus
	bars   []*eodhd.Ohlcv
	stop   StopReason
}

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

func (r *run) checkBars(bars []*eodhd.Ohlcv) result {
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

func (s TickerStatus) isFailure() bool {
	return s != "" && s != StatusOK && s != StatusNotAttempted
}

func (s TickerStatus) upstreamFault() bool {
	return s == StatusRateLimited || s == StatusUpstreamError || s == StatusNetwork
}
