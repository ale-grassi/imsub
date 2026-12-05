package redis

import (
	"maps"
	"sync"
	"time"
)

const (
	// Set-cache TTL bounding staleness from writers outside this process.
	// In-process writes update write-through or invalidate immediately via the
	// command hook.
	setCacheTTL = 6 * time.Hour

	// Per-cache aggregate entry cap across all keys. A single key larger than
	// this cap is marked oversized for setCacheTTL so reads fall back to direct
	// Redis membership/cardinality commands instead of repeating large SMEMBERS.
	maxCachedSetEntries = 50_000
)

type cachedSetEntry[V comparable] struct {
	members map[V]struct{}
	at      time.Time
}

// setCache is a bounded, TTL-backstopped, per-key generation-guarded in-process
// cache of Redis sets. All methods synchronize on mu and never expose internal
// maps to callers.
type setCache[K comparable, V comparable] struct {
	mu         sync.Mutex
	ttl        time.Duration
	maxEntries int
	gen        map[K]uint64
	entries    map[K]cachedSetEntry[V]
	oversized  map[K]time.Time
	total      int
	sweptAt    time.Time
}

func (c *setCache[K, V]) effectiveTTL() time.Duration {
	if c.ttl > 0 {
		return c.ttl
	}
	return setCacheTTL
}

func (c *setCache[K, V]) effectiveMax() int {
	if c.maxEntries > 0 {
		return c.maxEntries
	}
	return maxCachedSetEntries
}

func (c *setCache[K, V]) entryLocked(key K, now time.Time) (entry cachedSetEntry[V], gen uint64, cached, oversized bool) {
	ttl := c.effectiveTTL()
	if c.gen != nil {
		gen = c.gen[key]
	}
	if c.oversized != nil {
		if markedAt, isOversized := c.oversized[key]; isOversized {
			if now.Sub(markedAt) < ttl {
				return cachedSetEntry[V]{}, gen, false, true
			}
			delete(c.oversized, key)
		}
	}
	if c.entries != nil {
		if found, exists := c.entries[key]; exists {
			if now.Sub(found.at) < ttl {
				return found, gen, true, false
			}
			c.total -= len(found.members)
			delete(c.entries, key)
		}
	}
	return cachedSetEntry[V]{}, gen, false, false
}

func (c *setCache[K, V]) sweepExpiredLocked(now time.Time) {
	if !c.sweptAt.IsZero() && now.Sub(c.sweptAt) < cacheSweepMinInterval {
		return
	}
	ttl := c.effectiveTTL()
	for k, entry := range c.entries {
		if now.Sub(entry.at) >= ttl {
			c.total -= len(entry.members)
			delete(c.entries, k)
		}
	}
	for k, markedAt := range c.oversized {
		if now.Sub(markedAt) >= ttl {
			delete(c.oversized, k)
		}
	}
	c.sweptAt = now
}

func (c *setCache[K, V]) contains(key K, member V, now time.Time) (present bool, gen uint64, cached, oversized bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, gen, cached, oversized := c.entryLocked(key, now)
	if !cached {
		return false, gen, false, oversized
	}
	_, present = entry.members[member]
	return present, gen, true, false
}

func (c *setCache[K, V]) containsMany(key K, members []V, now time.Time) (hits map[V]bool, gen uint64, cached, oversized bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, gen, cached, oversized := c.entryLocked(key, now)
	if !cached {
		return nil, gen, false, oversized
	}
	hits = make(map[V]bool, len(members))
	for _, member := range members {
		if _, ok := entry.members[member]; ok {
			hits[member] = true
		}
	}
	return hits, gen, true, false
}

func (c *setCache[K, V]) count(key K, now time.Time) (n int, gen uint64, cached, oversized bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, gen, cached, oversized := c.entryLocked(key, now)
	if !cached {
		return 0, gen, false, oversized
	}
	return len(entry.members), gen, true, false
}

