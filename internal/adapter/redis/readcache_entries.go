package redis

import (
	"maps"
	"slices"
	"strings"
	"time"
)

const (
	// TTL for auxiliary single-value and bounded lookup caches.
	auxCacheTTL = 6 * time.Hour
	// Shorter TTL for negative twitch_to_tg lookups (unlinked Twitch users);
	// writes to imsub:twitch_to_tg:<id> still invalidate immediately.
	twitchToTgNegativeCacheTTL = 10 * time.Minute

	maxCachedGraceDueEntries      = 20_000
	maxCachedTwitchToTgEntries    = 10_000
	maxCachedTwitchToTgNegEntries = 2_000
)

type cachedTwitchToTgEntry struct {
	telegramUserID int64
	at             time.Time
}

type graceDuePair struct {
	id      string
	dueUnix int64
}

func (c *readCache) effectiveMaxGraceDue() int {
	if c.graceDueMaxEntries > 0 {
		return c.graceDueMaxEntries
	}
	return maxCachedGraceDueEntries
}

func (c *readCache) cachedUsersCount() (count int, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.usersCountSet && c.clock().Sub(c.usersCountAt) < auxCacheTTL {
		return c.usersCount, c.usersCountGen, true
	}
	return 0, c.usersCountGen, false
}

func (c *readCache) storeUsersCount(gen uint64, count int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.usersCountGen != gen {
		return
	}
	c.usersCount = count
	c.usersCountAt = c.clock()
	c.usersCountSet = true
}

func (c *readCache) invalidateUsersCount() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.usersCountGen++
	c.usersCount = 0
	c.usersCountSet = false
}

func (c *readCache) cachedPendingCleanupIDs() (ids []string, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pendingCleanupSet && c.clock().Sub(c.pendingCleanupAt) < auxCacheTTL {
		return slices.Clone(c.pendingCleanupIDs), c.pendingCleanupGen, true
	}
	return nil, c.pendingCleanupGen, false
}

func (c *readCache) storePendingCleanupIDs(gen uint64, ids []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pendingCleanupGen != gen {
		return
	}
	c.pendingCleanupIDs = slices.Clone(ids)
	c.pendingCleanupAt = c.clock()
	c.pendingCleanupSet = true
}

func (c *readCache) invalidatePendingCleanupIDs() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pendingCleanupGen++
	c.pendingCleanupIDs = nil
	c.pendingCleanupSet = false
}

func (c *readCache) graceDueOversizedLocked(now time.Time) bool {
	if c.graceDueOversizedAt.IsZero() {
		return false
	}
	if now.Sub(c.graceDueOversizedAt) < auxCacheTTL {
		return true
	}
	c.graceDueOversizedAt = time.Time{}
	return false
}

func (c *readCache) dueGraceIDs(now time.Time, limit int64) (ids []string, gen uint64, ok, oversized bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clockNow := c.clock()
	if c.graceDueOversizedLocked(clockNow) {
		return nil, c.graceDueGen, false, true
	}
	if !c.graceDueSet {
		return nil, c.graceDueGen, false, false
	}
	if clockNow.Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return nil, c.graceDueGen, false, false
	}
	return selectDueGraceIDs(c.graceDue, now, limit), c.graceDueGen, true, false
}

// graceDueUnix returns the latest due timestamp among cached due-set entries
// matching canonical ("<creatorID>:<twitchUserID>") or any legacy suffixed
// form ("<creatorID>:<twitchUserID>:<grace>").
func (c *readCache) graceDueUnix(canonical string) (dueUnix int64, present, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clockNow := c.clock()
	if c.graceDueOversizedLocked(clockNow) || !c.graceDueSet {
		return 0, false, false
	}
	if clockNow.Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return 0, false, false
	}
	legacyPrefix := canonical + ":"
	for id, due := range c.graceDue {
		if id == canonical || strings.HasPrefix(id, legacyPrefix) {
			if !present || due > dueUnix {
				dueUnix = due
				present = true
			}
		}
	}
	return dueUnix, present, true
}

// matchingGraceDueIDs returns all cached due-set member IDs matching canonical
// ("<creatorID>:<twitchUserID>") or any legacy suffixed form
// ("<creatorID>:<twitchUserID>:<grace>").
func (c *readCache) matchingGraceDueIDs(canonical string) (ids []string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clockNow := c.clock()
	if c.graceDueOversizedLocked(clockNow) || !c.graceDueSet {
		return nil, false
	}
	if clockNow.Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return nil, false
	}
	legacyPrefix := canonical + ":"
	for id := range c.graceDue {
		if id == canonical || strings.HasPrefix(id, legacyPrefix) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, true
}

// graceDueUnixForBucket returns the latest due timestamp among cached due-set
// entries that cover the given grace bucket: always checks the legacy unbucketed
// canonical ID, plus canonical+":"+grace when grace is non-empty.
func (c *readCache) graceDueUnixForBucket(canonical, grace string) (dueUnix int64, present, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clockNow := c.clock()
	if c.graceDueOversizedLocked(clockNow) || !c.graceDueSet {
		return 0, false, false
	}
	if clockNow.Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return 0, false, false
	}
	if due, found := c.graceDue[canonical]; found {
		dueUnix = due
		present = true
	}
	if grace != "" {
		if due, found := c.graceDue[canonical+":"+grace]; found {
			if !present || due > dueUnix {
				dueUnix = due
				present = true
			}
		}
	}
	return dueUnix, present, true
}

// matchingGraceDuePrefix returns all cached due-set member IDs matching prefix
// (e.g. "<creatorID>:").
func (c *readCache) matchingGraceDuePrefix(prefix string) (ids []string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clockNow := c.clock()
	if c.graceDueOversizedLocked(clockNow) || !c.graceDueSet {
		return nil, false
	}
	if clockNow.Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return nil, false
	}
	for id := range c.graceDue {
		if strings.HasPrefix(id, prefix) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, true
}

