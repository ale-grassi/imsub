package redis

import (
	"imsub/internal/platform/clock"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"imsub/internal/core"

	"golang.org/x/sync/singleflight"
)

const (
	// Cache TTL bounding staleness from writers outside this process (e.g.
	// imsub-admin restoring a backup into a live instance). In-process writes
	// invalidate immediately via the command hook, so the TTL is a backstop, not
	// the consistency mechanism. Operators restoring a backup into a live
	// instance should restart the app so in-process caches drop immediately.
	readCacheTTL = 6 * time.Hour

	// Positive UserIdentity cache TTL. Only found identities are cached;
	// unlinked lookups always hit Redis so a freshly linked user is never
	// misclassified as unlinked.
	userIdentityCacheTTL    = 6 * time.Hour
	maxCachedUserIdentities = 10_000

	// Per-group ManagedMemberTag cache TTL. Writes to
	// imsub:group:member_tags:<chatID> or imsub:group:member_tag:<chatID>:*
	// invalidate the affected group immediately.
	memberTagsCacheTTL        = 6 * time.Hour
	maxCachedMemberTagEntries = 20_000

	// Per-creator subscriber-set digest TTL. Any mutation to
	// imsub:creator:subscribers:<creatorID> invalidates the digest immediately
	// via the command hook; the 6h backstop still forces a periodic full write
	// and LastSyncAt heartbeat.
	subscriberDigestTTL   = 6 * time.Hour
	cacheSweepMinInterval = 1 * time.Minute
)

type cachedSubscriberDigest struct {
	digest [32]byte
	at     time.Time
}

type cachedUserIdentityEntry struct {
	identity core.UserIdentity
	at       time.Time
}

type cachedMemberTagList struct {
	items []core.ManagedMemberTag
	at    time.Time
}

// readCache holds in-process copies of managed groups, creators, positive
// user identities, and per-group managed member tags. Serving them from memory
// eliminates repetitive SMEMBERS/HGETALL loops across periodic jobs and message
// paths. Correct while a single instance owns all writes (same assumption as
// backup dirty-tracking dedup).
type readCache struct {
	mu sync.Mutex

	groupsGen  uint64
	groups     []core.ManagedGroup
	groupsAt   time.Time
	groupsSet  bool
	creatorGen uint64
	creators   []core.Creator
	creatorsAt time.Time
	creatorSet bool

	userGen      uint64
	users        map[int64]cachedUserIdentityEntry
	usersSweptAt time.Time

	memberTagsGen     uint64
	memberTags        map[int64]cachedMemberTagList
	memberTagsCount   int
	memberTagsSweptAt time.Time

	subDigestGen map[string]uint64
	subDigests   map[string]cachedSubscriberDigest

	usersCountGen uint64
	usersCount    int
	usersCountAt  time.Time
	usersCountSet bool

	pendingCleanupGen uint64
	pendingCleanupIDs []string
	pendingCleanupAt  time.Time
	pendingCleanupSet bool

	graceDueGen         uint64
	graceDue            map[string]int64
	graceDueAt          time.Time
	graceDueSet         bool
	graceDueOversizedAt time.Time
	graceDueMaxEntries  int

	twitchToTgGen        uint64
	twitchToTg           map[string]cachedTwitchToTgEntry
	twitchToTgSweptAt    time.Time
	twitchToTgNeg        map[string]time.Time
	twitchToTgNegSweptAt time.Time

	trackedMembers     setCache[int64, int64]
	untrackedMembers   setCache[int64, int64]
	creatorSubscribers setCache[string, string]
	creatorBlocked     setCache[string, string]

	writeLocks stripedLocks
	loadFlight singleflight.Group

	now func() time.Time
}

func (c *readCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return clock.Now()
}

// cachedGroups returns the cached group list and the generation to use when
// storing a fresh load; ok is false on miss or expiry.
func (c *readCache) cachedGroups() (groups []core.ManagedGroup, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.groupsSet && c.clock().Sub(c.groupsAt) < readCacheTTL {
		return c.groups, c.groupsGen, true
	}
	return nil, c.groupsGen, false
}

// storeGroups records a freshly loaded group list unless an invalidation
// happened since the load started (generation mismatch).
func (c *readCache) storeGroups(gen uint64, groups []core.ManagedGroup) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.groupsGen != gen {
		return
	}
	c.groups = groups
	c.groupsAt = c.clock()
	c.groupsSet = true
}

func (c *readCache) invalidateGroups() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.groupsGen++
	c.groups = nil
	c.groupsSet = false
}

func (c *readCache) cachedCreators() (creators []core.Creator, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.creatorSet && c.clock().Sub(c.creatorsAt) < readCacheTTL {
		return c.creators, c.creatorGen, true
	}
	return nil, c.creatorGen, false
}

