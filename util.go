package eodhd

import (
	"fmt"
	"net/url"
	"time"
)

// GetPtrString returns a pointer to the given string value.
func GetPtrString(v string) *string {
	return &v
}

// GetPtrTime returns a pointer to the given time.Time value.
func GetPtrTime(v time.Time) *time.Time {
	return &v
}

// escapePathSegment escapes a caller-supplied value so that it stays a single
// URL path segment. A "/" becomes %2F and a "%" becomes %25, so the value can
// neither add segments nor be read as an escape sequence. The values "." and
// ".." are rejected, because path cleaning would remove them and the request
// would go to a different endpoint.
func escapePathSegment(v string) (string, error) {
	if v == "." || v == ".." {
		return "", fmt.Errorf("eodhd: path segment %q is not allowed", v)
	}
	return url.PathEscape(v), nil
}
