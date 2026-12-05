package identity

import (
	"errors"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"
)

type AccountInput struct {
	Name     string `field:"name" validate:"required,min=2,max=100"`
	Email    string `field:"email" validate:"required,email,max=254"`
	Password string `field:"password" validate:"required,min=8,max=128"`
}
type BootstrapInput struct {
	Email        string `field:"email" validate:"required,email,max=254"`
	Password     string `field:"password" validate:"required,min=8,max=128"`
	Confirmation string `field:"password_confirmation" validate:"required,eqfield=Password"`
}
type CreateAccountInput struct {
	AccountInput
	Role string `field:"role" validate:"required,oneof=admin user"`
}
type UpdateAccountInput struct {
	Name     *string `field:"name" validate:"omitnil,min=2,max=100"`
	Email    *string `field:"email" validate:"omitnil,email,max=254"`
	Role     *string `field:"role" validate:"omitnil,oneof=admin user"`
	Active   *bool   `field:"is_active"`
	Password *string `field:"password" validate:"omitnil,min=8,max=128"`
}
type LoginInput struct {
	Email    string `field:"email" validate:"required,email,max=254"`
	Password string `field:"password" validate:"required,min=8,max=128"`
}

// NormalizeEmail returns the canonical email used for storage and lookup.
func NormalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func (c *AccountInput) normalize() {
	c.Name = strings.TrimSpace(c.Name)
	c.Email = NormalizeEmail(c.Email)
}

type Fields map[string]string

func (Fields) Error() string { return "invalid_input" }
func newValidator() *validator.Validate {
	v := validator.New()
	v.RegisterTagNameFunc(func(f reflect.StructField) string { return f.Tag.Get("field") })
	return v
}
func validate(v *validator.Validate, x any) error {
	var errs validator.ValidationErrors
	if e := v.Struct(x); errors.As(e, &errs) {
		f := Fields{}
		for _, item := range errs {
			f[item.Field()] = item.Tag()
		}
		return f
	} else {
		return e
	}
}
