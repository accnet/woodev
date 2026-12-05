package core

import (
	"errors"
	"fmt"
	"net/http"
)

// ErrorKind categorizes domain/system errors for consistent HTTP and CLI mapping.
type ErrorKind string

const (
	KindNotFound     ErrorKind = "not_found"
	KindConflict     ErrorKind = "conflict"
	KindValidation   ErrorKind = "validation_error"
	KindPrecondition ErrorKind = "precondition_failed"
	KindExternal     ErrorKind = "external_error"
	KindInternal     ErrorKind = "internal_error"
)

// Sentinel errors for errors.Is checks.
var (
	ErrNotFound     = errors.New("not found")
	ErrConflict     = errors.New("conflict")
	ErrValidation   = errors.New("validation failed")
	ErrPrecondition = errors.New("precondition failed")
	ErrExternal     = errors.New("external tool error")
)

// AppError is a structured error carrying user-facing message, remediation hint, and metadata.
type AppError struct {
	Kind    ErrorKind
	Message string
	Hint    string
	Field   string // populated for KindValidation
	Tool    string // populated for KindExternal (e.g. "docker", "nginx", "wp-cli")
	Cause   error
}

func (e *AppError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s (%s): %s", e.Kind, e.Field, e.Message)
	}
	if e.Tool != "" {
		return fmt.Sprintf("%s [%s]: %s", e.Kind, e.Tool, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Kind, e.Message)
}

func (e *AppError) Unwrap() error { return e.Cause }

func (e *AppError) Is(target error) bool {
	switch e.Kind {
	case KindNotFound:
		return target == ErrNotFound
	case KindConflict:
		return target == ErrConflict
	case KindValidation:
		return target == ErrValidation
	case KindPrecondition:
		return target == ErrPrecondition
	case KindExternal:
		return target == ErrExternal
	default:
		return false
	}
}

func NotFoundError(msg, hint string, cause error) *AppError {
	return &AppError{Kind: KindNotFound, Message: msg, Hint: hint, Cause: cause}
}

func ConflictError(msg, hint string, cause error) *AppError {
	return &AppError{Kind: KindConflict, Message: msg, Hint: hint, Cause: cause}
}

func ValidationError(field, msg, hint string, cause error) *AppError {
	return &AppError{Kind: KindValidation, Field: field, Message: msg, Hint: hint, Cause: cause}
}

func PreconditionError(msg, hint string, cause error) *AppError {
	return &AppError{Kind: KindPrecondition, Message: msg, Hint: hint, Cause: cause}
}

func ExternalError(tool, msg, hint string, cause error) *AppError {
	return &AppError{Kind: KindExternal, Tool: tool, Message: msg, Hint: hint, Cause: cause}
}

// ErrorPayload is the JSON wire representation matching docs/contracts/api.md.
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Hint    string `json:"hint,omitempty"`
}

// HTTPStatus maps any error to its canonical HTTP status code per docs/contracts/api.md.
func HTTPStatus(err error) int {
	if err == nil {
		return http.StatusOK
	}
	var ae *AppError
	if errors.As(err, &ae) {
		switch ae.Kind {
		case KindValidation:
			return http.StatusUnprocessableEntity
		case KindNotFound:
			return http.StatusNotFound
		case KindConflict:
			return http.StatusConflict
		case KindPrecondition:
			return http.StatusPreconditionFailed
		case KindExternal:
			return http.StatusBadGateway
		}
	}
	return http.StatusInternalServerError
}

// CLIExitCode maps any error to its canonical CLI exit code per docs/contracts/api.md.
func CLIExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ae *AppError
	if errors.As(err, &ae) {
		switch ae.Kind {
		case KindValidation:
			return 2
		case KindNotFound:
			return 3
		case KindConflict:
			return 4
		case KindPrecondition:
			return 5
		case KindExternal:
			return 6
		}
	}
	return 1
}

// ToErrorPayload builds a safe user-facing ErrorPayload (never leaks raw internal stack/secrets).
func ToErrorPayload(err error) ErrorPayload {
	var ae *AppError
	if errors.As(err, &ae) {
		return ErrorPayload{
			Code:    string(ae.Kind),
			Message: ae.Message,
			Field:   ae.Field,
			Tool:    ae.Tool,
			Hint:    ae.Hint,
		}
	}
	return ErrorPayload{
		Code:    string(KindInternal),
		Message: "An unexpected internal error occurred.",
		Hint:    "Inspect WooDev logs for details.",
	}
}
