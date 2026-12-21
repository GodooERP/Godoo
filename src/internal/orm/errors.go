package orm

import "fmt"

// UserError is Odoo's UserError / ValidationError (shown to the user).
type UserError struct{ Msg string }

// Error returns the message intended to be shown to the user.
func (u *UserError) Error() string { return u.Msg }

// NewUserError builds a UserError.
func NewUserError(format string, args ...any) error {
	return &UserError{Msg: fmt.Sprintf(format, args...)}
}
