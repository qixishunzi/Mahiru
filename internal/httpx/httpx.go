// Package httpx contains HTTP helpers shared by every handler: the response
// envelope, typed errors, pagination and request context accessors.
package httpx

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"mahiru/pkg/id"
	"mahiru/pkg/redact"
)

// Error is an API error.
type Error struct {
	Status  int          `json:"-"`
	Code    string       `json:"code"`
	Message string       `json:"message"`
	Details []FieldError `json:"details,omitempty"`
	Refs    []Reference  `json:"references,omitempty"`
	cause   error
}

// FieldError points at an invalid field.
type FieldError struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Reference identifies an object that blocks an operation.
type Reference struct {
	Type string `json:"type"`
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

func (e *Error) Error() string {
	if e.cause != nil {
		return e.Code + ": " + e.Message + ": " + e.cause.Error()
	}
	return e.Code + ": " + e.Message
}

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.cause }

// Constructors.
func BadRequest(msg string) *Error { return &Error{Status: 400, Code: "bad_request", Message: msg} }
func Invalid(details ...FieldError) *Error {
	msg := "validation failed"
	if len(details) > 0 {
		msg = details[0].Field + ": " + details[0].Message
	}
	return &Error{Status: 400, Code: "validation_failed", Message: msg, Details: details}
}
func InvalidField(field, msg string) *Error { return Invalid(FieldError{Field: field, Message: msg}) }
func Unauthenticated(msg string) *Error {
	return &Error{Status: 401, Code: "unauthenticated", Message: msg}
}
func Forbidden(msg string) *Error { return &Error{Status: 403, Code: "forbidden", Message: msg} }
func NotFound(what string) *Error {
	return &Error{Status: 404, Code: "not_found", Message: what + " not found"}
}
func Conflict(msg string) *Error { return &Error{Status: 409, Code: "conflict", Message: msg} }
func InUse(msg string, refs []Reference) *Error {
	return &Error{Status: 409, Code: "in_use", Message: msg, Refs: refs}
}
func RateLimited() *Error {
	return &Error{Status: 429, Code: "rate_limited", Message: "too many requests"}
}
func Unavailable(msg string) *Error {
	return &Error{Status: 503, Code: "unavailable", Message: msg}
}
func Internal(err error) *Error {
	return &Error{Status: 500, Code: "internal", Message: "internal server error", cause: err}
}
func Wrap(status int, code, msg string, cause error) *Error {
	return &Error{Status: status, Code: code, Message: msg, cause: cause}
}

// Meta is pagination metadata.
type Meta struct {
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`
	Total    int64 `json:"total"`
}

// OK writes {"data": v}.
func OK(c *gin.Context, v any) { c.JSON(http.StatusOK, gin.H{"data": v}) }

// Created writes 201 {"data": v}.
func Created(c *gin.Context, v any) { c.JSON(http.StatusCreated, gin.H{"data": v}) }

// List writes {"data": items, "meta": meta}.
func List(c *gin.Context, items any, m Meta) {
	c.JSON(http.StatusOK, gin.H{"data": items, "meta": m})
}

// NoContent writes 204.
func NoContent(c *gin.Context) { c.Status(http.StatusNoContent) }

// Fail converts err into an API error response.
func Fail(c *gin.Context, err error) {
	var e *Error
	switch {
	case errors.As(err, &e):
	case errors.Is(err, gorm.ErrRecordNotFound):
		e = NotFound("resource")
	case errors.Is(err, gorm.ErrDuplicatedKey):
		e = Conflict("a resource with the same unique value already exists")
	default:
		e = Internal(err)
	}
	if e.Status >= 500 {
		slog.Error("request failed", "err", redact.String(err.Error()), "path", c.FullPath(), "request_id", RequestID(c))
		c.AbortWithStatusJSON(e.Status, gin.H{"error": gin.H{"code": e.Code, "message": e.Message, "request_id": RequestID(c)}})
		return
	}
	c.AbortWithStatusJSON(e.Status, gin.H{"error": e})
}

// Handler adapts a function returning error into a gin handler.
func Handler(fn func(c *gin.Context) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := fn(c); err != nil {
			Fail(c, err)
		}
	}
}

// Bind decodes JSON into dst with a size limit already enforced by middleware.
func Bind(c *gin.Context, dst any) error {
	if err := c.ShouldBindJSON(dst); err != nil {
		return Wrap(400, "bad_request", "invalid JSON body: "+err.Error(), nil)
	}
	return nil
}

// Page parses pagination parameters.
func Page(c *gin.Context) (page, size int) {
	page, _ = strconv.Atoi(c.DefaultQuery("page", "1"))
	size, _ = strconv.Atoi(c.DefaultQuery("page_size", "20"))
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	if size > 200 {
		size = 200
	}
	return
}

// RequestID returns the request id set by middleware.
func RequestID(c *gin.Context) string { return c.GetString("request_id") }

// RequestIDMiddleware assigns a request id.
func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		rid := id.New("req")
		c.Set("request_id", rid)
		c.Header("X-Request-ID", rid)
		c.Next()
	}
}

// Recover converts panics into 500 responses.
func Recover() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				Fail(c, Internal(fmt.Errorf("panic: %v", r)))
			}
		}()
		c.Next()
	}
}

// SecurityHeaders sets defensive headers.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		// the Telegram Mini App page may be shown inside Telegram Web
		ancestors := "'none'"
		if c.Request.URL.Path == "/tg" {
			ancestors = "https://web.telegram.org"
		} else {
			h.Set("X-Frame-Options", "DENY")
		}
		if !strings.HasPrefix(c.Request.URL.Path, "/api/") {
			h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self' https://challenges.cloudflare.com; frame-src https://challenges.cloudflare.com; connect-src 'self'; frame-ancestors "+ancestors+"; base-uri 'self'; form-action 'self'")
		}
		c.Next()
	}
}

// BodyLimit caps request bodies.
func BodyLimit(n int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		}
		c.Next()
	}
}

// AccessLog logs requests with slog (no query strings: they may contain tokens).
func AccessLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		status := c.Writer.Status()
		lvl := slog.LevelDebug
		if status >= 500 {
			lvl = slog.LevelError
		} else if status >= 400 {
			lvl = slog.LevelInfo
		}
		path := c.FullPath()
		if path == "" {
			path = redact.String(c.Request.URL.Path)
		}
		slog.Log(c.Request.Context(), lvl, "http", "method", c.Request.Method, "path", path,
			"status", status, "ip", c.ClientIP(), "request_id", RequestID(c))
	}
}
