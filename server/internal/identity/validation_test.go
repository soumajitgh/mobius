package identity

import (
	"errors"
	"strings"
	"testing"
)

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
