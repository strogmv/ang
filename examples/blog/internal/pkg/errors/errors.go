// Package errors implements Problem Details for HTTP APIs (RFC 9457).
package errors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// StatusClientClosedRequest is nginx's 499: the client went away before the
// server answered. Nobody receives a response with this status; it exists so
// that access logs and metrics tell a closed tab from a server failure.
const StatusClientClosedRequest = 499

// ClientGone reports whether the client of r has already gone: its request
// context was cancelled (the connection closed, the HTTP/2 stream was reset).
// A server-side deadline is context.DeadlineExceeded, not Canceled, and stays
// a timeout.
func ClientGone(r *http.Request) bool {
	return r != nil && errors.Is(r.Context().Err(), context.Canceled)
}

// ObservedStatus is the status an access log or a metric records for a
// request that ended with status: a failure produced for a client that had
// already gone is 499, not the 5xx (or 4xx) some layer wrote into the void.
// Answers that succeeded stay what they were.
func ObservedStatus(r *http.Request, status int) int {
	if (status == 0 || status >= 400) && ClientGone(r) {
		return StatusClientClosedRequest
	}
	return status
}

// RetryAfterSeconds is what a 503 tells the client to wait before retrying.
const RetryAfterSeconds = "2"

// sqlStater is implemented by the Postgres driver's error (pgconn.PgError).
type sqlStater interface{ SQLState() string }

// isDatabaseOverloaded reports a database that refuses work because it has no
// room for it: no free connection slot (53300 too_many_connections, 53000
// insufficient_resources, 53400 configuration_limit_exceeded) or it is still
// starting / shutting down (57P03 cannot_connect_now). Such a request may
// succeed a moment later, so it is a 503 with Retry-After, not a 500.
func isDatabaseOverloaded(err error) bool {
	var st sqlStater
	if errors.As(err, &st) {
		switch st.SQLState() {
		case "53300", "53000", "53400", "57P03":
			return true
		}
	}
	msg := err.Error()
	for _, code := range []string{"SQLSTATE 53300", "SQLSTATE 53000", "SQLSTATE 53400", "SQLSTATE 57P03"} {
		if strings.Contains(msg, code) {
			return true
		}
	}
	return strings.Contains(msg, "too many clients already") || strings.Contains(msg, "remaining connection slots are reserved")
}

// isMalformedInput reports a value the database refused to read because of its
// FORMAT: a path or query id that is not a UUID ("/api/tenders/2": 22P02
// invalid_text_representation), a date or time the database cannot parse
// (22007, 22008). That is the caller's mistake, a 400, not a server failure.
func isMalformedInput(err error) bool {
	var st sqlStater
	if errors.As(err, &st) {
		switch st.SQLState() {
		case "22P02", "22007", "22008":
			return true
		}
	}
	msg := err.Error()
	for _, code := range []string{"SQLSTATE 22P02", "SQLSTATE 22007", "SQLSTATE 22008"} {
		if strings.Contains(msg, code) {
			return true
		}
	}
	return false
}

// Fault kinds a 5xx is noted with (see NoteFault): a dependency that failed or
// timed out, or an error nothing outside the code explains.
const (
	FaultDependency = "dependency"
	FaultBug        = "bug"
)

// FaultNoter is a response writer that wants to know why a request failed on
// the server side (the request gate's outcome watcher).
type FaultNoter interface{ NoteFault(kind string) }

type faultNoterKey struct{}

// WithFaultNoter carries the outcome watcher in the request context, for
// writers that cannot be unwrapped to it: http.TimeoutHandler (every route)
// buffers the answer in a writer of its own.
func WithFaultNoter(ctx context.Context, n FaultNoter) context.Context {
	return context.WithValue(ctx, faultNoterKey{}, n)
}

