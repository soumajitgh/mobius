package identity

import (
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

func TestTokenValidation(t *testing.T) {
	signer := tokens{key: []byte(randomToken())}
	raw, e := signer.Sign(uuid.New(), uuid.New(), "admin")
	if e != nil {
		t.Fatal(e)
	}
	claims, e := signer.Parse(raw)
	if e != nil {
		t.Fatal(e)
	}
	other := tokens{key: []byte(randomToken())}
	if _, e = other.Parse(raw); e == nil {
		t.Fatal("accepted other key")
	}
	for _, method := range []*jwt.SigningMethodHMAC{jwt.SigningMethodHS384, jwt.SigningMethodHS256} {
		if method == jwt.SigningMethodHS256 {
			claims.ExpiresAt = jwt.NewNumericDate(time.Now().Add(-time.Minute))
		}
		raw, e = jwt.NewWithClaims(method, claims).SignedString(signer.key)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = signer.Parse(raw); e == nil {
			t.Fatal("accepted invalid token")
		}
	}
}
func BenchmarkPasswordHash(b *testing.B) {
	p := newPasswordHasher()
	for b.Loop() {
		p.Hash("example benchmark password")
	}
}
