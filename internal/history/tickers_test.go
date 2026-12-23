// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRun_ReadsAndExtendsTheTickerList(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		file      string
		extra     []string
		requested []string
		after     string
	}{
		{name: "blank lines, comments and case", file: "# my list\n\n  aapl.us \n\t# BAD\nMsft.Us\n",
			requested: []string{"AAPL.US", "MSFT.US"}, after: "# my list\n\n  aapl.us \n\t# BAD\nMsft.Us\n"},
		{name: "duplicates", file: "AAPL.US\naapl.us\nMSFT.US\nAAPL.US\n",
			requested: []string{"AAPL.US", "MSFT.US"}, after: "AAPL.US\naapl.us\nMSFT.US\nAAPL.US\n"},
		{name: "listed arguments are not added again", file: "aapl.us\n", extra: []string{"AAPL.US", " msft.us ", "MSFT.US"},
			requested: []string{"AAPL.US", "MSFT.US"}, after: "aapl.us\nMSFT.US\n"},
		{name: "a comment does not list a ticker", file: "#MSFT.US\nAAPL.US\n", extra: []string{"MSFT.US"},
			requested: []string{"AAPL.US", "MSFT.US"}, after: "#MSFT.US\nAAPL.US\nMSFT.US\n"},
		{name: "no newline at the end", file: "AAPL.US", extra: []string{"MSFT.US", "TSLA.US"},
			requested: []string{"AAPL.US", "MSFT.US", "TSLA.US"}, after: "AAPL.US\nMSFT.US\nTSLA.US\n"},
		{name: "a comment without a newline at the end", file: "AAPL.US\n# end", extra: []string{"MSFT.US"},
			requested: []string{"AAPL.US", "MSFT.US"}, after: "AAPL.US\n# end\nMSFT.US\n"},
		{name: "CRLF line endings", file: "# list\r\nAAPL.US\r\nBRK-B.US", extra: []string{"MSFT.US"},
			requested: []string{"AAPL.US", "BRK-B.US", "MSFT.US"}, after: "# list\r\nAAPL.US\r\nBRK-B.US\nMSFT.US\n"},
		{name: "byte order mark", file: "\xEF\xBB\xBFAAPL.US\r\n", extra: []string{"AAPL.US", "MSFT.US"},
			requested: []string{"AAPL.US", "MSFT.US"}, after: "\xEF\xBB\xBFAAPL.US\r\nMSFT.US\n"},
		{name: "byte order mark before a comment", file: "\xEF\xBB\xBF# list\nAAPL.US\n",
			requested: []string{"AAPL.US"}, after: "\xEF\xBB\xBF# list\nAAPL.US\n"},
		{name: "the longest ticker", file: "A" + strings.Repeat("9", 31) + ".EXCHANGE1234\n",
			requested: []string{"A" + strings.Repeat("9", 31) + ".EXCHANGE1234"}, after: "A" + strings.Repeat("9", 31) + ".EXCHANGE1234\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := newFakeAPI(t)
			d, _ := newDownloader(t, api, testNow)
			dir := t.TempDir()
			writeText(t, tc.file, dir, "tickers.txt")

			mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: tc.extra})

			if got := api.requested(); !slices.Equal(got, tc.requested) {
				t.Errorf("requested %v, want %v", got, tc.requested)
			}
			if got := readText(t, dir, "tickers.txt"); got != tc.after {
				t.Errorf("tickers.txt = %q, want %q", got, tc.after)
			}
		})
	}
}

// refusedTickers runs with the given ticker list and returns the error message.
func refusedTickers(t *testing.T, file string, extra ...string) string {
	t.Helper()
	api := newFakeAPI(t)
	d, _ := newDownloader(t, api, testNow)
	dir := t.TempDir()
	writeText(t, file, dir, "tickers.txt")

	_, err := d.Run(t.Context(), Request{Dir: dir, From: ptr("2020-01-01"), Tickers: extra})

	var input *InputError
	if !errors.As(err, &input) {
		t.Fatalf("Run error = %v, want an *InputError", err)
	}
	if got := api.requested(); len(got) > 0 {
		t.Errorf("requested %v before the list was valid", got)
	}
	return input.Error()
}

func TestRun_RejectsWhatIsNotATicker(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{
		"AAPL", ".US", "AAPL.", "BRK.B.US", "-A.US", "_A.US", "A A.US", "AAPL.US # note", "A/B.US", `A\B.US`, "..", "Ä.US",
		"A" + strings.Repeat("9", 32) + ".US", "AAPL.EXCHANGE12345", "AAPL.U-S",
	} {
		if message := refusedTickers(t, "MSFT.US\n"+bad+"\n"); !strings.Contains(message, fmt.Sprintf("line 2: %q", bad)) {
			t.Errorf("message for %q = %q", bad, message)
		}
	}
	if message := refusedTickers(t, "MSFT.US\n", ""); !strings.Contains(message, `argument ""`) {
		t.Errorf("message for an empty argument = %q", message)
	}
}

func TestRun_NamesUpToFiveBadLines(t *testing.T) {
	t.Parallel()
	message := refusedTickers(t, "bad1\nbad2\nAAPL.US\nbad3\n", "bad4", "bad5", "bad6", "bad7")

	for _, want := range []string{`line 1: "bad1"`, `line 2: "bad2"`, `line 4: "bad3"`, `argument "bad4"`, `argument "bad5"`, "2 more"} {
		if !strings.Contains(message, want) {
			t.Errorf("message = %q, want it to contain %q", message, want)
		}
	}
	if strings.Contains(message, "bad6") {
		t.Errorf("message = %q, want at most five bad lines", message)
	}

	if message := refusedTickers(t, strings.Repeat("x", 100_000)); len(message) > 300 {
		t.Errorf("a long bad line gives a message of %d bytes", len(message))
	}
}

// Windows PowerShell 5.1 writes UTF-16 with ">", so users will have such lists.
func TestRun_SaysThatATickerListInUTF16HasToBeUTF8(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"little endian": "\xff\xfeA\x00.\x00U\x00S\x00",
		"big endian":    "\xfe\xff\x00A\x00.\x00U\x00S",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			message := refusedTickers(t, content, "MSFT.US")
			if !strings.Contains(message, "UTF-8") || strings.Contains(message, `\x`) {
				t.Errorf("message = %q, want it to ask for UTF-8 and quote no bytes", message)
			}
		})
	}
}

// Before Windows 11, a name such as CON.US.csv opens a device and not a file.
// Later versions, like every other system, treat it as an ordinary file.
func TestRun_RejectsDeviceNamesWhereTheyAreNotFiles(t *testing.T) {
	t.Parallel()
	for _, device := range []string{"CON.US", "NUL.US", "COM1.US"} {
		if !filepath.IsLocal(device + ".csv") {
			if message := refusedTickers(t, device); !strings.Contains(message, device) {
				t.Errorf("message = %q, want it to name %s", message, device)
			}
			continue
		}
		d, _ := newDownloader(t, newFakeAPI(t), testNow)
		dir := t.TempDir()
		mustRun(t, d, Request{Dir: dir, From: ptr("2020-01-01"), Tickers: []string{device}})
		readText(t, filepath.Join(dir, "csv", device+".csv"))
	}
}
