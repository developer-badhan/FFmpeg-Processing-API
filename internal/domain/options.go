package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// OptionsError carries field-level validation details for a 422 response.
type OptionsError struct {
	Details map[string]string
}

func (e *OptionsError) Error() string {
	return "invalid options: " + fmt.Sprint(e.Details)
}

// NewOptionsError builds an error with one or more field messages.
func NewOptionsError(details map[string]string) *OptionsError {
	return &OptionsError{Details: details}
}

// DecodeOptions strictly decodes an options JSON object into a typed struct.
// Unknown fields, wrong types and trailing data are all rejected.
func DecodeOptions(raw []byte, dst any) *OptionsError {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return NewOptionsError(map[string]string{"options": err.Error()})
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return NewOptionsError(map[string]string{"options": "unexpected trailing data"})
	}
	return nil
}

// CanonicalJSON serialises a validated options struct for storage.
func CanonicalJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
