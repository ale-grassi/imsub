package redis

import (
	"context"
	"fmt"
	"imsub/internal/platform/clock"
	"maps"
	"slices"
	"strconv"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"

	"github.com/redis/go-redis/v9"
)

func parseGroupTime(raw string) time.Time {
	if raw == "" {
		return time.Time{}
	}
	ts, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}
	}
	return ts
}

// parseSubscriptionEndGraceOverride validates a group's raw stored grace
// override. Unlike parseSubscriptionEndGrace (used for the creator-wide
// default), an empty or unrecognized value stays empty, meaning "inherit the
// creator's default" rather than collapsing to SubscriptionEndGraceOff.
func parseSubscriptionEndGraceOverride(raw string) core.SubscriptionEndGrace {
	switch core.SubscriptionEndGrace(raw) {
	case core.SubscriptionEndGraceOff, core.SubscriptionEndGrace24h, core.SubscriptionEndGrace48h, core.SubscriptionEndGrace72h:
		return core.SubscriptionEndGrace(raw)
	default:
		return ""
	}
}

func (s *Store) parseManagedGroup(vals map[string]string, chatID int64) core.ManagedGroup {
	group := core.ManagedGroup{
		ChatID:                       chatID,
		CreatorID:                    vals["creator_id"],
		GroupName:                    vals["group_name"],
		Language:                     i18n.NormalizeLanguage(vals["language"]),
		Policy:                       core.GroupPolicy(vals["policy"]),
		MemberTagSyncEnabled:         vals["member_tag_sync_enabled"] == "1",
		AdminJoinAlertsDisabled:      vals["admin_join_alerts_disabled"] == "1",
		SubscriptionEndGraceOverride: parseSubscriptionEndGraceOverride(vals["subscription_end_grace_override"]),
		RegisteredAt:                 parseGroupTime(vals["registered_at"]),
		UpdatedAt:                    parseGroupTime(vals["updated_at"]),
	}
	if rawThreadID := vals["registration_thread_id"]; rawThreadID != "" {
		threadID, err := strconv.Atoi(rawThreadID)
		if err == nil && threadID > 0 {
			group.RegistrationThreadID = threadID
		}
	}
	if group.Policy == "" {
		group.Policy = core.GroupPolicyObserve
	}
	return group
}

// ManagedGroupByChatID returns the managed group for chatID, if present.
// A fresh read-cache copy of the full group list is authoritative for both
// hits and misses: every group hash is indexed in the managed-groups set.
func (s *Store) ManagedGroupByChatID(ctx context.Context, chatID int64) (core.ManagedGroup, bool, error) {
	if groups, _, ok := s.cachedGroupsObserved(ctx); ok {
		for _, group := range groups {
			if group.ChatID == chatID {
				return group, true, nil
			}
		}
		return core.ManagedGroup{}, false, nil
	}
	vals, err := s.rdb.HGetAll(ctx, keyManagedGroup(chatID)).Result()
	if err != nil {
		return core.ManagedGroup{}, false, fmt.Errorf("redis hgetall managed group: %w", err)
	}
	if len(vals) == 0 {
		return core.ManagedGroup{}, false, nil
	}
	return s.parseManagedGroup(vals, chatID), true, nil
}

