package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"gdac/internal/api"
	"gdac/internal/diagnostic"
)

type requestError struct {
	err error
	id  string
}

func (e *requestError) Error() string { return fmt.Sprintf("%s (request ID %s)", e.err, e.id) }
func (e *requestError) Unwrap() error { return e.err }

func writeDiagnostic(w io.Writer, err error) {
	var result struct {
		Error struct {
			Details   *api.Publication `json:"details,omitempty"`
			Code      string           `json:"code"`
			Message   string           `json:"message"`
			RequestID string           `json:"request_id,omitempty"`
		} `json:"error"`
	}
	d := &result.Error
	var req *requestError
	if errors.As(err, &req) {
		d.RequestID = req.id
		err = req.err
	}
	errors.As(err, &d.Details)
	d.Message = err.Error()
	fallback := "invalid_argument"
	switch {
	case errors.Is(err, errNoMatch):
		fallback = "no_match"
	case errors.Is(err, errInconclusive):
		fallback = "check_inconclusive"
	case errors.Is(err, api.ErrForbidden):
		fallback = "forbidden"
	case errors.Is(err, os.ErrNotExist):
		fallback = "not_found"
	case errors.Is(err, os.ErrPermission):
		fallback = "permission_denied"
	}
	d.Code = diagnostic.Code(err, fallback)
	_ = json.NewEncoder(w).Encode(result)
}
