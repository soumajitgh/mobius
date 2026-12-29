package llm

import (
	"net/url"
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
	switch c.Metadata.Provider {
	case ProviderOpenAICompatible:
		if !validBaseURL(c.BaseURL) {
			return false
		}
	case ProviderOllama:
		if c.BaseURL != "" && !validBaseURL(c.BaseURL) {
			return false
		}
	default:
		if c.BaseURL != "" {
			return false
		}
	}
	if c.Metadata.Provider == ProviderChatGPT {
		return c.Metadata.AuthType == AuthOAuth && c.APIKey == "" && validChatGPTSession(c.OAuth)
	}
	if _, ok := cliProviders[c.Metadata.Provider]; ok {
		return c.Metadata.AuthType == AuthCLI && c.APIKey == "" && c.OAuth == nil
	}
	switch c.Metadata.AuthType {
	case AuthNone:
		return c.Metadata.Provider == ProviderOllama && c.APIKey == "" && c.OAuth == nil
	case AuthAPIKey:
		return ValidToken(c.APIKey) && c.OAuth == nil
	case AuthOAuth:
		return c.Metadata.Provider != ProviderOllama && c.Metadata.Provider != ProviderOpenAICompatible &&
			c.APIKey == "" && c.OAuth != nil && ValidToken(c.OAuth.AccessToken) &&
			(c.OAuth.RefreshToken == "" || ValidToken(c.OAuth.RefreshToken))
	default:
		return false
	}
}

func validBaseURL(raw string) bool {
	endpoint, err := url.Parse(raw)
	return err == nil && (endpoint.Scheme == "https" || endpoint.Scheme == "http") &&
		endpoint.Hostname() != "" && endpoint.User == nil && endpoint.Fragment == "" &&
		endpoint.RawQuery == "" && !endpoint.ForceQuery
}

func ValidToken(token string) bool {
	return len(token) > 0 && len(token) <= 8192 && strings.IndexFunc(token, func(r rune) bool {
		return r < '!' || r > '~'
	}) == -1
}
