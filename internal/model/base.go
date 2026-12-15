// Package model defines every persistent entity of Mahiru. It is the single
// source of truth for the database schema and is imported by all domain
// packages (but imports none of them).
package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/schema"
)

// Base is embedded by most entities.
type Base struct {
	ID        string    `gorm:"primaryKey;size:40" json:"id"`
	CreatedAt time.Time `gorm:"index" json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// GetID returns the id.
func (b *Base) GetID() string { return b.ID }

// IDPrefixer is implemented by entities whose IDs are generated with a prefix.
type IDPrefixer interface{ IDPrefix() string }

// JSON stores any Go value as a JSON column (TEXT on SQLite, JSONB on PG).
// It marshals transparently in API output.
type JSON[T any] struct {
	V T
}

// J is a helper to build a JSON column value.
func J[T any](v T) JSON[T] { return JSON[T]{V: v} }

// Value implements driver.Valuer.
func (j JSON[T]) Value() (driver.Value, error) {
	b, err := json.Marshal(j.V)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

// Scan implements sql.Scanner.
func (j *JSON[T]) Scan(src any) error {
	var b []byte
	switch v := src.(type) {
	case nil:
		var zero T
		j.V = zero
		return nil
	case string:
		b = []byte(v)
	case []byte:
		b = v
	default:
		return fmt.Errorf("model.JSON: cannot scan %T", src)
	}
	if len(b) == 0 || string(b) == "null" {
		var zero T
		j.V = zero
		return nil
	}
	return json.Unmarshal(b, &j.V)
}

// MarshalJSON implements json.Marshaler.
func (j JSON[T]) MarshalJSON() ([]byte, error) { return json.Marshal(j.V) }

// UnmarshalJSON implements json.Unmarshaler.
func (j *JSON[T]) UnmarshalJSON(b []byte) error {
	// Decode into a fresh value so that maps/slices are replaced, not merged.
	var v T
	if string(b) != "null" {
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
	}
	j.V = v
	return nil
}

// GormDataType implements schema.GormDataTypeInterface.
func (JSON[T]) GormDataType() string { return "json" }

// GormDBDataType picks a dialect specific type.
func (JSON[T]) GormDBDataType(db *gorm.DB, _ *schema.Field) string {
	if db.Dialector.Name() == "postgres" {
		return "JSONB"
	}
	return "TEXT"
}

// ErrNotFound mirrors gorm.ErrRecordNotFound for callers that don't import gorm.
var ErrNotFound = gorm.ErrRecordNotFound

// IsNotFound reports whether err is a not-found error.
func IsNotFound(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }

// Ptr returns a pointer to v.
func Ptr[T any](v T) *T { return &v }

// Deref returns *p or the zero value.
func Deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
