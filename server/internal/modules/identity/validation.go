package identity

import (
	"errors"
	"reflect"
	"strings"
	"unicode"

	"github.com/go-playground/validator/v10"
)

type BootstrapInput struct {
	Name         string `field:"name" validate:"required,min=2,max=100,nocontrol"`
	Email        string `field:"email" validate:"required,email,max=254"`
	Password     string `field:"password" validate:"required,min=8,max=128"`
	Confirmation string `field:"password_confirmation" validate:"required,eqfield=Password"`
}
type UpdateAccountInput struct {
	Name           *string `field:"name" validate:"omitnil,min=2,max=100,nocontrol"`
	Email          *string `field:"email" validate:"omitnil,email,max=254"`
	Password       *string `field:"password" validate:"omitnil,min=8,max=128"`
	GitAuthorName  *string `field:"git_author_name" validate:"omitnil,max=100,nocontrol"`
	GitAuthorEmail *string `field:"git_author_email" validate:"omitnil,omitzero,email,max=254"`
}
type LoginInput struct {
	Email    string `field:"email" validate:"required,email,max=254"`
	Password string `field:"password" validate:"required,min=8,max=128"`
}

func normalizeEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

type Fields map[string]string

func (Fields) Error() string { return "invalid_input" }
func newValidator() *validator.Validate {
	v := validator.New()
	v.RegisterTagNameFunc(func(f reflect.StructField) string { return f.Tag.Get("field") })
	_ = v.RegisterValidation("nocontrol", func(fl validator.FieldLevel) bool {
		return !strings.ContainsFunc(fl.Field().String(), unicode.IsControl)
	})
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
