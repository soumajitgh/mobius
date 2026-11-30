package config

import (
	"encoding/base64"
	"testing"
)

func TestRequiredSecret(t *testing.T) {
	for _, raw := range []string{"", "broken", base64.StdEncoding.EncodeToString(make([]byte, 31))} {
		_, e := Load(func(k string) (string, bool) {
			if k == "DB_HOST" {
				return "localhost", true
			}
			if k == "MOBIUS_SECRET_TOKEN" {
				return raw, true
			}
			return "", false
		})
		if e == nil {
			t.Fatal("accepted missing or invalid secret")
		}
	}
}
