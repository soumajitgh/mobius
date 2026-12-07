package llm

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var connectionID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func ValidID(id string) bool {
	return connectionID.MatchString(id)
}

func ValidName(name string) bool {
	return name != "" && len(name) <= 128 && utf8.ValidString(name) &&
		strings.TrimSpace(name) == name && strings.IndexFunc(name, unicode.IsControl) == -1
}

func ValidConnection(c Connection) bool {
	if c.Metadata.Provider == "" || len(c.Metadata.Provider) > 128 || (c.Metadata.Name != "" && !ValidName(c.Metadata.Name)) {
		return false
	}
	if c.Metadata.Provider == ProviderChatGPT {
		return c.Metadata.AuthType == AuthOAuth && c.APIKey == "" && validChatGPTSession(c.OAuth)
	}
	switch c.Metadata.AuthType {
	case AuthAPIKey:
		return ValidToken(c.APIKey) && c.OAuth == nil
	case AuthOAuth:
		return c.APIKey == "" && c.OAuth != nil && ValidToken(c.OAuth.AccessToken) &&
			(c.OAuth.RefreshToken == "" || ValidToken(c.OAuth.RefreshToken))
	default:
		return false
	}
}

func ValidToken(token string) bool {
	return len(token) > 0 && len(token) <= 8192 && strings.IndexFunc(token, func(r rune) bool {
		return r < '!' || r > '~'
	}) == -1
}
