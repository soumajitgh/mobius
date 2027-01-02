package gitprovider

import (
	"fmt"
	"strings"
)

// environmentVariables names the server variable that manages each provider's token.
var environmentVariables = map[Kind]string{
	GitHub: "MOBIUS_SERVER_GITHUB_TOKEN",
	GitLab: "MOBIUS_SERVER_GITLAB_TOKEN",
	Gitea:  "MOBIUS_SERVER_GITEA_TOKEN",
}

// environmentHostVariables names the optional server variable that overrides a
// provider's default host for self-hosted instances.
var environmentHostVariables = map[Kind]string{
	GitLab: "MOBIUS_SERVER_GITLAB_HOST",
	Gitea:  "MOBIUS_SERVER_GITEA_HOST",
}

// EnvironmentVariable returns the variable that manages a provider's token, if any.
func EnvironmentVariable(kind Kind) string { return environmentVariables[kind] }

// EnvironmentHostVariable returns the variable that configures a provider's
// custom host, if any.
func EnvironmentHostVariable(kind Kind) string { return environmentHostVariables[kind] }

// EnvironmentTokens holds provider tokens read from trusted server variables.
type EnvironmentTokens map[Kind]string

func (EnvironmentTokens) String() string   { return "[redacted]" }
func (EnvironmentTokens) GoString() string { return "[redacted]" }

// EnvironmentHosts holds optional custom provider hosts read from trusted
// server variables.
type EnvironmentHosts map[Kind]string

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

// LoadEnvironmentHosts reads each provider's optional custom host variable.
// Blank variables are omitted.
func LoadEnvironmentHosts(lookup func(string) (string, bool)) (EnvironmentHosts, error) {
	hosts := EnvironmentHosts{}
	for kind, name := range environmentHostVariables {
		value, _ := lookup(name)
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		normalized, err := NormalizeHost(value)
		if err != nil {
			return nil, fmt.Errorf("%s contains an invalid Git host", name)
		}
		if normalized != "" {
			hosts[kind] = normalized
		}
	}
	return hosts, nil
}
