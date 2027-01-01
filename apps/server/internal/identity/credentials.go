package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/argon2"
)

func randomToken() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func digestToken(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

type passwordHasher struct{ slots chan struct{} }

func newPasswordHasher() *passwordHasher { return &passwordHasher{make(chan struct{}, 2)} }

const profile = "m=32768,t=3,p=1"

func (p *passwordHasher) derive(password string, salt []byte, m, t uint32, threads uint8) []byte {
	p.slots <- struct{}{}
	defer func() { <-p.slots }()
	return argon2.IDKey([]byte(password), salt, t, m, threads, 32)
}
func (p *passwordHasher) Hash(password string) string {
	var salt [16]byte
	rand.Read(salt[:])
	enc := base64.RawStdEncoding
	return "$argon2id$v=19$" + profile + "$" + enc.EncodeToString(salt[:]) + "$" + enc.EncodeToString(p.derive(password, salt[:], 32768, 3, 1))
}
func (p *passwordHasher) Verify(password, hash string) (bool, bool) {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false, false
	}
	var m, t uint32
	var threads uint8
	if _, e := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &threads); e != nil || threads < 1 || threads > 4 || m < 8192 || m > 131072 || t < 1 || t > 8 {
		return false, false
	}
	salt, e := base64.RawStdEncoding.DecodeString(parts[4])
	want, e2 := base64.RawStdEncoding.DecodeString(parts[5])
	if e != nil || e2 != nil || len(salt) != 16 || len(want) != 32 {
		return false, false
	}
	return subtle.ConstantTimeCompare(want, p.derive(password, salt, m, t, threads)) == 1, parts[3] != profile
}

type tokenClaims struct {
	jwt.RegisteredClaims
	Session uuid.UUID `json:"sid"`
	Role    string    `json:"role"`
}
type tokens struct{ key []byte }

// AccessTokenTTL is the lifetime of a signed access JWT.
const AccessTokenTTL = 15 * time.Minute

func (t tokens) Sign(user, session uuid.UUID, role string) (string, error) {
	now := time.Now()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, tokenClaims{jwt.RegisteredClaims{Issuer: "mobius", Audience: jwt.ClaimStrings{"mobius-api"}, Subject: user.String(), IssuedAt: jwt.NewNumericDate(now), ExpiresAt: jwt.NewNumericDate(now.Add(AccessTokenTTL)), ID: uuid.NewString()}, session, role}).SignedString(t.key)
}
func (t tokens) Parse(raw string) (tokenClaims, error) {
	var c tokenClaims
	_, e := jwt.ParseWithClaims(raw, &c, func(*jwt.Token) (any, error) { return t.key, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("mobius"), jwt.WithAudience("mobius-api"), jwt.WithExpirationRequired(), jwt.WithIssuedAt())
	if e != nil || uuid.Validate(c.Subject) != nil || uuid.Validate(c.ID) != nil || c.IssuedAt == nil || c.Session == uuid.Nil || (c.Role != "admin" && c.Role != "user") {
		return tokenClaims{}, fmt.Errorf("invalid credential")
	}
	return c, nil
}
