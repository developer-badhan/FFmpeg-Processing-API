package api

import "net/http"

// statusForError maps a client-safe error code to its HTTP status. Unknown
// codes are treated as internal errors.
func statusForError(code string) int {
	switch code {
	case "invalid_request":
		return http.StatusBadRequest
	case "unauthorized":
		return http.StatusUnauthorized
	case "forbidden":
		return http.StatusForbidden
	case "not_found":
		return http.StatusNotFound
	case "job_not_ready":
		return http.StatusConflict
	case "conflict":
		return http.StatusConflict
	case "file_too_large":
		return http.StatusRequestEntityTooLarge
	case "unsupported_media":
		return http.StatusUnsupportedMediaType
	case "invalid_media", "invalid_options", "encoder_unavailable", "invalid_profile":
		return http.StatusUnprocessableEntity
	case "rate_limited", "queue_full":
		return http.StatusTooManyRequests
	case "service_unavailable":
		return http.StatusServiceUnavailable
	case "insufficient_storage":
		return http.StatusInsufficientStorage
	default:
		return http.StatusInternalServerError
	}
}
