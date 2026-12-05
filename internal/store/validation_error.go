package store

import "fmt"

// ValidationError identifies a rejected input independently of its display text.
// Error keeps the existing Chinese diagnostic for callers without localization.
type ValidationError struct {
	Code string
	Args []any
	text string
}

func validationError(code, text string, args ...any) error {
	return &ValidationError{Code: code, Args: args, text: text}
}

func (err *ValidationError) Error() string { return fmt.Sprintf(err.text, err.Args...) }
