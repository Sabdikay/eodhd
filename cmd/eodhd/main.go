// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

// Command eodhd downloads EODHD price history to local files.
//
// Usage:
//
//	eodhd history -dir DIR [-from DATE] [-to DATE] [TICKER ...]
//	eodhd version
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
)

const (
	exitOK         = 0
	exitStopped    = 1
	exitUsage      = 2
	exitPartial    = 3
	exitNotStarted = 4
)

const usage = `usage:
  eodhd history -dir DIR [-from DATE] [-to DATE] [TICKER ...]
  eodhd version
`

func main() {
	// net/http logs unexpected bytes from a server, and those can hold the
	// token. The command itself does not use this logger.
	log.SetOutput(io.Discard)
	// Windows has no SIGTERM. Go sends it there when the console closes.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	letSecondSignalKill(ctx, stop)
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func letSecondSignalKill(ctx context.Context, stopCatching context.CancelFunc) {
	context.AfterFunc(ctx, stopCatching)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = io.WriteString(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "history":
		return runHistory(ctx, args[1:], stdout, stderr)
	case "version":
		return runVersion(args[1:], stdout, stderr)
	case "help", "-h", "-help", "--help":
		_, _ = io.WriteString(stderr, usage)
		return exitOK
	default:
		_, _ = fmt.Fprintf(stderr, "eodhd: unknown command %q\n%s", args[0], usage)
		return exitUsage
	}
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		_, _ = fmt.Fprintln(stderr, "eodhd: version takes no arguments")
		return exitUsage
	}
	version := "(unknown)"
	if info, ok := debug.ReadBuildInfo(); ok {
		version = info.Main.Version
	}
	_, _ = fmt.Fprintln(stdout, version)
	return exitOK
}
