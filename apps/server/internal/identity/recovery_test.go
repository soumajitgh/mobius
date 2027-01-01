package identity

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestRecoveryExpiryAndReplacement(t *testing.T) {
	s := &Service{tokens: tokens{key: make([]byte, 32)}}
	issue := func() string {
		ticket, err := s.BeginRecovery(base64.StdEncoding.EncodeToString(s.tokens.key))
		if err != nil || !s.CanResetPassword(ticket) {
			t.Fatal("missing grant", err)
		}
		return ticket
	}
	old := issue()
	current := issue()
	if s.CanResetPassword(old) {
		t.Fatal("replaced grant accepted")
	}
	s.recovery.expires = time.Now().Add(-time.Second)
	if s.CanResetPassword(current) {
		t.Fatal("expired grant accepted")
	}
}