// FindFaultNoter walks the writer chain to the outcome watcher, if any.
func FindFaultNoter(w http.ResponseWriter) FaultNoter {
	for w != nil {
		if n, ok := w.(FaultNoter); ok {
			return n
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return nil
		}
		w = u.Unwrap()
	}
	return nil
}

// NoteFault tells the request's outcome watcher why it failed: through the
// writer chain, else through the request context.
func NoteFault(w http.ResponseWriter, r *http.Request, kind string) {
	if n := FindFaultNoter(w); n != nil {
		n.NoteFault(kind)
		return
	}
	if r != nil {
		if n, ok := r.Context().Value(faultNoterKey{}).(FaultNoter); ok && n != nil {
			n.NoteFault(kind)
		}
	}
}

// IsDependencyFailure reports an error that comes from something the service
// depends on rather than from its own code or its caller: a timeout, a
// database that refuses or lost the connection (SQLSTATE classes 08, 53, 57P,
// 58), a network error, a closed cache or broker connection.
func IsDependencyFailure(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || isDatabaseOverloaded(err) {
		return true
	}
	var st sqlStater
	if errors.As(err, &st) {
		code := st.SQLState()
		for _, class := range []string{"08", "53", "57P", "58"} {
			if strings.HasPrefix(code, class) {
				return true
			}
		}
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	msg := strings.ToLower(err.Error())
	for _, sign := range []string{"connection refused", "connection reset", "broken pipe", "no such host", "i/o timeout", "unexpected eof", "server closed", "connection closed", "conn closed", "closed pool", "terminating connection", "database system is shutting down", "failed to connect", "circuit breaker", "nats: "} {
		if strings.Contains(msg, sign) {
			return true
		}
	}
	return false
}

// serviceBusy is the answer to a request a failed dependency could not serve:
// 503 SERVICE_BUSY (WriteError adds Retry-After).
func serviceBusy(r *http.Request) *ProblemDetail {
	pd := New(http.StatusServiceUnavailable, "SERVICE_BUSY", "The service is busy. Try again in a moment.")
	pd.MessageCode = "SERVICE_BUSY"
	if r != nil {
		pd.Instance = r.URL.Path
	}
	return pd
}

// ProblemDetail implements RFC 9457 (Problem Details for HTTP APIs).
type ProblemDetail struct {
	// Type - A URI reference that identifies the problem type.
	Type string `json:"type"`

	// Title - A short, human-readable summary of the problem type.
	Title string `json:"title"`

	// Status - The HTTP status code.
	Status int `json:"status"`

	// Detail - A human-readable explanation specific to this occurrence.
	Detail string `json:"detail,omitempty"`

	// Instance - A URI reference that identifies the specific occurrence.
	Instance string `json:"instance,omitempty"`

	// --- Extensions ---

	// Code - Custom business error code.
	Code        int    `json:"code,omitempty"`
	MessageCode string `json:"message_code,omitempty"`

	// RetryAfter - seconds the client should wait before trying again (429/503);
	// WriteError sends it as the Retry-After header too.
	RetryAfter int `json:"retryAfter,omitempty"`

	// Errors - Validation details (field -> message).
	Errors map[string]string `json:"errors,omitempty"`

	// Intent - CUE source location (file:line) for debugging.
	Intent string `json:"intent,omitempty"`
}

// Error says what went wrong, not only which kind of wrong. It used to stop at
// the title, so every refusal read "error 400: Validation Error" to whoever
// held the error rather than the HTTP response: a log line, a caller matching
// on the text, and an AI assistant whose tool had refused and which then had
// to guess why. The detail and the per-field messages are the answer; they go
// in, fields in a stable order.
func (e *ProblemDetail) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "error %d: %s", e.Status, e.Title)
	if detail := strings.TrimSpace(e.Detail); detail != "" && detail != e.Title {
		b.WriteString(": ")
		b.WriteString(detail)
	}
	if len(e.Errors) > 0 {
		keys := make([]string, 0, len(e.Errors))
		for k := range e.Errors {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, k+": "+e.Errors[k])
		}
		b.WriteString(" [")
		b.WriteString(strings.Join(parts, "; "))
		b.WriteString("]")
	}
	fmt.Fprintf(&b, " (code=%d, message_code=%s)", e.Code, e.MessageCode)
	return b.String()
}