func (c *readCache) storeCreators(gen uint64, creators []core.Creator) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.creatorGen != gen {
		return
	}
	c.creators = creators
	c.creatorsAt = c.clock()
	c.creatorSet = true
}

func (c *readCache) invalidateCreators() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.creatorGen++
	c.creators = nil
	c.creatorSet = false
}

// patchCreator applies a copy-on-write field update to a cached creator when
// the creator cache is populated and fresh. If the cache is cold, expired, or
// does not contain creatorID, it invalidates and bumps creatorGen so no
// concurrent loader can overwrite the newer write with a stale snapshot.
func (c *readCache) patchCreator(creatorID string, patch func(*core.Creator)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.creatorSet || c.clock().Sub(c.creatorsAt) >= readCacheTTL {
		c.creatorGen++
		c.creators = nil
		c.creatorSet = false
		return
	}
	idx := -1
	for i := range c.creators {
		if c.creators[i].ID == creatorID {
			idx = i
			break
		}
	}
	if idx < 0 {
		c.creatorGen++
		c.creators = nil
		c.creatorSet = false
		return
	}
	// Bump creatorGen on successful patch as well so any concurrent loader
	// that read pre-HSET data from Redis cannot overwrite the patched snapshot.
	updated := slices.Clone(c.creators)
	patch(&updated[idx])
	c.creators = updated
	c.creatorGen++
}

func (c *readCache) cachedUserIdentity(telegramUserID int64) (identity core.UserIdentity, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.users != nil {
		if entry, exists := c.users[telegramUserID]; exists {
			if c.clock().Sub(entry.at) < userIdentityCacheTTL {
				return entry.identity, c.userGen, true
			}
			delete(c.users, telegramUserID)
		}
	}
	return core.UserIdentity{}, c.userGen, false
}

func (c *readCache) storeUserIdentity(gen uint64, identity core.UserIdentity) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.userGen != gen {
		return
	}
	now := c.clock()
	if c.users == nil {
		c.users = make(map[int64]cachedUserIdentityEntry)
	}
	if _, exists := c.users[identity.TelegramUserID]; !exists && len(c.users) >= maxCachedUserIdentities {
		// Evict expired entries at most once per minute to avoid repeated full
		// scans under the lock; if still at cap, clear the map to stay bounded.
		if c.usersSweptAt.IsZero() || now.Sub(c.usersSweptAt) >= cacheSweepMinInterval {
			for uid, entry := range c.users {
				if now.Sub(entry.at) >= userIdentityCacheTTL {
					delete(c.users, uid)
				}
			}
			c.usersSweptAt = now
		}
		if len(c.users) >= maxCachedUserIdentities {
			clear(c.users)
		}
	}
	c.users[identity.TelegramUserID] = cachedUserIdentityEntry{
		identity: identity,
		at:       now,
	}
}

func (c *readCache) invalidateUserIdentity(telegramUserID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.userGen++
	if c.users != nil {
		delete(c.users, telegramUserID)
	}
}

func (c *readCache) cachedMemberTags(chatID int64) (items []core.ManagedMemberTag, gen uint64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.memberTags != nil {
		if entry, exists := c.memberTags[chatID]; exists {
			if c.clock().Sub(entry.at) < memberTagsCacheTTL {
				return slices.Clone(entry.items), c.memberTagsGen, true
			}
			c.memberTagsCount -= len(entry.items)
			delete(c.memberTags, chatID)
		}
	}
	return nil, c.memberTagsGen, false
}

