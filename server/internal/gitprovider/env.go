package gitprovider

import (
	"fmt"
	"strings"
)

// environmentVariables names the server variable that manages each provider's token.
var environmentVariables = map[Kind]string{GitHub: "MOBIUS_GITHUB_TOKEN"}

// EnvironmentVariable returns the variable that manages a provider's token, if any.
func EnvironmentVariable(kind Kind) string { return environmentVariables[kind] }

// EnvironmentTokens holds provider tokens read from trusted server variables.
type EnvironmentTokens map[Kind]string

func (EnvironmentTokens) String() string   { return "[redacted]" }
func (EnvironmentTokens) GoString() string { return "[redacted]" }

// LoadEnvironmentTokens reads each provider's token variable. Blank variables are omitted.
func LoadEnvironmentTokens(lookup func(string) (string, bool)) (EnvironmentTokens, error) {
	tokens := EnvironmentTokens{}
	for kind, name := range environmentVariables {
		value, _ := lookup(name)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if !ValidToken(value) {
			return nil, fmt.Errorf("%s contains an invalid access token", name)
		}
		tokens[kind] = value
	}
	return tokens, nil
}
