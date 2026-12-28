package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
)

// Config is a combination of all available configurations. The sections of
// the shared platform baseline are defined in baseline.go and auth.go, what a
// project adds or extends lives in project.go and is embedded, so that its
// settings sit at the top level of the file.
type Config struct {
	// Web server.
	Server Server `mapstructure:"server"`
	// Metrics server.
	Metrics Metrics `mapstructure:"metrics"`
	// Tracing.
	Tracing Tracing `mapstructure:"tracing"`
	// Logging.
	Logs Logs `mapstructure:"log"`
	// Authentication.
	Auth Auth `mapstructure:"auth"`
	// Main database.
	Database Database `mapstructure:"database"`
	// File storage.
	Upload Upload `mapstructure:"upload"`
	// SCIM provisioning.
	Scim Scim `mapstructure:"scim"`
	// Platform admins and bootstrap admin.
	Admin Admin `mapstructure:"admin"`
	// Authorization.
	Authz Authz `mapstructure:"authz"`
	// Job queue and broker.
	Queue Queue `mapstructure:"queue"`
	// Rate limiting.
	RateLimit RateLimits `mapstructure:"ratelimit"`
	// Locales.
	I18n I18n `mapstructure:"i18n"`
	// Encryption of secrets at rest.
	Encrypt Encrypt `mapstructure:"encrypt"`

	// What this project adds.
	Project `mapstructure:",squash"`
}

// Load initializes a default configuration struct.
func Load() *Config {
	return &Config{}
}

// value returns the config value based on a DSN, ResolveSecrets is the only way in.
func value(val string) (string, error) {
	if strings.HasPrefix(val, "file://") {
		content, err := os.ReadFile(
			strings.TrimPrefix(val, "file://"),
		)

		if err != nil {
			return "", fmt.Errorf("failed to parse secret file: %w", err)
		}

		return string(content), nil
	}

	if strings.HasPrefix(val, "base64://") {
		content, err := base64.StdEncoding.DecodeString(
			strings.TrimPrefix(val, "base64://"),
		)

		if err != nil {
			return "", fmt.Errorf("failed to parse base64 value: %w", err)
		}

		return string(content), nil
	}

	return val, nil
}