func (c *setCache[K, V]) list(key K, now time.Time) (items []V, gen uint64, cached, oversized bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, gen, cached, oversized := c.entryLocked(key, now)
	if !cached {
		return nil, gen, false, oversized
	}
	if len(entry.members) == 0 {
		return nil, gen, true, false
	}
	items = make([]V, 0, len(entry.members))
	for member := range entry.members {
		items = append(items, member)
	}
	return items, gen, true, false
}

func (c *setCache[K, V]) store(key K, expectedGen uint64, members map[V]struct{}, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var currentGen uint64
	if c.gen != nil {
		currentGen = c.gen[key]
	}
	if currentGen != expectedGen {
		return
	}
	maxEntries := c.effectiveMax()
	if c.entries != nil {
		if prev, exists := c.entries[key]; exists {
			c.total -= len(prev.members)
			delete(c.entries, key)
		}
	}
	if len(members) > maxEntries {
		if c.oversized == nil {
			c.oversized = make(map[K]time.Time)
		}
		c.oversized[key] = now
		return
	}
	delete(c.oversized, key)
	if c.entries == nil {
		c.entries = make(map[K]cachedSetEntry[V])
	}
	if c.total+len(members) > maxEntries {
		c.sweepExpiredLocked(now)
		if c.total+len(members) > maxEntries {
			clear(c.entries)
			c.total = 0
		}
	}
	var cloned map[V]struct{}
	if len(members) > 0 {
		cloned = maps.Clone(members)
	}
	c.entries[key] = cachedSetEntry[V]{
		members: cloned,
		at:      now,
	}
	c.total += len(cloned)
}

func (c *setCache[K, V]) add(key K, member V, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen == nil {
		c.gen = make(map[K]uint64)
	}
	c.gen[key]++
	if c.entries == nil {
		return
	}
	entry, exists := c.entries[key]
	if !exists {
		return
	}
	if now.Sub(entry.at) >= c.effectiveTTL() {
		c.total -= len(entry.members)
		delete(c.entries, key)
		return
	}
	if _, already := entry.members[member]; already {
		return
	}
	maxEntries := c.effectiveMax()
	if c.total+1 > maxEntries {
		nextLen := len(entry.members) + 1
		c.total -= len(entry.members)
		delete(c.entries, key)
		if nextLen > maxEntries {
			if c.oversized == nil {
				c.oversized = make(map[K]time.Time)
			}
			c.oversized[key] = now
		}
		return
	}
	if entry.members == nil {
		entry.members = make(map[V]struct{}, 1)
		c.entries[key] = entry
	}
	entry.members[member] = struct{}{}
	c.total++
}

func (c *setCache[K, V]) remove(key K, member V, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen == nil {
		c.gen = make(map[K]uint64)
	}
	c.gen[key]++
	if c.entries == nil {
		return
	}
	entry, exists := c.entries[key]
	if !exists {
		return
	}
	if now.Sub(entry.at) >= c.effectiveTTL() {
		c.total -= len(entry.members)
		delete(c.entries, key)
		return
	}
	if _, present := entry.members[member]; !present {
		return
	}
	delete(entry.members, member)
	c.total--
}

func (c *setCache[K, V]) markOversized(key K, expectedGen uint64, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var currentGen uint64
	if c.gen != nil {
		currentGen = c.gen[key]
	}
	if currentGen != expectedGen {
		return
	}
	if c.entries != nil {
		if prev, exists := c.entries[key]; exists {
			c.total -= len(prev.members)
			delete(c.entries, key)
		}
	}
	if c.oversized == nil {
		c.oversized = make(map[K]time.Time)
	}
	c.oversized[key] = now
}

func (c *setCache[K, V]) invalidate(key K) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen == nil {
		c.gen = make(map[K]uint64)
	}
	c.gen[key]++
	if c.entries != nil {
		if prev, exists := c.entries[key]; exists {
			c.total -= len(prev.members)
			delete(c.entries, key)
		}
	}
	delete(c.oversized, key)
}
