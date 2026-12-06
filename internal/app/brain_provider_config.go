package app

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charle-z/mcp-devbox/internal/brain"
	"github.com/charle-z/mcp-devbox/internal/config"
)

const brainProviderEnv = config.BrainProviderEnv
const externalBrainPrefix = config.BrainExternalEnvPrefix

var errExternalBrainNotConfigured = errors.New("external Brain provider is not configured: adapter is not available")

// External settings are validated without accessing the endpoint, credential file,
// or native volume. These are deployment settings, not a remote API contract.
type externalBrainSettings struct {
	Endpoint         string
	CredentialFile   string
	Access           brain.Access
	Timeout          time.Duration
	MaxRequestBytes  int
	MaxResponseBytes int
	AllowRead        bool
	AllowWrite       bool
}

func selectBrainProvider(getenv func(string) string) error {
	switch strings.TrimSpace(getenv(brainProviderEnv)) {
	case "", "native":
		return nil
	case "external":
		if _, err := loadExternalBrainSettings(getenv); err != nil {
			return fmt.Errorf("%w (%s)", errExternalBrainNotConfigured, err)
		}
		return errExternalBrainNotConfigured
	default:
		return errors.New("MCP_DEVBOX_BRAIN_PROVIDER must be native or external")
	}
}

func loadExternalBrainSettings(getenv func(string) string) (externalBrainSettings, error) {
	value := func(key string) string { return strings.TrimSpace(getenv(externalBrainPrefix + key)) }
	invalid := func(key string) (externalBrainSettings, error) {
		return externalBrainSettings{}, errors.New(externalBrainPrefix + key + " is missing or invalid")
	}
	settings := externalBrainSettings{
		Endpoint:       value("ENDPOINT"),
		CredentialFile: value("CREDENTIAL_FILE"),
		Access:         brain.Access{Scope: value("SCOPE"), Principal: value("PRINCIPAL")},
		Timeout:        5 * time.Second, MaxRequestBytes: 64 << 10, MaxResponseBytes: 256 << 10,
	}
	endpoint, err := url.Parse(settings.Endpoint)
	if err != nil || len(settings.Endpoint) > 2048 || endpoint.Scheme != "https" || endpoint.Hostname() == "" ||
		endpoint.User != nil || endpoint.ForceQuery || endpoint.RawQuery != "" || strings.Contains(settings.Endpoint, "#") {
		return invalid("ENDPOINT")
	}
	if !filepath.IsAbs(settings.CredentialFile) || strings.ContainsAny(settings.CredentialFile, "\x00\r\n") {
		return invalid("CREDENTIAL_FILE")
	}
	if !validBrainExternalIdentity(settings.Access.Scope) {
		return invalid("SCOPE")
	}
	if !validBrainExternalIdentity(settings.Access.Principal) {
		return invalid("PRINCIPAL")
	}
	if raw := value("TIMEOUT"); raw != "" {
		settings.Timeout, err = time.ParseDuration(raw)
		if err != nil || settings.Timeout <= 0 || settings.Timeout > 30*time.Second {
			return invalid("TIMEOUT")
		}
	}
	for _, limit := range []struct {
		key string
		out *int
		max int
	}{
		{"MAX_REQUEST_BYTES", &settings.MaxRequestBytes, 1 << 20},
		{"MAX_RESPONSE_BYTES", &settings.MaxResponseBytes, 4 << 20},
	} {
		if raw := value(limit.key); raw != "" {
			*limit.out, err = strconv.Atoi(raw)
			if err != nil || *limit.out < 1 || *limit.out > limit.max {
				return invalid(limit.key)
			}
		}
	}
	for _, capability := range []struct {
		key string
		out *bool
	}{{"ALLOW_READ", &settings.AllowRead}, {"ALLOW_WRITE", &settings.AllowWrite}} {
		switch value(capability.key) {
		case "", "false":
		case "true":
			*capability.out = true
		default:
			return invalid(capability.key)
		}
	}
	return settings, nil
}

func validBrainExternalIdentity(value string) bool {
	if len(value) == 0 || len(value) > 128 {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-._:", c)) {
			return false
		}
	}
	return true
}
