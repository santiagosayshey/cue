package database

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"time"
)

// TimestampLayout is the fixed-width UTC millisecond timestamp format stored in SQLite.
const TimestampLayout = "2006-01-02T15:04:05.000Z"

// ErrInvalidTimestamp indicates a timestamp value does not match TimestampLayout.
var ErrInvalidTimestamp = errors.New("invalid utc timestamp")

// Timestamp wraps time.Time as a fixed-width UTC millisecond TEXT column for SQLite.
type Timestamp struct {
	Time time.Time
}

// NewTimestamp normalizes t to UTC truncated to millisecond precision.
func NewTimestamp(t time.Time) Timestamp {
	return Timestamp{Time: t.UTC().Truncate(time.Millisecond)}
}

// NowTimestamp returns the current UTC time truncated to millisecond precision.
func NowTimestamp() Timestamp {
	return NewTimestamp(time.Now())
}

// ParseTimestamp strictly parses a TimestampLayout UTC string.
func ParseTimestamp(raw string) (Timestamp, error) {
	if len(raw) != len(TimestampLayout) {
		return Timestamp{}, fmt.Errorf("%w: %q", ErrInvalidTimestamp, raw)
	}
	parsed, err := time.Parse(TimestampLayout, raw)
	if err != nil {
		return Timestamp{}, fmt.Errorf("%w: %q: %w", ErrInvalidTimestamp, raw, err)
	}
	utc := parsed.UTC()
	if utc.Format(TimestampLayout) != raw {
		return Timestamp{}, fmt.Errorf("%w: %q", ErrInvalidTimestamp, raw)
	}
	return Timestamp{Time: utc}, nil
}

// IsZero reports whether the underlying time is zero.
func (t Timestamp) IsZero() bool {
	return t.Time.IsZero()
}

// String formats the timestamp in fixed-width UTC millisecond form.
func (t Timestamp) String() string {
	if t.Time.IsZero() {
		return ""
	}
	return t.Time.UTC().Truncate(time.Millisecond).Format(TimestampLayout)
}

// Value implements driver.Valuer for SQLite TEXT storage.
func (t Timestamp) Value() (driver.Value, error) {
	if t.Time.IsZero() {
		return nil, fmt.Errorf("%w: zero timestamp", ErrInvalidTimestamp)
	}
	return t.String(), nil
}

// Scan implements sql.Scanner for SQLite TEXT columns.
func (t *Timestamp) Scan(src any) error {
	var raw string
	switch v := src.(type) {
	case string:
		raw = v
	case []byte:
		raw = string(v)
	default:
		return fmt.Errorf("%w: unsupported scan type %T", ErrInvalidTimestamp, src)
	}

	parsed, err := ParseTimestamp(raw)
	if err != nil {
		return err
	}
	*t = parsed
	return nil
}
