package plugin

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/layerai/orc/internal/resource"
)

// Error codes shared by plugins and host functions, so errors read the same
// whichever plugin raised them.
const (
	CodeInvalidInput = "invalid_input"
	CodeUnauthorized = "unauthorized"
	CodeForbidden    = "forbidden"
	CodeNotFound     = "not_found"
	CodeRateLimited  = "rate_limited"
	CodeUnavailable  = "unavailable"
	CodeTimeout      = "timeout"
	CodeRejected     = "rejected"
	CodeTooLarge     = "too_large"
	CodeInternal     = "internal"
)

// Error is a plugin or host function error, as it crosses the boundary.
type Error struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	Retryable    bool   `json:"retryable,omitempty"`
	RetryAfterMS int    `json:"retry_after_ms,omitempty"`

	// Resources are what the plugin made on its service before the call
	// failed, for orc to keep and pass back as it does those of a call that
	// worked.
	Resources []resource.Resource `json:"resources,omitempty"`
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// CallError is an error from one plugin call, naming the plugin and function.
type CallError struct {
	Plugin   string
	Function string
	Err      *Error
}

func (e *CallError) Error() string {
	return fmt.Sprintf("plugin %s, %s: %s", e.Plugin, e.Function, e.Err)
}

func (e *CallError) Unwrap() error {
	return e.Err
}

// MadeResources returns what the plugin made before the call failed.
func (e *CallError) MadeResources() []resource.Resource {
	return e.Err.Resources
}

// parseCallError turns what Extism returned for a failed call into an Error.
// A plugin sets its error to the JSON form of Error; anything else (a trap,
// a missing export, a timeout) becomes a host-side error.
func parseCallError(err error) *Error {
	message := err.Error()

	var e Error
	if json.Unmarshal([]byte(message), &e) == nil && e.Code != "" {
		return &e
	}

	if strings.Contains(message, "deadline exceeded") {
		return &Error{Code: CodeTimeout, Message: "the call did not finish in time", Retryable: true}
	}

	var pluginErr *Error
	if errors.As(err, &pluginErr) {
		return pluginErr
	}

	return &Error{Code: CodeInternal, Message: message}
}
