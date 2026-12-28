package config

import "time"

// Values accepted by the enumerated keys of the shared platform baseline.
const (
	AuthModeEmbedded = "embedded"
	AuthModeExternal = "external"

	AuthzModeEmbedded = "embedded"
	AuthzModeExternal = "external"

	ProvisionAllow                 = "allow"
	ProvisionRequirePreprovisioned = "require-preprovisioned"

	QueueDriverEmbedded = "embedded"
	QueueDriverNATS     = "nats"

	QueueStoreFile   = "file"
	QueueStoreMemory = "memory"

	RateLimitDriverMemory = "memory"
	RateLimitDriverRedis  = "redis"

	RateLimitFailOpen   = "open"
	RateLimitFailClosed = "closed"

	PasswordPolicyInitial = "initial"
	PasswordPolicyEnforce = "enforce"
)

// Server defines the webserver configuration.
type Server struct {
	// Address to bind the server to.
	Addr string `mapstructure:"addr"`
	// Public URL of the server, also the base of the Dex issuer.
	Host string `mapstructure:"host"`
	// Root path of the server.
	Root string `mapstructure:"root"`
	// Path to the TLS certificate.
	Cert string `mapstructure:"cert"`
	// Path to the TLS key.
	Key string `mapstructure:"key"`
	// Path to custom templates, defaults to the embedded ones.
	Templates string `mapstructure:"templates"`
	// Path to a custom frontend, defaults to the embedded one.
	Frontend string `mapstructure:"frontend"`
	// Serve the OpenAPI documentation.
	Docs bool `mapstructure:"docs"`

	// Proxies whose forwarding headers are honored.
	TrustedProxies []string `mapstructure:"trusted_proxies"`

	// Number of replicas, a hint set by the chart because the process cannot
	// see it. It feeds the replica safety validation.
	Replicas int `mapstructure:"replicas"`

	// Refuse unsafe combinations at start, otherwise they are only logged
	// loudly.
	Strict bool `mapstructure:"strict"`
}

// Metrics defines the metrics server configuration.
type Metrics struct {
	// Address to bind the metrics server to.
	Addr string `mapstructure:"addr"`
	// Token to access the metrics, accepts file:// and base64://.
	Token string `mapstructure:"token" secret:"true"`
	// Enable the pprof endpoints.
	Pprof bool `mapstructure:"pprof"`
}

// Tracing defines the OpenTelemetry export.
type Tracing struct {
	// OTLP/HTTP URL of the trace collector like http://otel-collector:4318, empty exports no traces (trace contexts are still propagated and logged).
	Endpoint string `mapstructure:"endpoint"`
	// Share of new traces that is recorded, 0 to 1.
	SampleRatio float64 `mapstructure:"sample_ratio"`
}

// Logs defines the level and color for log configuration.
type Logs struct {
	// Log level: panic, fatal, error, warn, info, debug or trace.
	Level string `mapstructure:"level" jsonschema:"enum=panic,enum=fatal,enum=error,enum=warn,enum=info,enum=debug,enum=trace"`
	// Print the logs human readable instead of as JSON.
	Pretty bool `mapstructure:"pretty"`
	// Colorize the human readable logs.
	Color bool `mapstructure:"color"`
}

// TLS defines the client side TLS settings for an external service.
type TLS struct {
	// Use TLS for the connection.
	Enabled bool `mapstructure:"enabled"`
	// Path to the CA certificate.
	CA string `mapstructure:"ca"`
	// Path to the client certificate.
	Cert string `mapstructure:"cert"`
	// Path to the client key.
	Key string `mapstructure:"key"`
	// Disable the verification of the server certificate, only for tests.
	SkipVerify bool `mapstructure:"skip_verify"`
}

// QueueEmbedded defines the embedded queue.
type QueueEmbedded struct {
	// Store of the embedded queue: file or memory.
	Store string `mapstructure:"store" jsonschema:"enum=file,enum=memory"`
	// Directory of the embedded queue state, on the filesystem.
	Path string `mapstructure:"path"`
}

