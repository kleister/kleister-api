package config

// The names of this project, the shared code uses them for the defaults.
const (
	projectName     = "kleister"
	projectTitle    = "Kleister"
	projectCertName = "API"
	// projectBinary is the command of the server, named in messages.
	projectBinary = "kleister-api"
)

// Project defines what this project adds to the shared platform baseline, it
// is embedded in Config. It has no sections of its own.
type Project struct{}

// RateLimits extends the shared rate limits with the classes of this project.
type RateLimits struct {
	RateLimit `mapstructure:",squash"`
}

// projectHotKeys are the settings of this project that a running process
// applies without a restart, on top of the shared ones.
var projectHotKeys = []string{}

// projectDefaults sets what this project changes or adds to the shared
// defaults.
func projectDefaults(c *Config) {
	c.RateLimit.Auth = RateClass{Rate: 1, Burst: 5}
	c.RateLimit.Read = RateClass{Rate: 20, Burst: 60}
	c.RateLimit.Write = RateClass{Rate: 5, Burst: 20}
	c.RateLimit.Upload = RateClass{Rate: 1, Burst: 5}
	c.RateLimit.Scim = RateClass{Rate: 10, Burst: 30}
}

// normalizeProject fills the defaults of the project that depend on other keys.
func (c *Config) normalizeProject() {}

// validateProject adds the problems of the project sections.
func (c *Config) validateProject(_ func(format string, args ...any)) {}
