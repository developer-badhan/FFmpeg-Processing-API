// Package httpx contains transport-level helpers shared by the router,
// middleware and handlers. Keeping it free of application types avoids import
// cycles.
package httpx

import (
	"encoding/json"
	"net/http"
)

// Envelope is the standard JSON response wrapper.
type Envelope struct {
	Success bool   `json:"success"`
	Data    any    `json:"data,omitempty"`
	Error   *Error `json:"error,omitempty"`
	// RequestID is only included on error envelopes, per the API contract.
	RequestID string `json:"request_id,omitempty"`
}

// Error is the standard error detail object.
type Error struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// WriteJSON writes a JSON envelope with the given HTTP status.
func WriteJSON(w http.ResponseWriter, status int, env Envelope) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(env)
}

// Success writes a 2xx success envelope.
func Success(w http.ResponseWriter, status int, data any) {
	WriteJSON(w, status, Envelope{Success: true, Data: data})
}

// Fail writes an error envelope using the request ID stored in the context.
func Fail(w http.ResponseWriter, r *http.Request, status int, code, message string, details map[string]any) {
	WriteJSON(w, status, Envelope{
		Success:   false,
		Error:     &Error{Code: code, Message: message, Details: details},
		RequestID: RequestIDFrom(r.Context()),
	})
}