// Queue defines the job queue and broker configuration.
type Queue struct {
	// Queue driver: embedded or nats.
	Driver string `mapstructure:"driver" jsonschema:"enum=embedded,enum=nats"`
	// Address of the external queue.
	Address string `mapstructure:"address"`
	// Username of the external queue.
	Username string `mapstructure:"username"`
	// Password of the external queue, accepts file:// and base64://.
	Password string `mapstructure:"password" secret:"true"`
	// Token of the external queue, accepts file:// and base64://.
	Token string `mapstructure:"token" secret:"true"`
	// TLS settings of the external queue.
	TLS TLS `mapstructure:"tls"`
	// Settings of the embedded queue.
	Embedded QueueEmbedded `mapstructure:"embedded"`
	// How long a job that could not be worked is kept in the dead letter queue.
	DLQMaxAge time.Duration `mapstructure:"dlq_max_age"`
}

// RateClass defines the token bucket of one rate limit class.
type RateClass struct {
	// Requests per second.
	Rate float64 `mapstructure:"rate"`
	// Burst size of the bucket.
	Burst int `mapstructure:"burst"`
}

// RateLimit defines the optional rate limiting.
type RateLimit struct {
	// Enable rate limiting.
	Enabled bool `mapstructure:"enabled"`
	// Where the buckets live: memory or redis.
	Driver string `mapstructure:"driver" jsonschema:"enum=memory,enum=redis"`
	// Address of the Redis server.
	Address string `mapstructure:"address"`
	// Username of the Redis server.
	Username string `mapstructure:"username"`
	// Password of the Redis server, accepts file:// and base64://.
	Password string `mapstructure:"password" secret:"true"`
	// Behavior if the store is down: open or closed.
	Fail string `mapstructure:"fail" jsonschema:"enum=open,enum=closed"`
	// Limit of the authentication endpoints.
	Auth RateClass `mapstructure:"auth"`
	// Limit of read requests.
	Read RateClass `mapstructure:"read"`
	// Limit of write requests.
	Write RateClass `mapstructure:"write"`
	// Limit of uploads.
	Upload RateClass `mapstructure:"upload"`
	// Limit of the SCIM endpoints.
	Scim RateClass `mapstructure:"scim"`
}

// I18n defines the locales.
type I18n struct {
	// Default locale, must be part of the enabled locales.
	Default string `mapstructure:"default"`
	// Enabled locales.
	Locales []string `mapstructure:"locales"`
}

// Encrypt defines the encryption of secrets at rest.
type Encrypt struct {
	// Passphrase for the encryption of secrets at rest, accepts file:// and base64://.
	Passphrase string `mapstructure:"passphrase" secret:"true"`
}

// Database defines the database configuration.
type Database struct {
	// Database driver: sqlite3, mysql, mariadb, postgres or postgresql.
	Driver string `mapstructure:"driver" jsonschema:"enum=sqlite3,enum=mysql,enum=mariadb,enum=postgres,enum=postgresql"`
	// Database address, networked drivers only.
	Address string `mapstructure:"address"`
	// Database port, networked drivers only.
	Port string `mapstructure:"port"`
	// Database username, networked drivers only.
	Username string `mapstructure:"username"`
	// Database password, accepts file:// and base64://.
	Password string `mapstructure:"password" secret:"true"`
	// Database name, or the path of the SQLite file.
	Name string `mapstructure:"name"`
	// Additional driver options.
	Options map[string]string `mapstructure:"options"`
	// Apply pending database migrations when the server starts. Turn it off when a migration job does it, it must be off with more than one replica.
	Migrate bool `mapstructure:"migrate"`
}

// Upload defines the asset upload configuration.
type Upload struct {
	// Upload driver: file or s3.
	Driver string `mapstructure:"driver" jsonschema:"enum=file,enum=s3"`
	// Endpoint of the S3 compatible storage.
	Endpoint string `mapstructure:"endpoint"`
	// Use path style addressing for S3.
	Pathstyle bool `mapstructure:"pathstyle"`
	// Directory of the local uploads.
	Path string `mapstructure:"path"`
	// Access key for S3, accepts file:// and base64://.
	Access string `mapstructure:"access" secret:"true"`
	// Secret key for S3, accepts file:// and base64://.
	Secret string `mapstructure:"secret" secret:"true"`
	// Bucket for S3.
	Bucket string `mapstructure:"bucket"`
	// Region for S3.
	Region string `mapstructure:"region"`
	// Permissions of local files as octal string.
	Perms string `mapstructure:"perms"`
	// Serve the files through the server instead of redirecting.
	Proxy bool `mapstructure:"proxy"`
}

