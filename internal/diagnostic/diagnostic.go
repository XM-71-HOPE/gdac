// Package diagnostic attaches stable, public codes to errors without
// changing their text or breaking errors.Is and errors.As.
package diagnostic

import (
	"errors"
	"fmt"
)

type coded struct {
	code string
	err  error
}

func (e *coded) Error() string { return e.err.Error() }
func (e *coded) Unwrap() error { return e.err }

func Wrap(code string, err error) error {
	if err == nil {
		return nil
	}
	return &coded{code, err}
}

func Errorf(code, format string, args ...any) error {
	return Wrap(code, fmt.Errorf(format, args...))
}

func Code(err error, fallback string) string {
	var c *coded
	if errors.As(err, &c) {
		return c.code
	}
	return fallback
}
