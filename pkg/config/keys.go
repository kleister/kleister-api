package config

import "slices"

// hotKeys is the single source of truth for what a running process applies
// without a restart, see HotKeys. It holds the shared keys and the ones of the
// project, which are listed in projectHotKeys.
var hotKeys = mergeKeys(sharedHotKeys, projectHotKeys)

// sharedHotKeys are the settings every project of the platform applies live.
var sharedHotKeys = []string{
	"i18n.default",
	"log.color",
	"log.level",
	"log.pretty",
	"ratelimit.auth.burst",
	"ratelimit.auth.rate",
	"ratelimit.fail",
	"ratelimit.read.burst",
	"ratelimit.read.rate",
	"ratelimit.scim.burst",
	"ratelimit.scim.rate",
	"ratelimit.upload.burst",
	"ratelimit.upload.rate",
	"ratelimit.write.burst",
	"ratelimit.write.rate",
	"tracing.sample_ratio",
}

// HotKeys lists the settings that a running process applies when the
// configuration file changes, without a restart:
//
//   - log.level, log.pretty and log.color are applied by the logger as soon
//     as the file is read.
//   - tracing.sample_ratio is applied to the sampler of the tracer provider
//     by the reload hook of the server.
//   - i18n.default and the limits of ratelimit.* are applied by their
//     consumers, which read them from Watcher.Current at use time. Rate
//     limiting is planned, so there is no consumer of the limits yet and
//     changing them has no effect until there is.
//
// Every other setting needs a restart (see RestartKeys). The Helm chart lists
// exactly these keys in `<chart>.project.hot`, a test keeps both equal.
func HotKeys() []string {
	return slices.Clone(hotKeys)
}

// RestartKeys lists the settings that need a restart: every key that is not
// hot. A change of one of them in a running process is rejected and logged.
func RestartKeys() []string {
	var keys []string

	for _, key := range Keys() {
		if !slices.Contains(hotKeys, key) {
			keys = append(keys, key)
		}
	}

	return keys
}

// IsHot says whether a process applies a change of the key live.
func IsHot(key string) bool {
	return slices.Contains(hotKeys, key)
}

// mergeKeys returns the sorted union of the given lists.
func mergeKeys(lists ...[]string) []string {
	var keys []string

	for _, list := range lists {
		for _, key := range list {
			if !slices.Contains(keys, key) {
				keys = append(keys, key)
			}
		}
	}

	slices.Sort(keys)

	return keys
}
