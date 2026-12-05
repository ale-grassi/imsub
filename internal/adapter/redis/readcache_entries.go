package redis

import (
	"cmp"
	"maps"
	"slices"
	"time"
)

const (
	// TTL for auxiliary single-value and bounded lookup caches.
	auxCacheTTL = 6 * time.Hour

	maxCachedGraceDueEntries   = 20_000
	maxCachedTwitchToTgEntries = 10_000
)

type cachedTwitchToTgEntry struct {
	telegramUserID int64
	at             time.Time
}

type graceDuePair struct {
	id      string
	dueUnix int64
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

func (c *readCache) dueGraceIDs(now time.Time, limit int64) (ids []string, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.graceDueSet {
		return nil, c.graceDueGen, false
	}
	if c.clock().Sub(c.graceDueAt) >= auxCacheTTL {
		c.graceDue = nil
		c.graceDueSet = false
		return nil, c.graceDueGen, false
	}
	cutoff := now.UTC().Unix()
	due := make([]graceDuePair, 0, len(c.graceDue))
	for id, dueUnix := range c.graceDue {
		if dueUnix <= cutoff {
			due = append(due, graceDuePair{id: id, dueUnix: dueUnix})
		}
	}
	if len(due) == 0 {
		return nil, c.graceDueGen, true
	}
	slices.SortFunc(due, func(a, b graceDuePair) int {
		if d := cmp.Compare(a.dueUnix, b.dueUnix); d != 0 {
			return d
		}
		return cmp.Compare(a.id, b.id)
	})
	if limit > 0 && int64(len(due)) > limit {
		due = due[:limit]
	}
	ids = make([]string, len(due))
	for i, item := range due {
		ids[i] = item.id
	}
	return ids, c.graceDueGen, true
}

func (c *readCache) hasGraceDue(jobID string) (present, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.graceDueSet {
		return false, false
	}
	if c.clock().Sub(c.graceDueAt) >= auxCacheTTL {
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
	if len(entries) > maxCachedGraceDueEntries {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.graceDueGen != gen {
		return
	}
	var cloned map[string]int64
	if len(entries) > 0 {
		cloned = maps.Clone(entries)
	}
	c.graceDue = cloned
	c.graceDueAt = c.clock()
	c.graceDueSet = true
}

func (c *readCache) upsertGraceDue(jobID string, dueUnix int64) {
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
	if _, exists := c.graceDue[jobID]; !exists && len(c.graceDue) >= maxCachedGraceDueEntries {
		c.graceDue = nil
		c.graceDueSet = false
		return
	}
	if c.graceDue == nil {
		c.graceDue = make(map[string]int64, 1)
	}
	c.graceDue[jobID] = dueUnix
}

func (c *readCache) removeGraceDue(jobID string) {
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
	delete(c.graceDue, jobID)
}

func (c *readCache) invalidateGraceDue() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.graceDueGen++
	c.graceDue = nil
	c.graceDueSet = false
}

func (c *readCache) cachedTwitchToTg(twitchUserID string) (telegramUserID int64, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.twitchToTg != nil {
		if entry, exists := c.twitchToTg[twitchUserID]; exists {
			if c.clock().Sub(entry.at) < auxCacheTTL {
				return entry.telegramUserID, c.twitchToTgGen, true
			}
			delete(c.twitchToTg, twitchUserID)
		}
	}
	return 0, c.twitchToTgGen, false
}

func (c *readCache) twitchToTgLoadGen() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.twitchToTgGen
}

func (c *readCache) storeTwitchToTg(gen uint64, twitchUserID string, telegramUserID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.twitchToTgGen != gen {
		return
	}
	now := c.clock()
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

func (c *readCache) invalidateTwitchToTg(twitchUserID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.twitchToTgGen++
	if c.twitchToTg != nil {
		delete(c.twitchToTg, twitchUserID)
	}
}
