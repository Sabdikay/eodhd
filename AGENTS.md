# AGENTS.md

This repository welcomes contributions from AI agents.

## Project Overview

This is a Go API wrapper for the EODHD (End of Day Historical Data) financial API. The codebase provides HTTP client functionality with rate limiting, retry logic, and support for JSON/CSV response formats.

## Repository Structure

- `eodhd.go` — Core HTTP client implementation with rate limiting
- `eodhd_options.go` — Client configuration options
- `bulk_eod.go` — Bulk end-of-day data endpoint
- `ohlcv.go` — OHLCV historical data endpoint
- `tickers.go` — Ticker listing endpoint
- `exchanges.go` — Exchange listing endpoint
- `params.go` — Params interface
- `util.go` — Utility helpers
- `cmd/eodhd/` — The `eodhd` command: flags, output and exit codes
- `internal/history/` — Downloads and dataset files behind `eodhd history`
- `skills/eodhd-history/` — Agent skill for users of the command; update it when the command changes
- `cmd/examples/` — Usage examples
- `*_test.go` — Tests alongside the corresponding package code
- `CONTRIBUTING.md` — Contribution and AI disclosure guidance
- `.github/` — GitHub configuration and repository guidance
- `GLOSSARY.md` — Terms used for the contribution process
- `.claude/skills/review-pr/` — The maintainer review that pull requests get

## Running Tests

```bash
go test ./...
```

## Definition of done

- `gofmt -l .` prints nothing.
- `go vet ./...` and `go test ./...` pass.
- Keep the pull request to one focused change and link the issue with a GitHub closing keyword (for example, `Closes #N`, `Fixes #N`, or `Resolves #N`).
- For new behavior or a bug fix, add a test that fails against the old code.
- Do not open dependency-update or translation pull requests.
- Disclose in the pull request description if an AI agent wrote the change.

The maintainer reviews pull requests against this list.

## Code Style

- Follow standard Go conventions (`gofmt`, `go vet`)
- Use GoDoc comments on all exported types and functions
- Keep functions focused and small

## Git Commits (Maintainer Commits Only)

The commit message format rules below apply only to the maintainer's own commits; contributor commits may include a body and trailers.

- One-line commit messages only (no body, no additional comments)
- No attribution lines (no Co-Authored-By, no Signed-off-by)
- Use a lowercase imperative subject on one line, such as `fix validation bug`. Do not add trailers.

## Where to Find Work

See the [open issues labelled good first issue](https://github.com/paulschick/eodhd/labels/good%20first%20issue) for scoped contributions. Check for an existing pull request before starting.