func New(status int, title, detail string) *ProblemDetail {
	return &ProblemDetail{
		Type:   "about:blank",
		Title:  title,
		Status: status,
		Detail: detail,
	}
}

func NewValidationError(detail string, errs map[string]string) *ProblemDetail {
	return &ProblemDetail{
		Type:        "validation-error",
		Title:       "VALIDATION_FAILED",
		Status:      http.StatusBadRequest,
		Detail:      detail,
		Errors:      errs,
		Code:        40010,
		MessageCode: "VALIDATION_FAILED",
	}
}

// NewDecodeError answers a request body that could not be decoded: 400
// INVALID_INPUT naming the field when the decoder knows it ("price": a string
// where a number belongs, or a number too large for the field's type). Go's
// own message (types, offsets) never reaches the client.
func NewDecodeError(err error) *ProblemDetail {
	pd := New(http.StatusBadRequest, "INVALID_INPUT", "The request body is not valid JSON.")
	pd.MessageCode = "INVALID_INPUT"
	pd.Code = 40011
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		field := strings.TrimSpace(typeErr.Field)
		if field == "" {
			field = "body"
		}
		pd.Detail = "A value in the request has the wrong type or is out of range."
		pd.Errors = map[string]string{field: "invalid"}
		return pd
	}
	pd.Errors = map[string]string{"body": "invalid"}
	return pd
}

// fieldValidationError is what an entity's Validate() returns for a value
// outside its declared constraints (domain.FieldValidationError). It reaches
// the handler from deep inside a repository Save — an enum value the request
// carried, say — and is the caller's mistake, so it answers 400
// VALIDATION_FAILED with the field named, not 500. Matched by method set so
// this package need not import the domain package.
type fieldValidationError interface {
	error
	ValidationField() string
	ValidationMessage() string
}

func asFieldValidation(err error) (fieldValidationError, bool) {
	var fe fieldValidationError
	if err != nil && errors.As(err, &fe) {
		return fe, true
	}
	return nil, false
}

func fieldValidationProblem(fe fieldValidationError) *ProblemDetail {
	return NewValidationError(fe.Error(), map[string]string{fe.ValidationField(): fe.ValidationMessage()})
}

// WithIntent wraps an error with CUE source location information.
func WithIntent(err error, intent string) error {
	if err == nil {
		return nil
	}
	var pd *ProblemDetail
	if errors.As(err, &pd) {
		pd.Intent = intent
		return pd
	}
	if fe, ok := asFieldValidation(err); ok {
		pd = fieldValidationProblem(fe)
		pd.Intent = intent
		return pd
	}
	return &ProblemDetail{
		Type:        "internal-error",
		Title:       "INTERNAL_ERROR",
		Status:      http.StatusInternalServerError,
		Detail:      err.Error(),
		Intent:      intent,
		Code:        50000,
		MessageCode: "INTERNAL_ERROR",
	}
}

// Generated Error Constructors

// pathForLog is how a failed request's path is written to the log. The HTTP
// layer sets it (SetPathForLog) to the path with every credential it carries
// masked — share-link tokens, webhook secrets — so a 4xx on such a link does
// not put the link in the log.
var pathForLog = func(r *http.Request) string { return r.URL.Path }

