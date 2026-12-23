---
name: eodhd-history
description: Downloads years of daily (end-of-day) prices for one or many tickers to local CSV files with the `eodhd history` command. Use when the user wants historical daily prices of stocks, ETFs, indices, currencies or crypto on disk, such as for a backtest; wants to resume, retry or refresh such a download; or wants to analyze a dataset directory it made (tickers.txt, manifest.json, csv/). Not for intraday or live prices, or fundamentals.
---

# Download daily price history

`eodhd history` writes one CSV file per ticker and prints a JSON summary. The prices go to disk; you work with paths, counts and failures.

## Rules

- **Ask before you install.** Installing the command is the user's decision, by either route below.
- **Keep the token out of the chat.** Never print it or ask the user to paste it. The command reads it from `EODHD_API_TOKEN`. Check only whether it is set: `[ -n "$EODHD_API_TOKEN" ] && echo set`, or in PowerShell `[bool]$env:EODHD_API_TOKEN`. If it is not, ask the user to set it themselves, outside the chat, where your shell will see it. They may have to restart you afterwards.
- **State the cost before you download**: one API call for each ticker the dataset does not hold yet. A rerun also spends one call on each ticker that failed.
- **Name every failed ticker to the user**, with the reason. That includes any you remove from the list.
- **Work on the files with code.** Read the JSON summary. Load the CSVs and `manifest.json` in a script and print only results, because they are far too large for your context.

## Steps