// ListManagedGroupsByCreator returns all managed groups linked to creatorID.
func (s *Store) ListManagedGroupsByCreator(ctx context.Context, creatorID string) ([]core.ManagedGroup, error) {
	if groups, _, ok := s.cachedGroupsObserved(ctx); ok {
		out := make([]core.ManagedGroup, 0, len(groups))
		for _, group := range groups {
			if group.CreatorID == creatorID {
				out = append(out, group)
			}
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	}
	ids, err := s.rdb.SMembers(ctx, keyManagedGroupsByCreator(creatorID)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis smembers managed groups by creator: %w", err)
	}
	return s.loadManagedGroupsByRawIDs(ctx, ids, "ListManagedGroupsByCreator")
}

// ListManagedGroups returns all managed groups.
func (s *Store) ListManagedGroups(ctx context.Context) ([]core.ManagedGroup, error) {
	cached, gen, ok := s.cachedGroupsObserved(ctx)
	if ok {
		return slices.Clone(cached), nil
	}
	ids, err := s.rdb.SMembers(ctx, keyManagedGroupsSet()).Result()
	if err != nil {
		return nil, fmt.Errorf("redis smembers managed groups: %w", err)
	}
	groups, err := s.loadManagedGroupsByRawIDs(ctx, ids, "ListManagedGroups")
	if err != nil {
		return nil, err
	}
	s.reads.storeGroups(gen, slices.Clone(groups))
	return groups, nil
}

// cachedGroupsObserved consults the group read cache and records the outcome.
func (s *Store) cachedGroupsObserved(ctx context.Context) ([]core.ManagedGroup, uint64, bool) {
	groups, gen, ok := s.reads.cachedGroups()
	if ok {
		s.emitReadCache(ctx, "groups", "hit")
	} else {
		s.emitReadCache(ctx, "groups", "miss")
	}
	return groups, gen, ok
}

// loadManagedGroupsByRawIDs fetches group hashes for raw chat-ID set members
// in a single pipeline, skipping malformed IDs and missing groups.
func (s *Store) loadManagedGroupsByRawIDs(ctx context.Context, rawIDs []string, logContext string) ([]core.ManagedGroup, error) {
	chatIDs := make([]int64, 0, len(rawIDs))
	for _, raw := range rawIDs {
		chatID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil {
			s.log().Warn(logContext+" invalid chat id, skipping", "chat_id_raw", raw, "error", parseErr)
			continue
		}
		chatIDs = append(chatIDs, chatID)
	}
	if len(chatIDs) == 0 {
		return nil, nil
	}

	pipe := s.rdb.Pipeline()
	cmds := make([]*redis.MapStringStringCmd, len(chatIDs))
	for i, chatID := range chatIDs {
		cmds[i] = pipe.HGetAll(ctx, keyManagedGroup(chatID))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return nil, fmt.Errorf("redis exec load managed groups: %w", err)
	}

	out := make([]core.ManagedGroup, 0, len(chatIDs))
	for i, chatID := range chatIDs {
		vals, err := cmds[i].Result()
		if err != nil {
			return nil, fmt.Errorf("redis hgetall managed group: %w", err)
		}
		if len(vals) == 0 {
			continue
		}
		out = append(out, s.parseManagedGroup(vals, chatID))
	}
	return out, nil
}

// ListTrackedGroupIDsForUser returns tracked group chat IDs for telegramUserID.
func (s *Store) ListTrackedGroupIDsForUser(ctx context.Context, telegramUserID int64) ([]int64, error) {
	rawIDs, err := s.rdb.SMembers(ctx, keyUserTrackedGroups(telegramUserID)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis smembers user tracked groups: %w", err)
	}
	if len(rawIDs) == 0 {
		return nil, nil
	}
	out := make([]int64, 0, len(rawIDs))
	for _, raw := range rawIDs {
		chatID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil {
			s.log().Warn("ListTrackedGroupIDsForUser invalid chat id, skipping", "telegram_user_id", telegramUserID, "chat_id_raw", raw, "error", parseErr)
			continue
		}
		out = append(out, chatID)
	}
	return out, nil
}

// ListTrackedGroupMemberIDs returns tracked Telegram user IDs for a managed group.
func (s *Store) ListTrackedGroupMemberIDs(ctx context.Context, chatID int64) ([]int64, error) {
	items, gen, cached, _ := s.reads.trackedMembers.list(chatID, s.reads.clock())
	if cached {
		s.emitReadCache(ctx, "tracked_members", "hit")
		return items, nil
	}
	s.emitReadCache(ctx, "tracked_members", "miss")
	set, err := s.loadTrackedGroupMembersSet(ctx, chatID, gen)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		return nil, nil
	}
	out := make([]int64, 0, len(set))
	for telegramUserID := range set {
		out = append(out, telegramUserID)
	}
	return out, nil
}

