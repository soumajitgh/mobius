package config

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-playground/validator/v10"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"go.uber.org/zap/zapcore"
)

type DevRootUser struct {
	Email    string
	Password string
}

type Config struct {
	Secret         []byte
	Production     bool
	Proxy          netip.Prefix
	CORSOrigins    []string
	Host           string
	Port           int
	LogLevel       zapcore.Level
	EventRetention int
	DataDir        DataDir
	RunnerURL      string
	SandboxLimits  sandbox.Limits
	SandboxImages  sandbox.Images
	DevRootUser    *DevRootUser
	DevAutolink    bool
	DevWebURL      string
	LLMEnvironment llm.EnvironmentKeys
	GitEnvironment gitprovider.EnvironmentTokens
	GitHosts       gitprovider.EnvironmentHosts
	// ExpoPush turns on push notifications through Expo's push service.
	ExpoPush bool
}

var hostname = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]*[a-zA-Z0-9])?$`)
var decimal = regexp.MustCompile(`^[0-9]+$`)
var devRootValidator = validator.New()

func Load(lookup func(string) (string, bool)) (Config, error) {
	value := withDefaults(lookup)

	cfg := Config{Host: value("MOBIUS_SERVER_HOST", "127.0.0.1")}
	if net.ParseIP(cfg.Host) == nil && !hostname.MatchString(cfg.Host) {
		return Config{}, fmt.Errorf("MOBIUS_SERVER_HOST must be a hostname or an unbracketed IP address")
	}

	port, valid := parsePort(value("MOBIUS_SERVER_PORT", "8080"))
	if !valid {
		return Config{}, fmt.Errorf("MOBIUS_SERVER_PORT must be an integer between 1 and 65535")
	}
	cfg.Port = port

	retention := value("MOBIUS_SERVER_EVENT_RETENTION", "256")
	count, err := strconv.Atoi(retention)
	if err != nil || !decimal.MatchString(retention) || count < 1 || count > event.MaxRetention {
		return Config{}, fmt.Errorf("MOBIUS_SERVER_EVENT_RETENTION must be an integer between 1 and %d", event.MaxRetention)
	}
	cfg.EventRetention = count
	cfg.LLMEnvironment, err = llm.LoadEnvironmentKeys(lookup)
	if err != nil {
		return Config{}, err
	}
	cfg.GitEnvironment, err = gitprovider.LoadEnvironmentTokens(lookup)
	if err != nil {
		return Config{}, err
	}
	cfg.GitHosts, err = gitprovider.LoadEnvironmentHosts(lookup)
	if err != nil {
		return Config{}, err
	}
	cfg.SandboxLimits = sandbox.DefaultLimits()
	if limits := value("MOBIUS_SERVER_SANDBOX_LIMITS", ""); limits != "" {
		dec := json.NewDecoder(strings.NewReader(limits))
		dec.DisallowUnknownFields()
		if !strings.HasPrefix(strings.TrimSpace(limits), "{") || dec.Decode(&cfg.SandboxLimits) != nil || dec.Decode(new(any)) != io.EOF {
			return Config{}, errors.New("invalid MOBIUS_SERVER_SANDBOX_LIMITS")
		}
		if err := cfg.SandboxLimits.Validate(); err != nil {
			return Config{}, fmt.Errorf("invalid MOBIUS_SERVER_SANDBOX_LIMITS: %w", err)
		}
	}
	if images := value("MOBIUS_SERVER_SANDBOX_IMAGES", ""); images != "" {
		dec := json.NewDecoder(strings.NewReader(images))
		if !strings.HasPrefix(strings.TrimSpace(images), "{") || dec.Decode(&cfg.SandboxImages) != nil || dec.Decode(new(any)) != io.EOF {
			return Config{}, errors.New("invalid MOBIUS_SERVER_SANDBOX_IMAGES: want a JSON object of image names to Docker image references")
		}
		if err := cfg.SandboxImages.Validate(); err != nil {
			return Config{}, fmt.Errorf("invalid MOBIUS_SERVER_SANDBOX_IMAGES: %w", err)
		}
	}
	cfg.RunnerURL = value("MOBIUS_SERVER_RUNNER_URL", "")
	switch value("MOBIUS_SERVER_PUSH", "") {
	case "":
	case "expo":
		cfg.ExpoPush = true
	default:
		return Config{}, errors.New(`MOBIUS_SERVER_PUSH must be empty or "expo"`)
	}

	switch value("MOBIUS_SERVER_LOG_LEVEL", "info") {
	case "debug":
		cfg.LogLevel = zapcore.DebugLevel
	case "info":
		cfg.LogLevel = zapcore.InfoLevel
	case "warn":
		cfg.LogLevel = zapcore.WarnLevel
	case "error":
		cfg.LogLevel = zapcore.ErrorLevel
	default:
		return Config{}, fmt.Errorf("MOBIUS_SERVER_LOG_LEVEL must be debug, info, warn, or error")
	}

	cfg.Secret, err = DecodeSecretToken(value("MOBIUS_SERVER_SECRET_TOKEN", ""))
	if err != nil {
		return Config{}, err
	}
	cfg.Production = value("MOBIUS_SERVER_APP_ENV", "production") != "development"
	if !cfg.Production {
		cfg.DevRootUser, err = loadDevRootUser(value)
		if err != nil {
			return Config{}, err
		}
		cfg.DevAutolink, err = parseDevBool(value, "MOBIUS_SERVER_DEV_AUTOLINK")
		if err != nil {
			return Config{}, err
		}
		cfg.DevWebURL, err = parseDevWebURL(value("MOBIUS_SERVER_DEV_WEB_URL", ""))
		if err != nil {
			return Config{}, err
		}
	}
	if proxy := value("MOBIUS_SERVER_TRUSTED_PROXY", ""); proxy != "" {
		cfg.Proxy, err = netip.ParsePrefix(proxy)
		if err != nil {
			return Config{}, fmt.Errorf("invalid MOBIUS_SERVER_TRUSTED_PROXY")
		}
	}
	if origins := value("MOBIUS_SERVER_CORS_ORIGINS", ""); origins != "" {
		cfg.CORSOrigins, err = parseCORSOrigins(origins)
		if err != nil {
			return Config{}, err
		}
	}
	cfg.DataDir, err = LoadDataDir(lookup)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func DecodeSecretToken(raw string) ([]byte, error) {
	secret, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil || len(secret) < 32 || base64.StdEncoding.EncodeToString(secret) != raw {
		return nil, fmt.Errorf("MOBIUS_SERVER_SECRET_TOKEN requires base64 encoding of at least 32 random bytes")
	}
	return secret, nil
}

func (c Config) Address() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

func parsePort(value string) (int, bool) {
	port, err := strconv.Atoi(value)
	return port, err == nil && decimal.MatchString(value) && port >= 1 && port <= 65535
}

func parseCORSOrigins(raw string) ([]string, error) {
	var out []string
	seen := map[string]struct{}{}
	for part := range strings.SplitSeq(raw, ",") {
		entry := strings.TrimSpace(part)
		if entry == "" {
			continue
		}
		entry = strings.TrimRight(entry, "/")
		u, err := url.Parse(entry)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
			strings.Contains(u.Host, "*") {
			return nil, fmt.Errorf("invalid MOBIUS_SERVER_CORS_ORIGINS entry %q: want comma-separated http(s) origins without paths or wildcards", entry)
		}
		normalized := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
		if _, dup := seen[normalized]; dup {
			continue
		}
		seen[normalized] = struct{}{}
		out = append(out, normalized)
	}
	return out, nil
}

func withDefaults(lookup func(string) (string, bool)) func(string, string) string {
	return func(key, fallback string) string {
		if v, ok := lookup(key); ok {
			return v
		}
		return fallback
	}
}

type devRootValidation struct {
	Email    string `validate:"required,email,max=254"`
	Password string `validate:"required,min=8,max=128"`
}

func parseDevBool(value func(string, string) string, key string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value(key, ""))) {
	case "", "false", "0":
		return false, nil
	case "true", "1":
		return true, nil
	default:
		return false, fmt.Errorf("%s must be true or false", key)
	}
}

func parseDevWebURL(raw string) (string, error) {
	entry := strings.TrimRight(strings.TrimSpace(raw), "/")
	if entry == "" {
		return "", nil
	}
	u, err := url.Parse(entry)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("invalid MOBIUS_SERVER_DEV_WEB_URL %q: want an http(s) origin without a path", raw)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

func loadDevRootUser(value func(string, string) string) (*DevRootUser, error) {
	email := strings.ToLower(strings.TrimSpace(value("MOBIUS_SERVER_DEV_ROOT_EMAIL", "")))
	password := value("MOBIUS_SERVER_DEV_ROOT_PASSWORD", "")
	if email == "" && password == "" {
		return nil, nil
	}
	if email == "" || password == "" {
		return nil, fmt.Errorf("MOBIUS_SERVER_DEV_ROOT_EMAIL and MOBIUS_SERVER_DEV_ROOT_PASSWORD must both be set when configuring a development root user")
	}
	if err := devRootValidator.Struct(devRootValidation{Email: email, Password: password}); err != nil {
		var errs validator.ValidationErrors
		if errors.As(err, &errs) {
			for _, fieldErr := range errs {
				if fieldErr.StructField() == "Email" {
					return nil, fmt.Errorf("MOBIUS_SERVER_DEV_ROOT_EMAIL must be a valid email address (max 254 characters)")
				}
				return nil, fmt.Errorf("MOBIUS_SERVER_DEV_ROOT_PASSWORD must be between 8 and 128 characters")
			}
		}
		return nil, err
	}
	return &DevRootUser{Email: email, Password: password}, nil
}