// Admin defines who is platform admin and the bootstrap admin.
type Admin struct {
	// Create the bootstrap admin on start.
	Create bool `mapstructure:"create"`
	// Username of the bootstrap admin, accepts file:// and base64://.
	Username string `mapstructure:"username" secret:"true"`
	// Password of the bootstrap admin, accepts file:// and base64://.
	Password string `mapstructure:"password" secret:"true"`
	// initial never overwrites the password, enforce applies it on every start.
	PasswordPolicy string `mapstructure:"password_policy" jsonschema:"enum=initial,enum=enforce"`
	// Email of the bootstrap admin, accepts file:// and base64://.
	Email string `mapstructure:"email" secret:"true"`

	// Subjects of the identity provider promoted to platform admin.
	Subjects []string `mapstructure:"subjects"`
	// Email addresses promoted to platform admin.
	Emails []string `mapstructure:"emails"`
	// Groups promoted to platform admin.
	Groups []string `mapstructure:"groups"`
	// Seed demo data.
	Demo bool `mapstructure:"demo"`
}

// Scim defines the scim provisioning configuration.
type Scim struct {
	// Enable the SCIM endpoints.
	Enabled bool `mapstructure:"enabled"`
	// Token to access the SCIM endpoints, accepts file:// and base64://.
	Token string `mapstructure:"token" secret:"true"`
}

// Authz defines the authorization engine configuration. Mode selects the
// embedded engine or an external OpenFGA service (API, Store, Token, TLS).
// Driver selects the datastore of the embedded engine (sqlite3, mysql,
// mariadb, postgres, postgresql).
type Authz struct {
	// Authorization mode: embedded OpenFGA or external.
	Mode string `mapstructure:"mode" jsonschema:"enum=embedded,enum=external"`
	// Datastore driver of the embedded engine: sqlite3, mysql, mariadb, postgres or postgresql.
	Driver string `mapstructure:"driver" jsonschema:"enum=sqlite3,enum=mysql,enum=mariadb,enum=postgres,enum=postgresql"`
	// Datastore address of the embedded engine.
	Address string `mapstructure:"address"`
	// Datastore port of the embedded engine.
	Port string `mapstructure:"port"`
	// Datastore username of the embedded engine, accepts file:// and base64://.
	Username string `mapstructure:"username" secret:"true"`
	// Datastore password of the embedded engine, accepts file:// and base64://.
	Password string `mapstructure:"password" secret:"true"`
	// Datastore name or SQLite path of the embedded engine.
	Name string `mapstructure:"name"`
	// Additional datastore options of the embedded engine.
	Options map[string]string `mapstructure:"options"`
	// URL of the external OpenFGA API.
	API string `mapstructure:"api"`
	// Store ID of the external OpenFGA service, empty discovers or creates one.
	Store string `mapstructure:"store"`
	// Token for the external OpenFGA service, accepts file:// and base64://.
	Token string `mapstructure:"token" secret:"true"`
	// TLS settings of the external OpenFGA service.
	TLS TLS `mapstructure:"tls"`
}

// IsExternal reports whether an external OpenFGA service is configured.
func (a Authz) IsExternal() bool {
	return a.Mode == AuthzModeExternal
}

// Normalize fills the defaults that depend on other keys. It is idempotent.
func (c *Config) Normalize() {
	if c.Authz.Mode == "" {
		c.Authz.Mode = AuthzModeEmbedded
	}

	if c.Authz.Mode == AuthzModeEmbedded {
		c.Authz = c.Authz.Resolve(c.Database)
	}

	c.normalizeProject()
}

// Resolve fills the datastore of the embedded authorization server. An
// empty driver means "the main database": PostgreSQL is shared, everything
// else (SQLite, and MariaDB or MySQL until the patch set for the embedded
// server exists) gets its own SQLite file.
func (a Authz) Resolve(db Database) Authz {
	if a.Driver != "" {
		return a
	}

	switch db.Driver {
	case "postgres", "postgresql":
		a.Driver = db.Driver
		a.Address = db.Address
		a.Port = db.Port
		a.Username = db.Username
		a.Password = db.Password
		a.Name = db.Name
		a.Options = db.Options
	default:
		a.Driver = "sqlite3"

		if a.Name == "" {
			a.Name = "authz.sqlite3"
		}
	}

	return a
}
