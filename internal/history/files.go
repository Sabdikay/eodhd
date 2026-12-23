// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"crypto/rand"
	"fmt"
	"io/fs"
	"os"
	"path"
)

// Names inside a dataset directory. os.Root takes slashes on every system.
const (
	tickersFile   = "tickers.txt"
	manifestFile  = "manifest.json"
	gitignoreFile = ".gitignore"
	csvDir        = "csv"
	csvSuffix     = ".csv"
)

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

// holdsOnlyTickerList reports whether root holds nothing except, at most, a
// ticker list. A nil root is a directory that does not exist yet.
func holdsOnlyTickerList(root *os.Root) (bool, error) {
	if root == nil {
		return true, nil
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Name() != tickersFile {
			return false, nil
		}
	}
	return true, nil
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