func (c *readCache) storeMemberTags(gen uint64, chatID int64, items []core.ManagedMemberTag) {
	if len(items) > maxCachedMemberTagEntries {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.memberTagsGen != gen {
		return
	}
	now := c.clock()
	if c.memberTags == nil {
		c.memberTags = make(map[int64]cachedMemberTagList)
	}
	if prev, exists := c.memberTags[chatID]; exists {
		c.memberTagsCount -= len(prev.items)
		delete(c.memberTags, chatID)
	}
	if c.memberTagsCount+len(items) > maxCachedMemberTagEntries {
		if c.memberTagsSweptAt.IsZero() || now.Sub(c.memberTagsSweptAt) >= cacheSweepMinInterval {
			for id, entry := range c.memberTags {
				if now.Sub(entry.at) >= memberTagsCacheTTL {
					c.memberTagsCount -= len(entry.items)
					delete(c.memberTags, id)
				}
			}
			c.memberTagsSweptAt = now
		}
		if c.memberTagsCount+len(items) > maxCachedMemberTagEntries {
			clear(c.memberTags)
			c.memberTagsCount = 0
		}
	}
	cloned := slices.Clone(items)
	c.memberTags[chatID] = cachedMemberTagList{
		items: cloned,
		at:    now,
	}
	c.memberTagsCount += len(cloned)
}

func (c *readCache) invalidateMemberTags(chatID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memberTagsGen++
	if c.memberTags != nil {
		if prev, exists := c.memberTags[chatID]; exists {
			c.memberTagsCount -= len(prev.items)
			delete(c.memberTags, chatID)
		}
	}
}

// upsertMemberTag applies a copy-on-write single-member update to a warm group
// tag cache entry while bumping memberTagsGen so concurrent cold loaders
// cannot overwrite the newer mutation.
func (c *readCache) upsertMemberTag(item core.ManagedMemberTag) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memberTagsGen++
	if c.memberTags == nil {
		return
	}
	entry, exists := c.memberTags[item.ChatID]
	if !exists {
		return
	}
	if c.clock().Sub(entry.at) >= memberTagsCacheTTL {
		c.memberTagsCount -= len(entry.items)
		delete(c.memberTags, item.ChatID)
		return
	}
	updated := slices.Clone(entry.items)
	idx := -1
	for i := range updated {
		if updated[i].TelegramUserID == item.TelegramUserID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		updated[idx] = item
	} else {
		if c.memberTagsCount+1 > maxCachedMemberTagEntries {
			c.memberTagsCount -= len(entry.items)
			delete(c.memberTags, item.ChatID)
			return
		}
		updated = append(updated, item)
		c.memberTagsCount++
	}
	c.memberTags[item.ChatID] = cachedMemberTagList{
		items: updated,
		at:    entry.at,
	}
}

// removeMemberTag removes one member from a warm group tag cache entry while
// bumping memberTagsGen so concurrent cold loaders cannot reintroduce it.
func (c *readCache) removeMemberTag(chatID, telegramUserID int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.memberTagsGen++
	if c.memberTags == nil {
		return
	}
	entry, exists := c.memberTags[chatID]
	if !exists {
		return
	}
	if c.clock().Sub(entry.at) >= memberTagsCacheTTL {
		c.memberTagsCount -= len(entry.items)
		delete(c.memberTags, chatID)
		return
	}
	idx := -1
	for i := range entry.items {
		if entry.items[i].TelegramUserID == telegramUserID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return
	}
	updated := slices.Delete(slices.Clone(entry.items), idx, idx+1)
	c.memberTagsCount--
	c.memberTags[chatID] = cachedMemberTagList{
		items: updated,
		at:    entry.at,
	}
}

func (c *readCache) subscriberDigestGen(creatorID string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subDigestGen == nil {
		return 0
	}
	return c.subDigestGen[creatorID]
}

func (c *readCache) matchesSubscriberDigest(creatorID string, startGen uint64, digest [32]byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	var currentGen uint64
	if c.subDigestGen != nil {
		currentGen = c.subDigestGen[creatorID]
	}
	if currentGen != startGen || c.subDigests == nil {
		return false
	}
	entry, exists := c.subDigests[creatorID]
	if !exists {
		return false
	}
	if c.clock().Sub(entry.at) >= subscriberDigestTTL {
		delete(c.subDigests, creatorID)
		return false
	}
	return entry.digest == digest
}

func (c *readCache) storeSubscriberDigest(expectedGen uint64, creatorID string, digest [32]byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var currentGen uint64
	if c.subDigestGen != nil {
		currentGen = c.subDigestGen[creatorID]
	}
	if currentGen != expectedGen {
		return
	}
	if c.subDigestGen == nil {
		c.subDigestGen = make(map[string]uint64)
	}
	if c.subDigests == nil {
		c.subDigests = make(map[string]cachedSubscriberDigest)
	}
	c.subDigests[creatorID] = cachedSubscriberDigest{
		digest: digest,
		at:     c.clock(),
	}
	c.subDigestGen[creatorID] = currentGen + 1
}

func (c *readCache) invalidateSubscriberDigest(creatorID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subDigestGen == nil {
		c.subDigestGen = make(map[string]uint64)
	}
	c.subDigestGen[creatorID]++
	if c.subDigests != nil {
		delete(c.subDigests, creatorID)
	}
}

