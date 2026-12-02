package internal

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"io"
)

// WriteJSON writes v as one JSON value and a newline: on one line, or indented
// by two spaces. Map members are written in the order of their names, so that
// the same value always gives the same text.
func WriteJSON(w io.Writer, v any, indent bool) error {
	opts := []json.Options{json.Deterministic(true)}
	if indent {
		opts = append(opts, jsontext.WithIndent("  "))
	}
	b, err := json.Marshal(v, opts...)
	if err != nil {
		return err
	}
	_, err = w.Write(append(b, '\n'))
	return err
}
