package redis

import (
	"context"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	// Set-cache TTL bounding staleness from writers outside this process.
	// In-process writes update write-through under a striped per-key write lock
	// or invalidate immediately via the command hook.
	setCacheTTL = 6 * time.Hour

	// Per-cache aggregate entry cap across all keys.
	maxCachedSetEntries = 50_000

	// Maximum fraction of maxEntries any single key may occupy (maxEntries/4)
	// so two large sets cannot thrash each other out of cache.
	singleKeyCapDivisor = 4

	// Prune idle generation counters when the gen map exceeds this size.
	maxIdleGenMapEntries = 4096

	// Timeout bounding shared singleflight Redis loads when decoupled from any
	// single caller's cancellation context.
	singleflightLoadTimeout = 10 * time.Second

	writeLockStripeCount = 256
)

const (
	writeLockGroupMembership uint8 = iota + 1
	writeLockMemberTags
	writeLockCreatorSubscribers
	writeLockCreatorBlocked
	writeLockGraceDue
)

// stripedLocks serializes read-check-write-update sequences per (namespace, key)
// so concurrent mutations on the same key cannot reorder Redis writes against
// in-process cache updates or cause a no-op skip to drop a real mutation.
// Callers must never nest two striped lock acquisitions.
type stripedLocks struct {
	stripes [writeLockStripeCount]sync.Mutex
}

type stripeKey struct {
	namespace uint8
	intKey    int64
}

func stripeIndexInt64(namespace uint8, key int64) uint32 {
	var buf [24]byte
	buf[0] = namespace
	h := fnv.New32a()
	_, _ = h.Write(strconv.AppendInt(buf[:1], key, 10))
	return h.Sum32() % writeLockStripeCount
}

func (l *stripedLocks) lockInt64(namespace uint8, key int64) func() {
	idx := stripeIndexInt64(namespace, key)
	l.stripes[idx].Lock()
	return l.stripes[idx].Unlock
}

// lockInt64s acquires multiple striped locks in deterministic ascending stripe
// order (deduplicating colliding stripes) so callers that span two chat IDs
// cannot deadlock against concurrent single-key mutations.
func (l *stripedLocks) lockInt64s(keys ...stripeKey) func() {
	indices := make([]uint32, 0, len(keys))
	for _, k := range keys {
		indices = append(indices, stripeIndexInt64(k.namespace, k.intKey))
	}
	slices.Sort(indices)
	indices = slices.Compact(indices)
	for _, idx := range indices {
		l.stripes[idx].Lock()
	}
	return func() {
		for i := len(indices) - 1; i >= 0; i-- {
			l.stripes[indices[i]].Unlock()
		}
	}
}

func (l *stripedLocks) lockString(namespace uint8, key string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte{namespace})
	_, _ = h.Write([]byte(key))
	idx := h.Sum32() % writeLockStripeCount
	l.stripes[idx].Lock()
	return l.stripes[idx].Unlock
}

// singleflightLoad deduplicates concurrent cold Redis loads for the same key.
// The shared load runs with a bounded, non-cancellable child context so one
// caller timing out cannot abort the load for other waiting callers, while
// each waiter still respects its own ctx.Done().
func singleflightLoad[T any](ctx context.Context, group *singleflight.Group, key string, fn func(context.Context) (T, error)) (T, error) {
	ch := group.DoChan(key, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), singleflightLoadTimeout)
		defer cancel()
		return fn(loadCtx)
	})
	select {
	case <-ctx.Done():
		var zero T
		return zero, fmt.Errorf("wait singleflight load %s: %w", key, ctx.Err())
	case res := <-ch:
		if res.Err != nil {
			var zero T
			return zero, res.Err
		}
		val, _ := res.Val.(T)
		return val, nil
	}
}

type cachedSetEntry[V comparable] struct {
	members map[V]struct{}
	at      time.Time
}