// invalidateReadCacheKeys drops cached entries whose source keys were mutated.
// Called from the command hook for every successful write, including ones
// with backup tracking skipped (e.g. RESTORE during a backup load).
func (s *Store) invalidateReadCacheKeys(keys []string) {
	for _, key := range keys {
		if key == keyManagedGroupsSet() || isManagedGroupHashKey(key) {
			s.reads.invalidateGroups()
		}
		if key == keyCreatorsSet() || isCreatorHashKey(key) {
			s.reads.invalidateCreators()
		}
		if telegramUserID, ok := parseUserIdentityHashKey(key); ok {
			s.reads.invalidateUserIdentity(telegramUserID)
		}
		if chatID, ok := parseManagedMemberTagChatID(key); ok {
			s.reads.invalidateMemberTags(chatID)
		}
		if creatorID, ok := parseCreatorSubscribersKey(key); ok {
			s.reads.invalidateSubscriberDigest(creatorID)
			s.reads.creatorSubscribers.invalidate(creatorID)
		}
		if creatorID, ok := parseCreatorBlockedKey(key); ok {
			s.reads.creatorBlocked.invalidate(creatorID)
		}
		if chatID, ok := parseTrackedGroupMembersKey(key); ok {
			s.reads.trackedMembers.invalidate(chatID)
		}
		if chatID, ok := parseUntrackedGroupMembersKey(key); ok {
			s.reads.untrackedMembers.invalidate(chatID)
		}
		if key == keyPendingMemberCleanupJobs() {
			s.reads.invalidatePendingCleanupIDs()
		}
		if key == keySubscriptionEndGraceDue() {
			s.reads.invalidateGraceDue()
		}
		if key == keyUsersSet() {
			s.reads.invalidateUsersCount()
		}
		if twitchUserID, ok := parseTwitchToTelegramKey(key); ok {
			s.reads.invalidateTwitchToTg(twitchUserID)
		}
	}
}

// isManagedGroupHashKey reports whether key is a managed-group hash
// ("imsub:group:<chatID>"), excluding the sibling namespaces such as
// "imsub:group:tracked:<chatID>" whose remainder contains further segments.
func isManagedGroupHashKey(key string) bool {
	rest, ok := strings.CutPrefix(key, "imsub:group:")
	return ok && rest != "" && !strings.Contains(rest, ":")
}

// isCreatorHashKey reports whether key is a creator hash
// ("imsub:creator:<id>"), excluding "imsub:creator:subscribers:<id>" and
// friends whose remainder contains further segments.
func isCreatorHashKey(key string) bool {
	rest, ok := strings.CutPrefix(key, "imsub:creator:")
	return ok && rest != "" && !strings.Contains(rest, ":")
}

// parseUserIdentityHashKey parses the Telegram user ID from a user identity
// hash key ("imsub:user:<tgID>"), excluding sibling namespaces such as
// "imsub:user:groups:tracked:<tgID>".
func parseUserIdentityHashKey(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, "imsub:user:")
	if !ok || rest == "" || strings.Contains(rest, ":") {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// parseCreatorSubscribersKey extracts the creator ID from a live subscriber set
// key ("imsub:creator:subscribers:<creatorID>"), excluding temporary dump keys
// such as "imsub:creator:subscribers:<creatorID>:tmp:<ts>".
func parseCreatorSubscribersKey(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, "imsub:creator:subscribers:")
	if !ok || rest == "" || strings.Contains(rest, ":") {
		return "", false
	}
	return rest, true
}

// parseCreatorBlockedKey extracts the creator ID from a live blocklist set key
// ("imsub:creator:blocked:<creatorID>"), excluding temporary dump keys.
func parseCreatorBlockedKey(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, "imsub:creator:blocked:")
	if !ok || rest == "" || strings.Contains(rest, ":") {
		return "", false
	}
	return rest, true
}

func parseTrackedGroupMembersKey(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, "imsub:group:tracked:")
	if !ok || rest == "" || strings.Contains(rest, ":") {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil
}

func parseUntrackedGroupMembersKey(key string) (int64, bool) {
	rest, ok := strings.CutPrefix(key, "imsub:group:untracked:")
	if !ok || rest == "" || strings.Contains(rest, ":") {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil
}

func parseTwitchToTelegramKey(key string) (string, bool) {
	rest, ok := strings.CutPrefix(key, "imsub:twitch_to_tg:")
	if !ok || rest == "" || strings.Contains(rest, ":") {
		return "", false
	}
	return rest, true
}

// parseManagedMemberTagChatID extracts the chat ID from either a group tag set
// key ("imsub:group:member_tags:<chatID>") or an individual tag hash key
// ("imsub:group:member_tag:<chatID>:<tgID>").
func parseManagedMemberTagChatID(key string) (int64, bool) {
	if rest, ok := strings.CutPrefix(key, "imsub:group:member_tags:"); ok {
		id, err := strconv.ParseInt(rest, 10, 64)
		return id, err == nil
	}
	if rest, ok := strings.CutPrefix(key, "imsub:group:member_tag:"); ok {
		chatStr, _, found := strings.Cut(rest, ":")
		if !found {
			return 0, false
		}
		id, err := strconv.ParseInt(chatStr, 10, 64)
		return id, err == nil
	}
	return 0, false
}
