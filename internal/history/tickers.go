// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// tickerPattern decides which tickers may become part of a file name.
var tickerPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9&_-]{0,31}\.[A-Z0-9]{1,12}$`)

const (
	byteOrderMark = "\uFEFF"
	// maxBadTickers is how many bad lines one error message names.
	maxBadTickers = 5
	// maxQuotedRunes keeps a bad line short, because the list can be any file.
	maxQuotedRunes = 60
)

// tickerList is the content of a ticker list file after the caller's own
// tickers were added to it.
type tickerList struct {
	tickers []string // normalized, without duplicates, in file order
	content []byte   // what the file has to hold
	changed bool     // content differs from the file
}

// newTickerList reads content, the current ticker list file, and appends the
// tickers in extra that it does not list yet. Existing bytes are never changed.
func newTickerList(content []byte, extra []string) (tickerList, error) {
	if isUTF16(content) {
		return tickerList{}, inputErrorf("%s is saved as UTF-16; save it as UTF-8, such as with Set-Content -Encoding utf8 in PowerShell", tickersFile)
	}
	list := tickerList{content: content}
	seen := map[string]bool{}
	var bad []string

	number := 0
	for line := range strings.Lines(strings.TrimPrefix(string(content), byteOrderMark)) {
		number++
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		ticker := strings.ToUpper(line)
		if !validTicker(ticker) {
			bad = append(bad, fmt.Sprintf("%s line %d: %s", tickersFile, number, quote(line)))
			continue
		}
		if !seen[ticker] {
			seen[ticker] = true
			list.tickers = append(list.tickers, ticker)
		}
	}

	for _, arg := range extra {
		ticker := strings.ToUpper(strings.TrimSpace(arg))
		if !validTicker(ticker) {
			bad = append(bad, "argument "+quote(arg))
			continue
		}
		if !seen[ticker] {
			seen[ticker] = true
			list.tickers = append(list.tickers, ticker)
			list.appendLine(ticker)
		}
	}

	if len(bad) > 0 {
		return tickerList{}, badTickersError(bad)
	}
	if len(list.tickers) == 0 {
		return tickerList{}, inputErrorf("no tickers: add lines like AAPL.US to %s, or pass tickers as arguments", tickersFile)
	}
	return list, nil
}

// isUTF16 reports whether content starts with a UTF-16 byte order mark.
// Windows PowerShell 5.1 writes one when a user redirects text to a file.
func isUTF16(content []byte) bool {
	return bytes.HasPrefix(content, []byte{0xFF, 0xFE}) || bytes.HasPrefix(content, []byte{0xFE, 0xFF})
}

func (l *tickerList) appendLine(ticker string) {
	content := slices.Clip(l.content)
	if len(content) > 0 && !bytes.HasSuffix(content, []byte("\n")) {
		content = append(content, '\n')
	}
	l.content = append(content, ticker+"\n"...)
	l.changed = true
}

// validTicker also refuses the codes that are device names on Windows, such as
// CON.US, because a file with that name would not be a file.
func validTicker(ticker string) bool {
	return tickerPattern.MatchString(ticker) && filepath.IsLocal(csvName(ticker))
}

func badTickersError(bad []string) error {
	named := bad[:min(len(bad), maxBadTickers)]
	message := "these are not tickers of the form CODE.EXCHANGE, such as AAPL.US:\n  " + strings.Join(named, "\n  ")
	if more := len(bad) - len(named); more > 0 {
		message += fmt.Sprintf("\n  and %d more", more)
	}
	return &InputError{message: message}
}

func quote(s string) string {
	if runes := []rune(s); len(runes) > maxQuotedRunes {
		s = string(runes[:maxQuotedRunes]) + "..."
	}
	return fmt.Sprintf("%q", s)
}