// UpsertManagedGroup creates or updates a managed group record and its indices.
func (s *Store) UpsertManagedGroup(ctx context.Context, group core.ManagedGroup) error {
	if group.Policy == "" {
		group.Policy = core.GroupPolicyObserve
	}
	group.Language = i18n.NormalizeLanguage(group.Language)
	now := clock.Now()
	if group.RegisteredAt.IsZero() {
		group.RegisteredAt = now
	}
	group.UpdatedAt = now

	existing, ok, err := s.ManagedGroupByChatID(ctx, group.ChatID)
	if err != nil {
		return err
	}

	fields := map[string]string{
		"chat_id":                         strconv.FormatInt(group.ChatID, 10),
		"creator_id":                      group.CreatorID,
		"group_name":                      group.GroupName,
		"language":                        group.Language,
		"policy":                          string(group.Policy),
		"member_tag_sync_enabled":         "0",
		"admin_join_alerts_disabled":      "0",
		"subscription_end_grace_override": string(parseSubscriptionEndGraceOverride(string(group.SubscriptionEndGraceOverride))),
		"registered_at":                   group.RegisteredAt.UTC().Format(time.RFC3339),
		"updated_at":                      group.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if group.MemberTagSyncEnabled {
		fields["member_tag_sync_enabled"] = "1"
	}
	if group.AdminJoinAlertsDisabled {
		fields["admin_join_alerts_disabled"] = "1"
	}
	if group.RegistrationThreadID > 0 {
		fields["registration_thread_id"] = strconv.Itoa(group.RegistrationThreadID)
	}

	pipe := s.rdb.TxPipeline()
	pipe.HSet(ctx, keyManagedGroup(group.ChatID), fields)
	pipe.SAdd(ctx, keyManagedGroupsSet(), strconv.FormatInt(group.ChatID, 10))
	pipe.SAdd(ctx, keyManagedGroupsByCreator(group.CreatorID), strconv.FormatInt(group.ChatID, 10))
	if ok && existing.CreatorID != "" && existing.CreatorID != group.CreatorID {
		pipe.SRem(ctx, keyManagedGroupsByCreator(existing.CreatorID), strconv.FormatInt(group.ChatID, 10))
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec upsert managed group: %w", err)
	}
	return nil
}

// UpdateManagedGroupMemberTagSyncEnabled updates only the member-tag sync flag for a managed group.
func (s *Store) UpdateManagedGroupMemberTagSyncEnabled(ctx context.Context, chatID int64, enabled bool) error {
	rawEnabled := "0"
	if enabled {
		rawEnabled = "1"
	}
	fields := map[string]string{
		"member_tag_sync_enabled": rawEnabled,
		"updated_at":              clock.Now().Format(time.RFC3339),
	}
	if err := s.rdb.HSet(ctx, keyManagedGroup(chatID), fields).Err(); err != nil {
		return fmt.Errorf("redis hset managed group member tag sync enabled: %w", err)
	}
	return nil
}

// UpdateManagedGroupAdminJoinAlertsDisabled updates only the admin-join-alerts flag for a managed group.
func (s *Store) UpdateManagedGroupAdminJoinAlertsDisabled(ctx context.Context, chatID int64, disabled bool) error {
	rawDisabled := "0"
	if disabled {
		rawDisabled = "1"
	}
	fields := map[string]string{
		"admin_join_alerts_disabled": rawDisabled,
		"updated_at":                 clock.Now().Format(time.RFC3339),
	}
	if err := s.rdb.HSet(ctx, keyManagedGroup(chatID), fields).Err(); err != nil {
		return fmt.Errorf("redis hset managed group admin join alerts disabled: %w", err)
	}
	return nil
}

// DeleteManagedGroup removes a managed group, its tracked/untracked indices,
// and all per-member metadata and managed tag hashes belonging to the group.
func (s *Store) DeleteManagedGroup(ctx context.Context, chatID int64) error {
	group, ok, err := s.ManagedGroupByChatID(ctx, chatID)
	if err != nil {
		return err
	}
	if !ok {
		return nil
	}

	unlock := s.reads.writeLocks.lockInt64(writeLockGroupMembership, chatID)
	defer unlock()

	readPipe := s.rdb.Pipeline()
	trackedCmd := readPipe.SMembers(ctx, keyTrackedGroupMembers(chatID))
	untrackedCmd := readPipe.SMembers(ctx, keyUntrackedGroupMembers(chatID))
	taggedCmd := readPipe.SMembers(ctx, keyManagedMemberTags(chatID))
	if _, err := readPipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec list members for group delete: %w", err)
	}
	tracked, err := trackedCmd.Result()
	if err != nil {
		return fmt.Errorf("redis smembers tracked group members: %w", err)
	}
	untracked, err := untrackedCmd.Result()
	if err != nil {
		return fmt.Errorf("redis smembers untracked group members: %w", err)
	}
	tagged, err := taggedCmd.Result()
	if err != nil {
		return fmt.Errorf("redis smembers managed member tags: %w", err)
	}

	chatStr := strconv.FormatInt(chatID, 10)
	pipe := s.rdb.TxPipeline()
	metaKeysSet := make(map[string]struct{}, len(tracked)+len(untracked))
	for _, raw := range tracked {
		tgID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil {
			s.log().Warn("DeleteManagedGroup invalid tracked user id, skipping reverse-index cleanup", "chat_id", chatID, "telegram_user_id_raw", raw, "error", parseErr)
			continue
		}
		pipe.SRem(ctx, keyUserTrackedGroups(tgID), chatStr)
		metaKeysSet[keyTrackedGroupMemberMeta(chatID, tgID)] = struct{}{}
	}
	for _, raw := range untracked {
		tgID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil {
			s.log().Warn("DeleteManagedGroup invalid untracked user id, skipping meta cleanup", "chat_id", chatID, "telegram_user_id_raw", raw, "error", parseErr)
			continue
		}
		metaKeysSet[keyTrackedGroupMemberMeta(chatID, tgID)] = struct{}{}
	}

	keysToDel := make([]string, 0, len(metaKeysSet)+len(tagged)+4)
	for key := range metaKeysSet {
		keysToDel = append(keysToDel, key)
	}
	for _, raw := range tagged {
		tgID, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil {
			s.log().Warn("DeleteManagedGroup invalid tagged user id, skipping tag cleanup", "chat_id", chatID, "telegram_user_id_raw", raw, "error", parseErr)
			continue
		}
		keysToDel = append(keysToDel, keyManagedMemberTag(chatID, tgID))
	}
	keysToDel = append(keysToDel,
		keyManagedGroup(chatID),
		keyTrackedGroupMembers(chatID),
		keyUntrackedGroupMembers(chatID),
		keyManagedMemberTags(chatID),
	)
	for start := 0; start < len(keysToDel); start += blocklistBatchSize {
		end := min(start+blocklistBatchSize, len(keysToDel))
		pipe.Del(ctx, keysToDel[start:end]...)
	}
	pipe.SRem(ctx, keyManagedGroupsSet(), chatStr)
	pipe.SRem(ctx, keyManagedGroupsByCreator(group.CreatorID), chatStr)
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec delete managed group: %w", err)
	}
	return nil
}

