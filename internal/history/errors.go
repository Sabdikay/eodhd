// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import "fmt"

// InputError means the run did not start because of its dates or tickers. The
// caller has to change them. Nothing was written.
type InputError struct {
	message string
}

// Error implements the error interface.
func (e *InputError) Error() string { return e.message }

// StartError means the input was valid but the run could not start, such as
// with an unreadable manifest. Nothing was written.
type StartError struct {
	message string
}

// Error implements the error interface.
func (e *StartError) Error() string { return e.message }

func inputErrorf(format string, args ...any) error {
	return &InputError{message: fmt.Sprintf(format, args...)}
}

func startErrorf(format string, args ...any) error {
	return &StartError{message: fmt.Sprintf(format, args...)}
}
