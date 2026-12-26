package flags

import (
	"github.com/kleister/kleister-api/pkg/config"
	"github.com/spf13/cobra"
)

var ratelimitTexts = map[string]string{
	"ratelimit.address":      "Redis address for the rate limiter",
	"ratelimit.auth.burst":   "Burst of the authentication class",
	"ratelimit.auth.rate":    "Requests per second of the authentication class",
	"ratelimit.driver":       "Rate limit driver, memory or redis",
	"ratelimit.enabled":      "Enable rate limiting",
	"ratelimit.fail":         "Behavior if the rate limit store is down, open or closed",
	"ratelimit.password":     "Redis password for the rate limiter",
	"ratelimit.read.burst":   "Burst of the read class",
	"ratelimit.read.rate":    "Requests per second of the read class",
	"ratelimit.scim.burst":   "Burst of the SCIM class",
	"ratelimit.scim.rate":    "Requests per second of the SCIM class",
	"ratelimit.upload.burst": "Burst of the upload class",
	"ratelimit.upload.rate":  "Requests per second of the upload class",
	"ratelimit.username":     "Redis username for the rate limiter",
	"ratelimit.write.burst":  "Burst of the write class",
	"ratelimit.write.rate":   "Requests per second of the write class",
}

// RateLimit registers the flags of the ratelimit section.
func RateLimit(cmd *cobra.Command, d *config.Config) {
	register(cmd, d, "ratelimit", ratelimitTexts)
}
