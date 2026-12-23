// Copyright (c) Paul Schick
// SPDX-License-Identifier: MIT

package history

import (
	"fmt"
	"time"
)

// Date is a calendar day. Its text form is YYYY-MM-DD, or empty for the zero
// Date. Two Dates for the same day are equal with ==.
type Date struct {
	midnight time.Time // UTC
}

// ParseDate reads a day in the form YYYY-MM-DD.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return Date{}, fmt.Errorf("%q is not a date; use YYYY-MM-DD", s)
	}
	return dateOf(t), nil
}

// dateOf returns the day that t falls on in its own time zone.
func dateOf(t time.Time) Date {
	year, month, day := t.Date()
	return Date{midnight: time.Date(year, month, day, 0, 0, 0, 0, time.UTC)}
}

// IsZero reports whether d is unset.
func (d Date) IsZero() bool { return d.midnight.IsZero() }

// String returns d as YYYY-MM-DD, or an empty string for the zero Date.
func (d Date) String() string {
	if d.IsZero() {
		return ""
	}
	return d.midnight.Format(time.DateOnly)
}

// MarshalText implements encoding.TextMarshaler.
func (d Date) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Date) UnmarshalText(text []byte) error {
	if len(text) == 0 {
		*d = Date{}
		return nil
	}
	parsed, err := ParseDate(string(text))
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

func (d Date) after(other Date) bool { return d.midnight.After(other.midnight) }

func (d Date) addDays(days int) Date { return Date{midnight: d.midnight.AddDate(0, 0, days)} }
