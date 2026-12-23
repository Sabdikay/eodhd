// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/paulschick/eodhd"
	"github.com/paulschick/eodhd/internal/history"
)

const (
	tokenVariable = "EODHD_API_TOKEN"
	// requestTimeout covers one attempt, including reading the reply.
	requestTimeout = 30 * time.Second
)

// apiBaseURL replaces the library's default API address when it is not empty.
// Only tests and test builds set it. Users cannot, because the token goes to
// whatever host it names.
var apiBaseURL string

const historyUsage = `usage: eodhd history -dir DIR [-from DATE] [-to DATE] [TICKER ...]

Downloads the daily prices of every ticker in DIR/tickers.txt to DIR/csv, one
file and one API call per ticker, and prints a JSON summary. To resume, or to
retry the tickers that failed, run the same command again. The API token comes
from ` + tokenVariable + `.

  TICKER
	CODE.EXCHANGE, such as AAPL.US; added to DIR/tickers.txt if not listed there
`

// runHistory downloads a dataset and prints its summary to stdout.
func runHistory(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	req, err := parseHistoryArgs(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "eodhd: %v\n", err)
		return exitUsage
	}
	client, err := newClient(os.Getenv(tokenVariable))
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "eodhd: cannot create the API client")
		return exitNotStarted
	}
	summary, err := history.New(client, stderr).Run(ctx, req)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "eodhd: %v\n", err)
		return errorExitCode(err)
	}
	output, err := summary.JSON()
	if err == nil {
		_, err = stdout.Write(output)
	}
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "eodhd: cannot print the summary: %v\n", err)
		return exitStopped
	}
	return summaryExitCode(summary)
}

// parseHistoryArgs reads the flags and tickers. It writes the usage to stderr
// when the caller asked for it or gave a wrong flag.
func parseHistoryArgs(args []string, stderr io.Writer) (history.Request, error) {
	var req history.Request
	var from, to string
	flags := flag.NewFlagSet("history", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the caller prints the error
	flags.StringVar(&req.Dir, "dir", "", "the dataset `DIR`; created if missing (required)")
	flags.StringVar(&from, "from", "", "the first `DATE`, as YYYY-MM-DD; required for a new dataset")
	flags.StringVar(&to, "to", "", "the last `DATE`; the default and latest value for a new dataset is yesterday, UTC")
	err := flags.Parse(args)
	if err != nil {
		_, _ = io.WriteString(stderr, historyUsage)
		flags.SetOutput(stderr)
		flags.PrintDefaults()
		return req, err
	}
	flags.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "from":
			req.From = &from
		case "to":
			req.To = &to
		}
	})
	if req.Dir == "" {
		return req, errors.New("-dir is required")
	}
	req.Tickers = flags.Args()
	for _, arg := range req.Tickers {
		// The flag package stops at the first ticker, so a later flag would
		// otherwise count as a ticker.
		if strings.HasPrefix(arg, "-") {
			return req, fmt.Errorf("%q: flags must come before the first ticker", arg)
		}
	}
	return req, nil
}

// newClient returns nil if there is no token, because a complete dataset needs none.
func newClient(token string) (*eodhd.Client, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil
	}
	options := []eodhd.ClientOption{eodhd.SetTimeout(requestTimeout)}
	if apiBaseURL != "" {
		options = append(options, eodhd.SetBaseURL(apiBaseURL))
	}
	return eodhd.NewClient(token, options...)
}

func summaryExitCode(summary *history.Summary) int {
	switch summary.Status {
	case history.DatasetComplete:
		return exitOK
	case history.DatasetPartial:
		return exitPartial
	default:
		return exitStopped
	}
}

func errorExitCode(err error) int {
	if _, ok := errors.AsType[*history.InputError](err); ok {
		return exitUsage
	}
	if _, ok := errors.AsType[*history.StartError](err); ok {
		return exitNotStarted
	}
	return exitStopped
}