// MigrateManagedGroup atomically moves a managed group and all of its tracked,
// untracked, metadata, and member-tag indices from oldChatID to newChatID when
// Telegram upgrades a basic group to a supergroup (migrate_to_chat_id).
func (s *Store) MigrateManagedGroup(ctx context.Context, oldChatID, newChatID int64) (core.ManagedGroup, bool, error) {
	if oldChatID == 0 || newChatID == 0 || oldChatID == newChatID {
		return core.ManagedGroup{}, false, nil
	}
	unlock := s.reads.writeLocks.lockInt64s(
		stripeKey{namespace: writeLockGroupMembership, intKey: oldChatID},
		stripeKey{namespace: writeLockGroupMembership, intKey: newChatID},
		stripeKey{namespace: writeLockMemberTags, intKey: oldChatID},
		stripeKey{namespace: writeLockMemberTags, intKey: newChatID},
	)
	defer unlock()

	group, ok, err := s.ManagedGroupByChatID(ctx, oldChatID)
	if err != nil {
		return core.ManagedGroup{}, false, err
	}
	if !ok {
		return core.ManagedGroup{}, false, nil
	}

	readPipe := s.rdb.Pipeline()
	trackedCmd := readPipe.SMembers(ctx, keyTrackedGroupMembers(oldChatID))
	untrackedCmd := readPipe.SMembers(ctx, keyUntrackedGroupMembers(oldChatID))
	taggedCmd := readPipe.SMembers(ctx, keyManagedMemberTags(oldChatID))
	if _, err := readPipe.Exec(ctx); err != nil {
		return core.ManagedGroup{}, false, fmt.Errorf("redis exec read group members for migration: %w", err)
	}
	tracked, err := trackedCmd.Result()
	if err != nil {
		return core.ManagedGroup{}, false, fmt.Errorf("redis smembers tracked for migration: %w", err)
	}
	untracked, err := untrackedCmd.Result()
	if err != nil {
		return core.ManagedGroup{}, false, fmt.Errorf("redis smembers untracked for migration: %w", err)
	}
	tagged, err := taggedCmd.Result()
	if err != nil {
		return core.ManagedGroup{}, false, fmt.Errorf("redis smembers tagged for migration: %w", err)
	}

	metaIDs := make(map[int64]struct{}, len(tracked)+len(untracked))
	for _, raw := range tracked {
		if uid, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
			metaIDs[uid] = struct{}{}
		}
	}
	for _, raw := range untracked {
		if uid, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
			metaIDs[uid] = struct{}{}
		}
	}
	tagIDs := make([]int64, 0, len(tagged))
	for _, raw := range tagged {
		if uid, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
			tagIDs = append(tagIDs, uid)
		}
	}

	metaUIDs := make([]int64, 0, len(metaIDs))
	for uid := range metaIDs {
		metaUIDs = append(metaUIDs, uid)
	}
	metaVals := make(map[int64]map[string]string, len(metaUIDs))
	tagVals := make(map[int64]map[string]string, len(tagIDs))
	if len(metaUIDs) > 0 || len(tagIDs) > 0 {
		detailPipe := s.rdb.Pipeline()
		metaCmds := make([]*redis.MapStringStringCmd, len(metaUIDs))
		for i, uid := range metaUIDs {
			metaCmds[i] = detailPipe.HGetAll(ctx, keyTrackedGroupMemberMeta(oldChatID, uid))
		}
		tagCmds := make([]*redis.MapStringStringCmd, len(tagIDs))
		for i, uid := range tagIDs {
			tagCmds[i] = detailPipe.HGetAll(ctx, keyManagedMemberTag(oldChatID, uid))
		}
		if _, err := detailPipe.Exec(ctx); err != nil {
			return core.ManagedGroup{}, false, fmt.Errorf("redis exec read group metadata for migration: %w", err)
		}
		for i, uid := range metaUIDs {
			if vals, resErr := metaCmds[i].Result(); resErr == nil && len(vals) > 0 {
				metaVals[uid] = vals
			}
		}
		for i, uid := range tagIDs {
			if vals, resErr := tagCmds[i].Result(); resErr == nil && len(vals) > 0 {
				tagVals[uid] = vals
			}
		}
	}

	now := clock.Now()
	migrated := group
	migrated.ChatID = newChatID
	migrated.UpdatedAt = now

	fields := map[string]string{
		"chat_id":                         strconv.FormatInt(migrated.ChatID, 10),
		"creator_id":                      migrated.CreatorID,
		"group_name":                      migrated.GroupName,
		"language":                        i18n.NormalizeLanguage(migrated.Language),
		"policy":                          string(migrated.Policy),
		"member_tag_sync_enabled":         "0",
		"admin_join_alerts_disabled":      "0",
		"subscription_end_grace_override": string(parseSubscriptionEndGraceOverride(string(migrated.SubscriptionEndGraceOverride))),
		"registered_at":                   migrated.RegisteredAt.UTC().Format(time.RFC3339),
		"updated_at":                      migrated.UpdatedAt.UTC().Format(time.RFC3339),
	}
	if migrated.MemberTagSyncEnabled {
		fields["member_tag_sync_enabled"] = "1"
	}
	if migrated.AdminJoinAlertsDisabled {
		fields["admin_join_alerts_disabled"] = "1"
	}
	if migrated.RegistrationThreadID > 0 {
		fields["registration_thread_id"] = strconv.Itoa(migrated.RegistrationThreadID)
	}

	oldStr := strconv.FormatInt(oldChatID, 10)
	newStr := strconv.FormatInt(newChatID, 10)
	pipe := s.rdb.TxPipeline()
	pipe.HSet(ctx, keyManagedGroup(newChatID), fields)
	pipe.SAdd(ctx, keyManagedGroupsSet(), newStr)
	pipe.SRem(ctx, keyManagedGroupsSet(), oldStr)
	pipe.SAdd(ctx, keyManagedGroupsByCreator(migrated.CreatorID), newStr)
	pipe.SRem(ctx, keyManagedGroupsByCreator(migrated.CreatorID), oldStr)

	if len(tracked) > 0 {
		args := make([]any, len(tracked))
		for i, raw := range tracked {
			args[i] = raw
			if uid, parseErr := strconv.ParseInt(raw, 10, 64); parseErr == nil {
				pipe.SAdd(ctx, keyUserTrackedGroups(uid), newStr)
				pipe.SRem(ctx, keyUserTrackedGroups(uid), oldStr)
			}
		}
		pipe.SAdd(ctx, keyTrackedGroupMembers(newChatID), args...)
	}
	if len(untracked) > 0 {
		args := make([]any, len(untracked))
		for i, raw := range untracked {
			args[i] = raw
		}
		pipe.SAdd(ctx, keyUntrackedGroupMembers(newChatID), args...)
	}
	if len(tagged) > 0 {
		args := make([]any, len(tagged))
		for i, raw := range tagged {
			args[i] = raw
		}
		pipe.SAdd(ctx, keyManagedMemberTags(newChatID), args...)
	}
	for uid, vals := range metaVals {
		cloned := maps.Clone(vals)
		cloned["group_chat_id"] = newStr
		pipe.HSet(ctx, keyTrackedGroupMemberMeta(newChatID, uid), cloned)
	}
	for uid, vals := range tagVals {
		cloned := maps.Clone(vals)
		cloned["chat_id"] = newStr
		pipe.HSet(ctx, keyManagedMemberTag(newChatID, uid), cloned)
	}

	keysToDel := make([]string, 0, len(metaUIDs)+len(tagIDs)+4)
	for _, uid := range metaUIDs {
		keysToDel = append(keysToDel, keyTrackedGroupMemberMeta(oldChatID, uid))
	}
	for _, uid := range tagIDs {
		keysToDel = append(keysToDel, keyManagedMemberTag(oldChatID, uid))
	}
	keysToDel = append(keysToDel,
		keyManagedGroup(oldChatID),
		keyTrackedGroupMembers(oldChatID),
		keyUntrackedGroupMembers(oldChatID),
		keyManagedMemberTags(oldChatID),
	)
	for start := 0; start < len(keysToDel); start += blocklistBatchSize {
		end := min(start+blocklistBatchSize, len(keysToDel))
		pipe.Del(ctx, keysToDel[start:end]...)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return core.ManagedGroup{}, false, fmt.Errorf("redis exec migrate managed group: %w", err)
	}

	s.reads.invalidateGroups()
	s.reads.trackedMembers.invalidate(oldChatID)
	s.reads.trackedMembers.invalidate(newChatID)
	s.reads.untrackedMembers.invalidate(oldChatID)
	s.reads.untrackedMembers.invalidate(newChatID)
	s.reads.invalidateMemberTags(oldChatID)
	s.reads.invalidateMemberTags(newChatID)
	return migrated, true, nil
}
