// Package ids provides small helpers for validating identifiers.
package ids

import "github.com/google/uuid"

// Valid reports whether s is a syntactically valid UUID.
func Valid(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}
