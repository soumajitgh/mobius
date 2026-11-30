package identity

import (
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestPasswordLength(t *testing.T) {
	v := newValidator()
	for _, tt := range []struct {
		length int
		tag    string
	}{
		{7, "min"},
		{8, ""},
		{128, ""},
		{129, "max"},
	} {
		t.Run(strconv.Itoa(tt.length), func(t *testing.T) {
			password := strings.Repeat("🔑", tt.length)
			email := "ada@example.org"
			for _, input := range []any{
				BootstrapInput{Email: email, Password: password, Confirmation: password},
				LoginInput{Email: email, Password: password},
				CreateAccountInput{AccountInput: AccountInput{Name: "Ada", Email: email, Password: password}, Role: "user"},
				UpdateAccountInput{Password: &password},
			} {
				err := validate(v, input)
				var fields Fields
				if tt.tag == "" {
					if err != nil {
						t.Errorf("%T: unexpected error: %v", input, err)
					}
				} else if !errors.As(err, &fields) || fields["password"] != tt.tag {
					t.Errorf("%T: expected password error %q, got %v", input, tt.tag, fields)
				}
			}
		})
	}
}

func TestBootstrapFields(t *testing.T) {
	v := newValidator()
	password := " 例" + strings.Repeat("🔑", 124) + "  "
	i := BootstrapInput{Email: "  Ada@Example.org ", Password: password, Confirmation: password}
	i.Email = normalizeEmail(i.Email)
	if e := validate(v, i); e != nil || i.Email != "ada@example.org" || i.Password != password {
		t.Fatal("normalized input failed validation", e)
	}
	i.Password += "x"
	i.Email = "invalid"
	var fields Fields
	if !errors.As(validate(v, i), &fields) {
		t.Fatal("expected validation errors")
	}
	for _, k := range []string{"email", "password", "password_confirmation"} {
		if fields[k] == "" {
			t.Errorf("missing validation error for %s", k)
		}
	}
}
