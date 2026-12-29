package metadata

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// FieldState represents the three states of a sparse metadata layer field.
type FieldState uint8

const (
	// FieldUnset indicates the layer makes no assertion and falls through to lower-priority layers.
	FieldUnset FieldState = iota
	// FieldSet indicates the layer supplies an explicit value overriding lower-priority layers.
	FieldSet
	// FieldClear indicates the layer explicitly blanks an optional field and stops fallthrough.
	FieldClear
)

// Field represents a 3-state sparse metadata field serialized with JSON Merge Patch semantics:
//   - FieldUnset: omitted when tagged with json:",omitzero"
//   - FieldSet: marshaled as the JSON value
//   - FieldClear: marshaled as JSON null
type Field[T any] struct {
	State FieldState
	Value T
}

// Set constructs a Field in the FieldSet state with value v.
func Set[T any](v T) Field[T] {
	return Field[T]{State: FieldSet, Value: v}
}

// Clear constructs a Field in the FieldClear state (JSON null).
func Clear[T any]() Field[T] {
	return Field[T]{State: FieldClear}
}

// Unset constructs a Field in the FieldUnset state (omitted in JSON).
func Unset[T any]() Field[T] {
	return Field[T]{State: FieldUnset}
}

// IsZero reports whether the field is unset, enabling json:",omitzero" omission
// while still serializing zero values (such as 0 or "") when State == FieldSet
// and null when State == FieldClear.
func (f Field[T]) IsZero() bool {
	return f.State == FieldUnset
}

// MarshalJSON encodes FieldClear as JSON null and FieldSet as the JSON value.
// For slice values in FieldSet state, a nil slice encodes as [] so it never
// round-trips ambiguously as FieldClear (null).
func (f Field[T]) MarshalJSON() ([]byte, error) {
	switch f.State {
	case FieldUnset, FieldClear:
		return []byte("null"), nil
	case FieldSet:
		if rv := reflect.ValueOf(f.Value); rv.Kind() == reflect.Slice && rv.IsNil() {
			return []byte("[]"), nil
		}
		return json.Marshal(f.Value)
	default:
		return nil, fmt.Errorf("unknown field state %d", f.State)
	}
}

// UnmarshalJSON decodes JSON null as FieldClear and any other JSON value as FieldSet.
// Omitted keys are never passed to UnmarshalJSON and remain FieldUnset.
func (f *Field[T]) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if bytes.Equal(trimmed, []byte("null")) {
		var zero T
		f.State = FieldClear
		f.Value = zero
		return nil
	}

	var val T
	if err := json.Unmarshal(trimmed, &val); err != nil {
		return err
	}
	f.State = FieldSet
	f.Value = val
	return nil
}

// NormalizeGenres trims whitespace, drops blank entries, and deduplicates genres
// case-insensitively while preserving first-seen casing and order.
// Always returns a non-nil slice.
func NormalizeGenres(raw []string) []string {
	if len(raw) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}
