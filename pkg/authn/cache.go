package authn

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"
)

// Cache remembers values for a few seconds. Keys are hashed so that a
// token never sits in memory as a key.
type Cache[T any] struct {
	ttl time.Duration
	now func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry[T]
}

type cacheEntry[T any] struct {
	value T
	until time.Time
}

const maxCacheEntries = 4096

// NewCache creates a cache whose entries live for the ttl, now is the clock.
func NewCache[T any](ttl time.Duration, now func() time.Time) *Cache[T] {
	return &Cache[T]{ttl: ttl, now: now, entries: map[string]cacheEntry[T]{}}
}

func cacheKey(key string) string {
	sum := sha256.Sum256([]byte(key))

	return hex.EncodeToString(sum[:])
}

// Get returns the value of the key while it has not expired.
func (c *Cache[T]) Get(key string) (T, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	entry, ok := c.entries[cacheKey(key)]

	if !ok || !c.now().Before(entry.until) {
		delete(c.entries, cacheKey(key))

		var zero T

		return zero, false
	}

	return entry.value, true
}

// Set stores the value for the ttl, or until limit when that is sooner.
func (c *Cache[T]) Set(key string, value T, limit time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()

	until := c.now().Add(c.ttl)

	if !limit.IsZero() && limit.Before(until) {
		until = limit
	}

	if len(c.entries) >= maxCacheEntries {
		now := c.now()

		for k, e := range c.entries {
			if !now.Before(e.until) {
				delete(c.entries, k)
			}
		}

		if len(c.entries) >= maxCacheEntries {
			c.entries = map[string]cacheEntry[T]{}
		}
	}

	c.entries[cacheKey(key)] = cacheEntry[T]{value: value, until: until}
}
