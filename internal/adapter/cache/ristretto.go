// Package cache provides a local L1 cache adapter for blocked key caching.
package cache

import (
	"log/slog"
	"time"

	"github.com/dgraph-io/ristretto/v2"
)

// BlockedEntry represents a cached "blocked" verdict.
type BlockedEntry struct {
	Remaining int64
	Limit     int64
	ResetAt   time.Time
}

// LocalCache provides a high-performance in-memory cache for storing
// rate limit "blocked" verdicts to avoid unnecessary Redis round-trips.
type LocalCache struct {
	cache  *ristretto.Cache[string, *BlockedEntry]
	ttl    time.Duration
	logger *slog.Logger
}

// NewLocalCache creates a new Ristretto-backed local cache.
func NewLocalCache(numCounters int64, maxCost int64, ttl time.Duration, logger *slog.Logger) (*LocalCache, error) {
	cache, err := ristretto.NewCache(&ristretto.Config[string, *BlockedEntry]{
		NumCounters: numCounters, // 10x the number of expected items
		MaxCost:     maxCost,     // maximum cost of cache (in bytes)
		BufferItems: 64,          // number of keys per Get buffer
	})
	if err != nil {
		return nil, err
	}

	return &LocalCache{
		cache:  cache,
		ttl:    ttl,
		logger: logger,
	}, nil
}

// Get checks if a key is blocked in the local cache.
// Returns the BlockedEntry and true if found, nil and false otherwise.
func (c *LocalCache) Get(key string) (*BlockedEntry, bool) {
	entry, found := c.cache.Get(key)
	if !found {
		return nil, false
	}

	// Check if the block has expired
	if time.Now().After(entry.ResetAt) {
		c.cache.Del(key)
		return nil, false
	}

	return entry, true
}

// SetBlocked caches a "blocked" verdict for the given key.
func (c *LocalCache) SetBlocked(key string, entry *BlockedEntry) {
	// Cost of 1 per entry (we're counting number of entries, not bytes)
	c.cache.SetWithTTL(key, entry, 1, c.ttl)
}

// Clear removes all entries from the cache.
func (c *LocalCache) Clear() {
	c.cache.Clear()
}

// Close releases cache resources.
func (c *LocalCache) Close() {
	c.cache.Close()
}
