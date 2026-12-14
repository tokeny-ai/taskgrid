package errs

import (
	"encoding/json"
	"errors"
	"net/http"
)

// Error represents the frozen TaskGrid standard error contract (03-技术方案.md §4.1 & §4.4).
type Error struct {
	HTTPStatus int            `json:"-"`
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Retryable  bool           `json:"retryable"`
	Details    map[string]any `json:"details,omitempty"`
	Cause      error          `json:"-"`
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.Code + ": " + e.Message
}

func (e *Error) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Cause
}

// New constructs a standard TaskGrid error with 5 explicit parameters (v1.1.0 frozen signature).
func New(httpStatus int, code, reason, message string, retryable bool) *Error {
	det := map[string]any{}
	if reason != "" {
		det["reason"] = reason
	}
	return &Error{
		HTTPStatus: httpStatus,
		Code:       code,
		Message:    message,
		Retryable:  retryable,
		Details:    det,
	}
}

func (e *Error) WithDetail(k string, v any) *Error {
	if e.Details == nil {
		e.Details = map[string]any{}
	}
	e.Details[k] = v
	return e
}

func (e *Error) WithCause(err error) *Error {
	e.Cause = err
	return e
}

type SuccessEnvelope struct {
	OK        bool   `json:"ok"`
	RequestID string `json:"requestId"`
	Data      any    `json:"data"`
}

type ErrorEnvelope struct {
	OK        bool   `json:"ok"`
	RequestID string `json:"requestId"`
	Error     *Error `json:"error"`
}

func ExtractRequestID(w http.ResponseWriter, r *http.Request) string {
	if w != nil {
		if id := w.Header().Get("X-Request-Id"); id != "" {
			return id
		}
	}
	if r != nil {
		if id := r.Header.Get("X-Request-Id"); id != "" {
			return id
		}
	}
	return "req_0000000000000000"
}

func WriteSuccess(w http.ResponseWriter, r *http.Request, status int, data any) {
	reqID := ExtractRequestID(w, r)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(SuccessEnvelope{
		OK:        true,
		RequestID: reqID,
		Data:      data,
	})
}

func AsError(err error) *Error {
	if err == nil {
		return nil
	}
	var te *Error
	if errors.As(err, &te) {
		return te
	}
	return New(http.StatusInternalServerError, "TKG_GOV_INTERNAL_ERROR", "UNEXPECTED_ERROR", "服务内部处理异常，请稍后重试", true).WithCause(err)
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	te := AsError(err)
	reqID := ExtractRequestID(w, r)
	status := te.HTTPStatus
	if status < 100 || status > 599 {
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(ErrorEnvelope{
		OK:        false,
		RequestID: reqID,
		Error:     te,
	})
}