1. Run `eodhd version`. If the command is missing, ask the user, then see [Install](#install).
2. Choose a dataset directory, `DIR`, and write the tickers to `DIR/tickers.txt`, one `CODE.EXCHANGE` per line, such as `AAPL.US` or `BRK-B.US`. For a few tickers, put them at the end of the command instead, after the flags.
3. Tell the user the number of API calls.
4. Run it. `-from` is required for a new dataset. `-to` defaults to yesterday (UTC), which is also the latest day allowed.

   ```bash
   mkdir -p ./data
   eodhd history -dir ./data/sp500 -from 2016-01-01 > ./data/sp500.json 2> ./data/sp500.log
   ```

   Tickers download one at a time. For more than about 100, use a background task or a long timeout. The log gets a progress line at most every 10 seconds. Keep both output files outside `DIR`, or a new dataset gets no `.gitignore`.
5. Act on the exit code, then on `failures` and `next` in the summary. You are done when the exit code is 0, or when the user knows which tickers are missing and why.

**To resume, run the same command again**, whatever ended the last run: a timeout, a kill or an exit code. It skips the tickers it already has, and tries the ones that failed last. Run one command per `DIR` at a time.

## Exit codes

The summary is on stdout for 0, 1 and 3. For 2 and 4, read the message on stderr.

| Code | Meaning | What to do |
|---|---|---|
| 0 | `complete`: every listed ticker is on disk | Use the data |
| 1 | `stopped` early | Act on `stop_reason`, then run the same command again |
| 2 | Wrong flags, dates or tickers, or no tickers | Fix what the message names. To continue a dataset, omit `-from` and `-to`; for other dates, use a new directory |
| 3 | `partial`: the run finished and some tickers failed | Act on `failures` |
| 4 | Could not start: no token, or an unreadable manifest | Have the user set the token. For the manifest, use a new directory or ask the user |

| `stop_reason` | What to do before the next run |
|---|---|
| `bad_key` | The API refused the token. The user has to correct it |
| `quota_spent` | No API calls are left. Wait for the quota to reset, or the user raises it |
| `upstream_down` | 10 tickers in a row failed in the network or the API. Check the connection and wait a few minutes. If the same tickers fail every time, remove them from `tickers.txt` |
| `disk_error` | A file could not be written. Check free space and permissions, and on Windows whether a program has the file open |
| `cancelled` | The run was interrupted. Continue if the user still wants the data |

| `failures[].kind` | Meaning | What to do |
|---|---|---|
| `network`, `rate_limited`, `upstream_error` | Not the ticker's fault | Wait a few minutes, then run again |
| `bad_data` | The reply was unreadable, or had a wrong date or a zero price | Run again once; if it repeats, remove the ticker |
| `not_found` | Wrong code or exchange | Correct it in `tickers.txt`, or remove it |
| `empty` | No prices in this date range; often a renamed ticker | Look for the new name, or remove it |
| `not_entitled` | The user's API plan does not include it | Ask the user: change the plan, or remove it |

`not_attempted` counts tickers that a stopped run did not reach; the next run downloads them. A `manifest.json` with status `unfinished` belongs to a run that is still going or was killed.

Each `sample` names at most five tickers. If `count` is higher, get the rest with a script: the tickers in `tickers.txt` whose `status` in `manifest.json` is not `ok`.

## Use the data

Each file is `DIR/csv/<TICKER>.csv` with the columns `ticker,date,open,high,low,close,adjusted_close,volume`. `csv_glob` in the summary matches them all.

- `open`, `high`, `low` and `close` are raw. `adjusted_close` reflects splits and dividends, and `volume` reflects splits. Compute returns from `adjusted_close` alone. To adjust another price, multiply it by `adjusted_close / close` of the same row.
- If the list holds today's members of an index, warn the user about survivorship bias: companies that left the index are missing, so past results look better than they were.
- `starts_late` counts series that begin more than 10 days after `from`: new listings, or a free API plan, which returns only one year. `last_date.others` counts series that do not end on the most common last day, such as delisted tickers. Tell the user when either affects the analysis.
- Missing days inside a series are not detected.
- `unlisted_files` above 0 means that `csv_glob` also matches tickers that are no longer in `tickers.txt`. Filter them out.

**For newer prices, download again into a new directory.** Copy `tickers.txt` there and run the command with `-from`. Nothing is appended to a dataset, because a split or dividend changes the earlier `adjusted_close` values too. It costs one call per ticker again.

## Install

With Go:

```bash
go install github.com/paulschick/eodhd/cmd/eodhd@latest
```

This puts `eodhd` in `$(go env GOPATH)/bin`, or in `GOBIN` if that is set.

Without Go on macOS or Linux, download an archive and check it against `checksums.txt`. If you adapt the commands, keep the `&&` chain: it stops the install when the checksum is wrong, and `set -e` does not do that in every agent's shell.

```bash
(
  tmp=$(mktemp -d) && cd "$tmp" &&
  os=$(uname -s | tr '[:upper:]' '[:lower:]') &&
  arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/') &&
  file="eodhd_${os}_${arch}.tar.gz" &&
  url=https://github.com/paulschick/eodhd/releases/latest/download &&
  curl -fsSLO "$url/$file" &&
  curl -fsSLO "$url/checksums.txt" &&
  grep " $file\$" checksums.txt > wanted.txt &&
  if command -v shasum > /dev/null; then shasum -a 256 -c wanted.txt; else sha256sum -c wanted.txt; fi &&
  tar -xzf "$file" eodhd &&
  mkdir -p "$HOME/.local/bin" &&
  mv eodhd "$HOME/.local/bin/" &&
  "$HOME/.local/bin/eodhd" version
)
```

Without Go on Windows, in PowerShell:

```powershell
& {
  $ErrorActionPreference = 'Stop'
  $ProgressPreference = 'SilentlyContinue'
  $file = 'eodhd_windows_amd64.zip'
  $url = 'https://github.com/paulschick/eodhd/releases/latest/download'
  $tmp = Join-Path $env:TEMP "eodhd-$(Get-Random)"
  $dir = Join-Path $env:LOCALAPPDATA 'Programs\eodhd'
  New-Item -ItemType Directory -Force $tmp, $dir | Out-Null
  Invoke-WebRequest -UseBasicParsing "$url/$file" -OutFile "$tmp\$file"
  Invoke-WebRequest -UseBasicParsing "$url/checksums.txt" -OutFile "$tmp\checksums.txt"
  $wanted = ((Select-String -Path "$tmp\checksums.txt" -SimpleMatch $file).Line -split ' ')[0]
  $actual = (Get-FileHash -Algorithm SHA256 "$tmp\$file").Hash
  if ($actual -ne $wanted) { throw "checksum mismatch for $file" }
  Expand-Archive -Force "$tmp\$file" $dir
  & "$dir\eodhd.exe" version
}
```

The install worked when `version` prints a version. If the checksum does not match, stop and tell the user. If `eodhd` is then not found, its directory is not on `PATH`: call it by its full path, and offer to add the directory.