// setCache is a bounded, TTL-backstopped, per-key generation-guarded in-process
// cache of Redis sets. All methods synchronize on mu and never expose internal
// maps to callers. Keys whose cardinality exceeds the per-key cap are marked
// oversized for ttl so callers fall back to direct Redis membership/cardinality
// commands instead of repeating large SMEMBERS reads.
type setCache[K comparable, V comparable] struct {
	mu            sync.Mutex
	ttl           time.Duration
	maxEntries    int
	maxKeyEntries int
	nextGen       uint64
	baseGen       uint64
	gen           map[K]uint64
	entries       map[K]cachedSetEntry[V]
	oversized     map[K]time.Time
	total         int
	sweptAt       time.Time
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

func (c *setCache[K, V]) effectiveMaxKey() int {
	if c.maxKeyEntries > 0 {
		return min(c.maxKeyEntries, c.effectiveMax())
	}
	return max(1, c.effectiveMax()/singleKeyCapDivisor)
}

func (c *setCache[K, V]) currentGenLocked(key K) uint64 {
	if c.gen != nil {
		if g, ok := c.gen[key]; ok {
			return g
		}
	}
	return c.baseGen
}

func (c *setCache[K, V]) bumpGenLocked(key K) {
	if c.gen == nil {
		c.gen = make(map[K]uint64)
	}
	c.nextGen++
	c.gen[key] = c.nextGen
}

func (c *setCache[K, V]) loadGen(key K) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.currentGenLocked(key)
}

func (c *setCache[K, V]) entryLocked(key K, now time.Time) (entry cachedSetEntry[V], gen uint64, cached, oversized bool) {
	ttl := c.effectiveTTL()
	gen = c.currentGenLocked(key)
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
	if len(c.gen) > maxIdleGenMapEntries {
		// Advance baseGen past all previously issued generations before pruning
		// idle keys so no in-flight loader can suffer an ABA generation match.
		c.nextGen++
		c.baseGen = c.nextGen
		for k := range c.gen {
			_, hasEntry := c.entries[k]
			_, hasOversized := c.oversized[k]
			if !hasEntry && !hasOversized {
				delete(c.gen, k)
			}
		}
	}
	c.sweptAt = now
}

func (c *setCache[K, V]) evictOldestLocked(needed int) {
	maxEntries := c.effectiveMax()
	for c.total+needed > maxEntries && len(c.entries) > 0 {
		var oldestKey K
		var oldestAt time.Time
		first := true
		for k, entry := range c.entries {
			if first || entry.at.Before(oldestAt) {
				oldestKey = k
				oldestAt = entry.at
				first = false
			}
		}
		if first {
			break
		}
		c.total -= len(c.entries[oldestKey].members)
		delete(c.entries, oldestKey)
	}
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
	if c.currentGenLocked(key) != expectedGen {
		return
	}
	maxEntries := c.effectiveMax()
	maxKeyEntries := c.effectiveMaxKey()
	if c.entries != nil {
		if prev, exists := c.entries[key]; exists {
			c.total -= len(prev.members)
			delete(c.entries, key)
		}
	}
	if len(members) > maxKeyEntries {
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
			c.evictOldestLocked(len(members))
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
	c.bumpGenLocked(key)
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
	maxKeyEntries := c.effectiveMaxKey()
	if len(entry.members)+1 > maxKeyEntries {
		c.total -= len(entry.members)
		delete(c.entries, key)
		if c.oversized == nil {
			c.oversized = make(map[K]time.Time)
		}
		c.oversized[key] = now
		return
	}
	if c.total+1 > maxEntries {
		c.sweepExpiredLocked(now)
		if c.total+1 > maxEntries {
			// Evict oldest other entries first; only drop this key if it still
			// cannot fit.
			c.evictOldestLocked(1)
		}
		if _, stillPresent := c.entries[key]; !stillPresent {
			return
		}
		if c.total+1 > maxEntries {
			c.total -= len(entry.members)
			delete(c.entries, key)
			return
		}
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
	c.bumpGenLocked(key)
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
	if c.currentGenLocked(key) != expectedGen {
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
	c.bumpGenLocked(key)
	if c.entries != nil {
		if prev, exists := c.entries[key]; exists {
			c.total -= len(prev.members)
			delete(c.entries, key)
		}
	}
	delete(c.oversized, key)
}
