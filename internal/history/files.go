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

const (
	tickersFile   = "tickers.txt"
	manifestFile  = "manifest.json"
	gitignoreFile = ".gitignore"
	csvDir        = "csv"
	csvSuffix     = ".csv"
)

const gitignoreContent = "*\n"

const tempFileMaxAge = time.Hour

func newTempFileName(final string) string { return "." + final + "." + rand.Text() + ".tmp" }

var tempFilePattern = regexp.MustCompile(`^\.(.+)\.[A-Za-z0-9]+\.tmp$`)

func csvName(ticker string) string { return ticker + csvSuffix }

func csvPath(ticker string) string { return path.Join(csvDir, csvName(ticker)) }

func readFile(root *os.Root, name string) ([]byte, error) {
	if root == nil {
		return nil, fs.ErrNotExist
	}
	return root.ReadFile(name)
}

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

func replaceFile(root *os.Root, name string, content []byte) error {
	dir, base := path.Split(name)
	temp := dir + newTempFileName(base)
	err := createSyncedFile(root, temp, content)
	if err == nil {
		err = root.Rename(temp, name)
	}
	if err != nil {
		_ = root.Remove(temp)
		return fmt.Errorf("write %s: %w", name, err)
	}
	return nil
}

func createSyncedFile(root *os.Root, name string, content []byte) error {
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
