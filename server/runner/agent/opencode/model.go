package opencode

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

const (
	ModelBaseURLEnv = "MOBIUS_AGENT_MODEL_BASE_URL"
	ModelIDEnv      = "MOBIUS_AGENT_MODEL_ID"
	ModelKeyEnv     = "MOBIUS_AGENT_MODEL_API_KEY"
)

func (cfg Config) ValidateModel(required bool) error {
	for _, setting := range []struct{ name, value string }{
		{ModelBaseURLEnv, cfg.ModelBaseURL},
		{ModelIDEnv, cfg.ModelID},
		{ModelKeyEnv, cfg.ModelKey},
	} {
		if required && strings.TrimSpace(setting.value) == "" {
			return fmt.Errorf("%s is required for OpenCode", setting.name)
		}
		if strings.ContainsAny(setting.value, "\x00\r\n") {
			return fmt.Errorf("%s has an invalid value", setting.name)
		}
	}
	if cfg.ModelBaseURL != "" {
		u, err := url.Parse(cfg.ModelBaseURL)
		if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
			strings.Contains(cfg.ModelBaseURL, "#") ||
			(u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
			return fmt.Errorf("%s must use HTTPS or loopback HTTP", ModelBaseURLEnv)
		}
	}
	return nil
}
