// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
)

// Names inside a dataset directory. os.Root takes slashes on every system.
const (
	tickersFile   = "tickers.txt"
	manifestFile  = "manifest.json"
	gitignoreFile = ".gitignore"
	csvDir        = "csv"
	csvSuffix     = ".csv"
)

// gitignoreContent makes Git ignore the whole dataset.
const gitignoreContent = "*\n"

// tempFileMaxAge is the age from which a temporary file cannot belong to a run
// that is still writing it.
const tempFileMaxAge = time.Hour

// tempFilePattern matches the names that writeFile makes, and captures the
// final name.
var tempFilePattern = regexp.MustCompile(`^\.(.+)\.[A-Za-z0-9]+\.tmp$`)

// csvName returns the file name for a ticker's prices, without its directory.
func csvName(ticker string) string { return ticker + csvSuffix }

func csvPath(ticker string) string { return path.Join(csvDir, csvName(ticker)) }

// readFile reads a file in root. A nil root is a directory that does not exist yet.
func readFile(root *os.Root, name string) ([]byte, error) {
	if root == nil {
		return nil, fs.ErrNotExist
	}
	return root.ReadFile(name)
}

// isOwnDir reports whether root, a directory without a manifest, holds nothing
// of the user's except, at most, a ticker list. It may also hold what a run
// left behind that was killed before it could save a manifest. A nil root is a
// directory that does not exist yet.
func isOwnDir(root *os.Root) (bool, error) {
	if root == nil {
		return true, nil
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		switch name := entry.Name(); {
		case name == tickersFile, isTempFile(".", entry):
		case name == gitignoreFile:
			if content, err := root.ReadFile(name); err != nil || string(content) != gitignoreContent {
				return false, nil
			}
		default:
			return false, nil
		}
	}
	return true, nil
}

// isTempFile reports whether writeFile could have made the entry of dir, which
// is "." or csvDir. The user may have files with similar names.
func isTempFile(dir string, entry fs.DirEntry) bool {
	match := tempFilePattern.FindStringSubmatch(entry.Name())
	if match == nil || !entry.Type().IsRegular() {
		return false
	}
	final := match[1]
	if dir == csvDir {
		ticker, isCSV := strings.CutSuffix(final, csvSuffix)
		return isCSV && validTicker(ticker)
	}
	return final == tickersFile || final == manifestFile || final == gitignoreFile
}

// removeOldTempFiles deletes the temporary files of runs that were killed.
// Failures do not matter: the files take up space but do no harm, and the next
// run tries again.
func removeOldTempFiles(root *os.Root, now time.Time) {
	for _, dir := range []string{".", csvDir} {
		entries, _ := fs.ReadDir(root.FS(), dir)
		for _, entry := range entries {
			if !isTempFile(dir, entry) {
				continue
			}
			name := path.Join(dir, entry.Name())
			info, err := root.Lstat(name)
			if err == nil && now.Sub(info.ModTime()) > tempFileMaxAge {
				_ = root.Remove(name)
			}
		}
	}
}

// writeFile replaces a file in root in one step, so that a crash leaves either
// the old content or the new content and never a part of it.
func writeFile(root *os.Root, name string, content []byte) error {
	dir, base := path.Split(name)
	temp := dir + "." + base + "." + rand.Text() + ".tmp"
	err := writeNewFile(root, temp, content)
	if err == nil {
		err = root.Rename(temp, name)
	}
	if err != nil {
		_ = root.Remove(temp)
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

// writeNewFile creates a file and returns once its content is on the disk.
func writeNewFile(root *os.Root, name string, content []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = file.Write(content)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
