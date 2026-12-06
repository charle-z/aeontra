package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charle-z/mcp-devbox/internal/brain"
)

var errExternalBrainNotConfigured = errors.New("external Brain provider is not configured")

type externalBrainSettings = brain.ExternalOptions

func selectBrainProvider(getenv func(string) string) (*externalBrainSettings, error) {
	switch strings.TrimSpace(getenv(brainProviderEnv)) {
	case "", "native":
		return nil, nil
	case "external":
		settings, err := loadExternalBrainSettings(getenv)
		if err != nil {
			return nil, fmt.Errorf("%w (%s)", errExternalBrainNotConfigured, err)
		}
		return &settings, nil
	default:
		return nil, fmt.Errorf("%s must be native or external", brainProviderEnv)
	}
}

func loadExternalBrainSettings(getenv func(string) string) (externalBrainSettings, error) {
	value := func(key string) string { return strings.TrimSpace(getenv(externalBrainPrefix + key)) }
	invalid := func(key string) (externalBrainSettings, error) {
		return externalBrainSettings{}, errors.New(externalBrainPrefix + key + " is missing or invalid")
	}
	settings := externalBrainSettings{
		Endpoint:       value("ENDPOINT"),
		Socket:         value("SOCKET"),
		BrainID:        value("BRAIN_ID"),
		CredentialFile: value("CREDENTIAL_FILE"),
		Access:         brain.Access{Scope: value("SCOPE"), Principal: value("PRINCIPAL")},
		Timeout:        10 * time.Second, MaxRequestBytes: 256 << 10, MaxResponseBytes: 1 << 20,
	}
	if err := brain.ValidateExternalEndpoint(settings.Endpoint, settings.Socket); err != nil {
		return invalid("ENDPOINT")
	}
	if !filepath.IsAbs(settings.CredentialFile) || strings.ContainsAny(settings.CredentialFile, "\x00\r\n") {
		return invalid("CREDENTIAL_FILE")
	}
	if brain.ValidateSlug(settings.Access.Scope) != nil {
		return invalid("SCOPE")
	}
	if brain.ValidateSlug(settings.Access.Principal) != nil {
		return invalid("PRINCIPAL")
	}
	if settings.BrainID == "" {
		return invalid("BRAIN_ID")
	}
	var err error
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
		{"MAX_REQUEST_BYTES", &settings.MaxRequestBytes, 256 << 10},
		{"MAX_RESPONSE_BYTES", &settings.MaxResponseBytes, 1 << 20},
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
	if !settings.AllowRead {
		return invalid("ALLOW_READ")
	}
	return settings, nil
}
