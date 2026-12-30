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
				BootstrapInput{Name: "Ada Lovelace", Email: email, Password: password, Confirmation: password},
				LoginInput{Email: email, Password: password},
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
	i := BootstrapInput{Name: "  Ada Lovelace ", Email: "  Ada@Example.org ", Password: password, Confirmation: password}
	i.Name = strings.TrimSpace(i.Name)
	i.Email = normalizeEmail(i.Email)
	if e := validate(v, i); e != nil || i.Name != "Ada Lovelace" || i.Email != "ada@example.org" || i.Password != password {
		t.Fatal("normalized input failed validation", e)
	}
	i.Name = "A"
	i.Password += "x"
	i.Email = "invalid"
	var fields Fields
	if !errors.As(validate(v, i), &fields) {
		t.Fatal("expected validation errors")
	}
	for _, k := range []string{"name", "email", "password", "password_confirmation"} {
		if fields[k] == "" {
			t.Errorf("missing validation error for %s", k)
		}
	}
}

func TestAccountGitIdentityAndValidation(t *testing.T) {
	a := Account{Name: "Ada Lovelace", Email: "ada@example.org"}
	if name, email := a.GitIdentity(); name != "Ada Lovelace" || email != "ada@example.org" {
		t.Fatalf("default GitIdentity = (%q, %q)", name, email)
	}
	a.GitAuthorName = "Ada L."
	a.GitAuthorEmail = "ada@users.noreply.github.com"
	if name, email := a.GitIdentity(); name != "Ada L." || email != "ada@users.noreply.github.com" {
		t.Fatalf("override GitIdentity = (%q, %q)", name, email)
	}

	v := newValidator()
	empty := ""
	if err := validate(v, UpdateAccountInput{GitAuthorName: &empty, GitAuthorEmail: &empty}); err != nil {
		t.Fatalf("clearing git identity should pass validation: %v", err)
	}
	badEmail := "not-an-email"
	badName := "Ada\nInjected"
	var fields Fields
	if err := validate(v, UpdateAccountInput{GitAuthorName: &badName, GitAuthorEmail: &badEmail}); !errors.As(err, &fields) || fields["git_author_name"] != "nocontrol" || fields["git_author_email"] != "email" {
		t.Fatalf("expected git_author validation errors, got %v (%v)", err, fields)
	}
}
