package config

import (
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/kleister/kleister-api/pkg/secret"
)

// The secrets that have no useful fixed default are generated once per
// process, so that every read of the defaults agrees.
var (
	generatedSessionSecret     = secret.Generate(32)
	generatedEncryptPassphrase = secret.Generate(32)
)

// The defaults of the tracing section.
const (
	// DefaultTracingEndpoint is the OTLP/HTTP URL of the trace collector, empty
	// exports no traces.
	DefaultTracingEndpoint = ""

	// DefaultTracingSampleRatio is the share of new traces that is recorded,
	// all of them (the chart records 10%).
	DefaultTracingSampleRatio = 1.0
)

// Defaults returns the default of every setting, the single source of truth
// for flags, viper and the example configuration. The first block is the
// shared platform baseline, the second one what this project changes or adds.
func Defaults() *Config {
	c := &Config{}

	c.Server = Server{
		Addr:           "0.0.0.0:8080",
		Host:           "http://localhost:8080",
		Root:           "/",
		Docs:           true,
		TrustedProxies: []string{},
		Replicas:       1,
		Strict:         true,
	}

	c.Metrics = Metrics{Addr: "0.0.0.0:8000"}
	c.Tracing = Tracing{Endpoint: DefaultTracingEndpoint, SampleRatio: DefaultTracingSampleRatio}
	c.Logs = Logs{Level: "info", Pretty: true, Color: true}

	c.Auth = Auth{
		Mode:      AuthModeEmbedded,
		Provision: ProvisionAllow,
		LinkBy:    []string{},
		Providers: []AuthProvider{},
		Session:   AuthSession{Secret: generatedSessionSecret, Expire: 24 * time.Hour},
		Token:     AuthToken{MaxLifetime: 8760 * time.Hour},
		Dex: AuthDex{
			Connectors:  []AuthDexConnector{},
			StaticUsers: []AuthDexUser{},
			LocalUsers:  true,
			Storage:     AuthDexStorage{Options: map[string]string{}},
		},
	}

	c.Database = Database{Driver: "sqlite3", Name: projectName + ".sqlite3", Options: map[string]string{}}
	c.Authz = Authz{Mode: AuthzModeEmbedded, Options: map[string]string{}}

	c.Queue = Queue{
		Driver:   QueueDriverEmbedded,
		Embedded: QueueEmbedded{Path: "storage/queue", Store: QueueStoreFile},

		DLQMaxAge: 720 * time.Hour,
	}

	c.RateLimit.Driver = RateLimitDriverMemory
	c.RateLimit.Fail = RateLimitFailOpen

	c.Upload = Upload{
		Driver: "file",
		Path:   "storage/uploads",
		Region: "us-east-1",
		Perms:  "0755",
		Proxy:  true,
	}

	c.Scim = Scim{}
	c.Encrypt = Encrypt{Passphrase: generatedEncryptPassphrase}

	c.Admin = Admin{
		Create:         true,
		Username:       "admin",
		Email:          "admin@localhost",
		PasswordPolicy: PasswordPolicyInitial,
		Subjects:       []string{},
		Emails:         []string{},
		Groups:         []string{},
	}

	c.I18n = I18n{Default: "en", Locales: []string{"en", "de"}}

	// What this project changes or adds.
	projectDefaults(c)

	return c
}

// DefaultMap returns the settings of the given configuration by their dotted
// key. Settings of a type that has no flag (lists of structures) are part of
// it as well, see Unflagged.
func DefaultMap(c *Config) map[string]any {
	return flatten(c)
}

// ApplyDefaults makes the given defaults the viper defaults of the process, so
// that flags, the environment and the file all start from the same values.
func ApplyDefaults(c *Config) {
	for key, val := range DefaultMap(c) {
		viper.SetDefault(key, val)
	}
}

// DefaultsFor returns the part of DefaultMap(Defaults()) whose keys start with
// one of the given prefixes.
func DefaultsFor(prefixes ...string) map[string]any {
	result := make(map[string]any)

	for key, val := range DefaultMap(Defaults()) {
		for _, prefix := range prefixes {
			if strings.HasPrefix(key, prefix) {
				result[key] = val
			}
		}
	}

	return result
}

// GeneratedKeys lists the settings whose default is generated at random once
// per process, they have no fixed value to show in an example.
func GeneratedKeys() []string {
	return []string{"auth.session.secret", "encrypt.passphrase"}
}

// Unflagged lists the settings that have no command line flag because they
// hold a list of structures, they come from the config file only.
func Unflagged() []string {
	return []string{"auth.providers", "auth.dex.connectors", "auth.dex.static_users"}
}

// Cert holds the defaults of the generator for self signed certificates.
type Cert struct {
	Hosts      []string
	Org        string
	Name       string
	EcdsaCurve string
	RSABits    int
	ValidFor   time.Duration
	OutputCert string
	OutputKey  string
}

// CertDefaults returns the defaults of the certificate generator, which is a
// command and not part of the configuration file.
func CertDefaults() Cert {
	return Cert{
		Hosts:      []string{projectName},
		Org:        projectTitle,
		Name:       projectCertName,
		EcdsaCurve: "",
		RSABits:    4096,
		ValidFor:   365 * 24 * time.Hour,
		OutputCert: "server.crt",
		OutputKey:  "server.key",
	}
}