// SetPathForLog replaces how WriteError writes a request's path to the log.
func SetPathForLog(f func(*http.Request) string) {
	if f != nil {
		pathForLog = f
	}
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	// The client has gone: whatever failed (usually because of it — a query
	// cancelled with the request context), nobody will read the answer. It is
	// not a server error; log it quietly and record 499.
	if ClientGone(r) {
		slog.Debug("Client closed request",
			"method", r.Method,
			"path", pathForLog(r),
			"status", StatusClientClosedRequest,
			"error", err,
		)
		w.WriteHeader(StatusClientClosedRequest)
		return
	}

	var pd *ProblemDetail

	// Use errors.As to support wrapped errors.
	if errors.As(err, &pd) {
		if pd.Instance == "" {
			pd.Instance = r.URL.Path
		}
		if pd.Status >= http.StatusInternalServerError {
			dependency := IsDependencyFailure(err)
			if dependency {
				NoteFault(w, r, FaultDependency)
			} else {
				NoteFault(w, r, FaultBug)
			}
			slog.Error("Application error response",
				"method", r.Method,
				"path", pathForLog(r),
				"status", pd.Status,
				"title", pd.Title,
				"detail", pd.Detail,
				"code", pd.Code,
				"message_code", pd.MessageCode,
				"intent", pd.Intent,
			)
			if dependency && pd.Status == http.StatusInternalServerError {
				// A dependency failed (a dropped database connection, a shut-down
				// server): try again in a moment — a 503 with Retry-After, not a 500.
				pd = serviceBusy(r)
			}
		}
	} else if fe, ok := asFieldValidation(err); ok {
		pd = fieldValidationProblem(fe)
		pd.Instance = r.URL.Path
	} else if errors.Is(err, context.DeadlineExceeded) {
		// A server-side deadline ran out (the route timeout, a database wait for
		// a free pooled connection): the service is overloaded, not broken.
		slog.Warn("Request deadline exceeded",
			"method", r.Method,
			"path", pathForLog(r),
			"error", err,
		)
		NoteFault(w, r, FaultDependency)
		pd = New(http.StatusServiceUnavailable, "SERVICE_BUSY", "The request timed out. Try again in a moment.")
		pd.MessageCode = "SERVICE_BUSY"
		pd.Instance = r.URL.Path
	} else if isDatabaseOverloaded(err) {
		slog.Warn("Database has no free connection",
			"method", r.Method,
			"path", pathForLog(r),
			"error", err,
		)
		NoteFault(w, r, FaultDependency)
		pd = New(http.StatusServiceUnavailable, "SERVICE_BUSY", "The service is busy. Try again in a moment.")
		pd.MessageCode = "SERVICE_BUSY"
		pd.Instance = r.URL.Path
	} else if isMalformedInput(err) {
		slog.Info("Malformed value in a request",
			"method", r.Method,
			"path", pathForLog(r),
			"error", err,
		)
		pd = New(http.StatusBadRequest, "INVALID_INPUT", "A value in the request has the wrong format.")
		pd.MessageCode = "INVALID_INPUT"
		pd.Instance = r.URL.Path
	} else if IsDependencyFailure(err) {
		// A dependency failed or dropped the connection (the database restarted,
		// a pooled connection was reset, the broker is gone): the request may
		// succeed a moment later — a 503 with Retry-After, not a 500.
		NoteFault(w, r, FaultDependency)
		slog.Error("Dependency failure",
			"method", r.Method,
			"path", pathForLog(r),
			"error", err,
		)
		pd = serviceBusy(r)
	} else {
		// Hide internal error details from the client, but keep full details in server logs.
		NoteFault(w, r, FaultBug)
		slog.Error("Unhandled application error",
			"method", r.Method,
			"path", pathForLog(r),
			"error", err,
		)
		pd = New(http.StatusInternalServerError, "Internal Server Error", "An unexpected error occurred.")
		pd.Instance = r.URL.Path
	}

	if pd.RetryAfter > 0 && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", strconv.Itoa(pd.RetryAfter))
	}
	if pd.Status == http.StatusServiceUnavailable && w.Header().Get("Retry-After") == "" {
		w.Header().Set("Retry-After", RetryAfterSeconds)
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(pd.Status)
	_ = json.NewEncoder(w).Encode(pd)
}