// hasExactGraceDueID reports whether the warm due-set cache contains jobID.
func (c *readCache) hasExactGraceDueID(jobID string) (present, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	clockNow := c.clock()
	if c.graceDueOversizedLocked(clockNow) || !c.graceDueSet {
		return false, false
	}
	if clockNow.Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return false, false
	}
	_, present = c.graceDue[jobID]
	return present, true
}

func (c *readCache) graceDueLoadGen() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.graceDueGen
}

func (c *readCache) storeGraceDue(gen uint64, entries map[string]int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.graceDueGen != gen {
		return
	}
	now := c.clock()
	if len(entries) > c.effectiveMaxGraceDue() {
		c.graceDue = nil
		c.graceDueSet = false
		c.graceDueOversizedAt = now
		return
	}
	c.graceDueOversizedAt = time.Time{}
	var cloned map[string]int64
	if len(entries) > 0 {
		cloned = maps.Clone(entries)
	}
	c.graceDue = cloned
	c.graceDueAt = now
	c.graceDueSet = true
}

func (c *readCache) upsertGraceDue(jobID string, dueUnix int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.graceDueGen++
	if !c.graceDueSet {
		return
	}
	now := c.clock()
	if now.Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return
	}
	if _, exists := c.graceDue[jobID]; !exists && len(c.graceDue) >= c.effectiveMaxGraceDue() {
		c.graceDue = nil
		c.graceDueSet = false
		c.graceDueOversizedAt = now
		return
	}
	if c.graceDue == nil {
		c.graceDue = make(map[string]int64, 1)
	}
	c.graceDue[jobID] = dueUnix
}

func (c *readCache) removeGraceDue(jobIDs ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.graceDueGen++
	if !c.graceDueSet {
		return
	}
	if c.clock().Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return
	}
	for _, jobID := range jobIDs {
		delete(c.graceDue, jobID)
	}
}

func (c *readCache) invalidateGraceDue() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.graceDueGen++
	c.graceDue = nil
	c.graceDueSet = false
	c.graceDueOversizedAt = time.Time{}
}

func (c *readCache) cachedTwitchToTg(twitchUserID string) (telegramUserID int64, found bool, gen uint64, cached bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.clock()
	if c.twitchToTg != nil {
		if entry, exists := c.twitchToTg[twitchUserID]; exists {
			if now.Sub(entry.at) < auxCacheTTL {
				return entry.telegramUserID, true, c.twitchToTgGen, true
			}
			delete(c.twitchToTg, twitchUserID)
		}
	}
	if c.twitchToTgNeg != nil {
		if at, exists := c.twitchToTgNeg[twitchUserID]; exists {
			if now.Sub(at) < twitchToTgNegativeCacheTTL {
				return 0, false, c.twitchToTgGen, true
			}
			delete(c.twitchToTgNeg, twitchUserID)
		}
	}
	return 0, false, c.twitchToTgGen, false
}

func (c *readCache) twitchToTgLoadGen() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.twitchToTgGen
}

func (c *readCache) storeTwitchToTgPositive(gen uint64, twitchUserID string, telegramUserID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.twitchToTgGen != gen {
		return
	}
	now := c.clock()
	if c.twitchToTgNeg != nil {
		delete(c.twitchToTgNeg, twitchUserID)
	}
	if c.twitchToTg == nil {
		c.twitchToTg = make(map[string]cachedTwitchToTgEntry)
	}
	if _, exists := c.twitchToTg[twitchUserID]; !exists && len(c.twitchToTg) >= maxCachedTwitchToTgEntries {
		if c.twitchToTgSweptAt.IsZero() || now.Sub(c.twitchToTgSweptAt) >= cacheSweepMinInterval {
			for id, entry := range c.twitchToTg {
				if now.Sub(entry.at) >= auxCacheTTL {
					delete(c.twitchToTg, id)
				}
			}
			c.twitchToTgSweptAt = now
		}
		if len(c.twitchToTg) >= maxCachedTwitchToTgEntries {
			clear(c.twitchToTg)
		}
	}
	c.twitchToTg[twitchUserID] = cachedTwitchToTgEntry{
		telegramUserID: telegramUserID,
		at:             now,
	}
}

func (c *readCache) storeTwitchToTgNegative(gen uint64, twitchUserID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.twitchToTgGen != gen {
		return
	}
	now := c.clock()
	if c.twitchToTgNeg == nil {
		c.twitchToTgNeg = make(map[string]time.Time)
	}
	if _, exists := c.twitchToTgNeg[twitchUserID]; !exists && len(c.twitchToTgNeg) >= maxCachedTwitchToTgNegEntries {
		if c.twitchToTgNegSweptAt.IsZero() || now.Sub(c.twitchToTgNegSweptAt) >= cacheSweepMinInterval {
			for id, at := range c.twitchToTgNeg {
				if now.Sub(at) >= twitchToTgNegativeCacheTTL {
					delete(c.twitchToTgNeg, id)
				}
			}
			c.twitchToTgNegSweptAt = now
		}
		if len(c.twitchToTgNeg) >= maxCachedTwitchToTgNegEntries {
			clear(c.twitchToTgNeg)
		}
	}
	c.twitchToTgNeg[twitchUserID] = now
}

func (c *readCache) invalidateTwitchToTg(twitchUserID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.twitchToTgGen++
	if c.twitchToTg != nil {
		delete(c.twitchToTg, twitchUserID)
	}
	if c.twitchToTgNeg != nil {
		delete(c.twitchToTgNeg, twitchUserID)
	}
}
