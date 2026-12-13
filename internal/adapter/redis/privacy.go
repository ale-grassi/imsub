package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"imsub/internal/platform/clock"
	"strconv"
	"strings"
	"time"

	"imsub/internal/core"

	"github.com/redis/go-redis/v9"
)

// ConsentRecord loads the stored consent record for a Telegram user.
func (s *Store) ConsentRecord(ctx context.Context, telegramUserID int64) (core.ConsentRecord, bool, error) {
	vals, err := s.rdb.HGetAll(ctx, keyConsentRecord(telegramUserID)).Result()
	if err != nil {
		return core.ConsentRecord{}, false, fmt.Errorf("redis hgetall consent record: %w", err)
	}
	if len(vals) == 0 {
		return core.ConsentRecord{}, false, nil
	}
	grantedAt := parseGroupTime(vals["granted_at"])
	return core.ConsentRecord{
		TelegramUserID: telegramUserID,
		Language:       vals["language"],
		PolicyVersion:  vals["policy_version"],
		GrantedAt:      grantedAt,
	}, true, nil
}

// SaveConsentRecord persists explicit user consent.
func (s *Store) SaveConsentRecord(ctx context.Context, record core.ConsentRecord) error {
	if record.GrantedAt.IsZero() {
		record.GrantedAt = clock.Now()
	}
	if err := s.rdb.HSet(ctx, keyConsentRecord(record.TelegramUserID), map[string]string{
		"telegram_user_id": strconv.FormatInt(record.TelegramUserID, 10),
		"language":         record.Language,
		"policy_version":   record.PolicyVersion,
		"granted_at":       record.GrantedAt.UTC().Format(time.RFC3339),
	}).Err(); err != nil {
		return fmt.Errorf("redis hset consent record: %w", err)
	}
	return nil
}

// DeleteConsentRecord removes the user's stored consent.
func (s *Store) DeleteConsentRecord(ctx context.Context, telegramUserID int64) error {
	if err := s.rdb.Del(ctx, keyConsentRecord(telegramUserID)).Err(); err != nil {
		return fmt.Errorf("redis del consent record: %w", err)
	}
	return nil
}

// ListUntrackedMembershipsForUser returns all untracked observations for a Telegram user.
func (s *Store) ListUntrackedMembershipsForUser(ctx context.Context, telegramUserID int64) ([]core.UntrackedGroupMember, error) {
	groups, err := s.ListManagedGroups(ctx)
	if err != nil {
		return nil, fmt.Errorf("list managed groups: %w", err)
	}
	out := make([]core.UntrackedGroupMember, 0)
	for _, group := range groups {
		vals, err := s.rdb.HGetAll(ctx, keyTrackedGroupMemberMeta(group.ChatID, telegramUserID)).Result()
		if err != nil {
			return nil, fmt.Errorf("redis hgetall group member meta: %w", err)
		}
		if len(vals) == 0 || vals["state"] != "untracked" {
			continue
		}
		out = append(out, core.UntrackedGroupMember{
			ChatID:         group.ChatID,
			TelegramUserID: telegramUserID,
			Source:         vals["source"],
			FirstSeenAt:    parseGroupTime(vals["first_seen_at"]),
			LastSeenAt:     parseGroupTime(vals["last_seen_at"]),
			LastStatus:     vals["last_status"],
		})
	}
	return out, nil
}

// DeleteAllUntrackedMembershipsForUser removes all untracked observations tied to a Telegram user.
func (s *Store) DeleteAllUntrackedMembershipsForUser(ctx context.Context, telegramUserID int64) (int, error) {
	items, err := s.ListUntrackedMembershipsForUser(ctx, telegramUserID)
	if err != nil {
		return 0, err
	}
	for _, item := range items {
		if err := s.RemoveUntrackedGroupMember(ctx, item.ChatID, telegramUserID); err != nil {
			return 0, fmt.Errorf("remove untracked group member %d from %d: %w", telegramUserID, item.ChatID, err)
		}
	}
	return len(items), nil
}

// DeleteOAuthStatesForUser removes any pending OAuth-state records tied to the Telegram user.
func (s *Store) DeleteOAuthStatesForUser(ctx context.Context, telegramUserID int64) (int, error) {
	stateKeys, err := s.rdb.SMembers(ctx, keyPrivacyOAuthStates(telegramUserID)).Result()
	if err != nil {
		return 0, fmt.Errorf("redis smembers privacy oauth states: %w", err)
	}
	if len(stateKeys) == 0 {
		return 0, nil
	}
	pipe := s.rdb.TxPipeline()
	for _, stateKey := range stateKeys {
		pipe.Del(ctx, stateKey)
	}
	pipe.Del(ctx, keyPrivacyOAuthStates(telegramUserID))
	if _, err := pipe.Exec(ctx); err != nil {
		return 0, fmt.Errorf("redis exec delete oauth states for user: %w", err)
	}
	return len(stateKeys), nil
}

// SavePrivacyReceipt stores a privacy receipt with retention applied.
func (s *Store) SavePrivacyReceipt(ctx context.Context, receipt core.PrivacyReceipt, retention time.Duration) error {
	raw, err := json.Marshal(receipt)
	if err != nil {
		return fmt.Errorf("marshal privacy receipt: %w", err)
	}
	pipe := s.rdb.TxPipeline()
	pipe.Set(ctx, keyPrivacyReceipt(receipt.TelegramUserID, receipt.ID), raw, retention)
	pipe.SAdd(ctx, keyPrivacyReceipts(receipt.TelegramUserID), receipt.ID)
	if retention > 0 {
		pipe.Expire(ctx, keyPrivacyReceipts(receipt.TelegramUserID), retention)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec save privacy receipt: %w", err)
	}
	return nil
}

// ListPrivacyReceipts loads retained privacy receipts for a Telegram user.
func (s *Store) ListPrivacyReceipts(ctx context.Context, telegramUserID int64) ([]core.PrivacyReceipt, error) {
	ids, err := s.rdb.SMembers(ctx, keyPrivacyReceipts(telegramUserID)).Result()
	if err != nil {
		return nil, fmt.Errorf("redis smembers privacy receipts: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	out := make([]core.PrivacyReceipt, 0, len(ids))
	for _, id := range ids {
		raw, err := s.rdb.Get(ctx, keyPrivacyReceipt(telegramUserID, id)).Bytes()
		if errors.Is(err, redis.Nil) {
			_ = s.rdb.SRem(ctx, keyPrivacyReceipts(telegramUserID), id).Err()
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("redis get privacy receipt: %w", err)
		}
		var receipt core.PrivacyReceipt
		if err := json.Unmarshal(raw, &receipt); err != nil {
			return nil, fmt.Errorf("unmarshal privacy receipt: %w", err)
		}
		out = append(out, receipt)
	}
	return out, nil
}

// DeletePrivacyArtifacts removes privacy-related records for a user while keeping one receipt when requested.
func (s *Store) DeletePrivacyArtifacts(ctx context.Context, telegramUserID int64, keepReceiptID string) error {
	pipe := s.rdb.TxPipeline()
	pipe.Del(ctx, keyConsentRecord(telegramUserID))
	stateKeys, err := s.rdb.SMembers(ctx, keyPrivacyOAuthStates(telegramUserID)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("redis smembers privacy oauth states: %w", err)
	}
	for _, stateKey := range stateKeys {
		pipe.Del(ctx, stateKey)
	}
	pipe.Del(ctx, keyPrivacyOAuthStates(telegramUserID))

	receiptIDs, err := s.rdb.SMembers(ctx, keyPrivacyReceipts(telegramUserID)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("redis smembers privacy receipts: %w", err)
	}
	for _, receiptID := range receiptIDs {
		if receiptID == keepReceiptID {
			continue
		}
		pipe.Del(ctx, keyPrivacyReceipt(telegramUserID, receiptID))
		pipe.SRem(ctx, keyPrivacyReceipts(telegramUserID), receiptID)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return fmt.Errorf("redis exec delete privacy artifacts: %w", err)
	}
	return nil
}

const (
	privacyScanCount      = 200
	privacyConsentPrefix  = "imsub:privacy:consent:"
	privacyReceiptsPrefix = "imsub:privacy:receipts:"
)

// PurgeExpiredPrivacyData removes stale untracked observations, orphaned
// consent records for users with neither a linked viewer identity nor an owned
// creator, and expired receipt index references.
func (s *Store) PurgeExpiredPrivacyData(ctx context.Context, untrackedRetention, orphanConsentRetention time.Duration) (core.PrivacyPurgeCounts, error) {
	var counts core.PrivacyPurgeCounts
	now := clock.Now()
	if untrackedRetention > 0 {
		deadline := now.Add(-untrackedRetention)
		groups, err := s.ListManagedGroups(ctx)
		if err != nil {
			return counts, fmt.Errorf("list managed groups: %w", err)
		}
		for _, group := range groups {
			items, err := s.ListUntrackedGroupMembers(ctx, group.ChatID)
			if err != nil {
				return counts, err
			}
			for _, item := range items {
				if item.LastSeenAt.IsZero() || item.LastSeenAt.After(deadline) {
					continue
				}
				if err := s.RemoveUntrackedGroupMember(ctx, item.ChatID, item.TelegramUserID); err != nil {
					return counts, err
				}
				counts.UntrackedMembers++
			}
		}
	}
	if orphanConsentRetention > 0 {
		purgedConsents, err := s.purgeOrphanedConsentRecords(ctx, now.Add(-orphanConsentRetention))
		counts.OrphanedConsents = purgedConsents
		if err != nil {
			return counts, err
		}
	}
	purgedReceiptRefs, err := s.purgeStalePrivacyReceiptIndexes(ctx)
	counts.StaleReceiptRefs = purgedReceiptRefs
	if err != nil {
		return counts, err
	}
	purgedFeedback, err := s.PurgeResolvedFeedbackReportsBefore(ctx, now.Add(-core.FeedbackResolvedRetention))
	counts.ResolvedFeedbackReports = purgedFeedback
	if err != nil {
		return counts, err
	}
	return counts, nil
}

func (s *Store) purgeOrphanedConsentRecords(ctx context.Context, deadline time.Time) (int, error) {
	purged := 0
	var cursor uint64
	for {
		keys, nextCursor, err := s.rdb.Scan(ctx, cursor, privacyConsentPrefix+"*", privacyScanCount).Result()
		if err != nil {
			return purged, fmt.Errorf("redis scan privacy consent records: %w", err)
		}
		for _, key := range keys {
			rawID := strings.TrimPrefix(key, privacyConsentPrefix)
			telegramUserID, parseErr := strconv.ParseInt(rawID, 10, 64)
			if parseErr != nil || telegramUserID <= 0 {
				continue
			}
			record, ok, err := s.ConsentRecord(ctx, telegramUserID)
			if err != nil {
				return purged, err
			}
			if !ok || record.GrantedAt.IsZero() || record.GrantedAt.After(deadline) {
				continue
			}
			identityExists, err := s.rdb.Exists(ctx, keyUserIdentity(telegramUserID)).Result()
			if err != nil {
				return purged, fmt.Errorf("redis exists user identity %d: %w", telegramUserID, err)
			}
			if identityExists > 0 {
				continue
			}
			_, hasCreator, err := s.OwnedCreatorForUser(ctx, telegramUserID)
			if err != nil {
				return purged, err
			}
			if hasCreator {
				continue
			}
			if err := s.DeleteConsentRecord(ctx, telegramUserID); err != nil {
				return purged, err
			}
			purged++
		}
		cursor = nextCursor
		if cursor == 0 {
			return purged, nil
		}
	}
}

func (s *Store) purgeStalePrivacyReceiptIndexes(ctx context.Context) (int, error) {
	purged := 0
	var cursor uint64
	for {
		keys, nextCursor, err := s.rdb.Scan(ctx, cursor, privacyReceiptsPrefix+"*", privacyScanCount).Result()
		if err != nil {
			return purged, fmt.Errorf("redis scan privacy receipt indexes: %w", err)
		}
		for _, key := range keys {
			rawID := strings.TrimPrefix(key, privacyReceiptsPrefix)
			telegramUserID, parseErr := strconv.ParseInt(rawID, 10, 64)
			if parseErr != nil || telegramUserID <= 0 {
				continue
			}
			ids, err := s.rdb.SMembers(ctx, key).Result()
			if err != nil {
				return purged, fmt.Errorf("redis smembers privacy receipts %d: %w", telegramUserID, err)
			}
			if len(ids) == 0 {
				continue
			}
			pipe := s.rdb.Pipeline()
			cmds := make([]*redis.IntCmd, len(ids))
			for i, id := range ids {
				cmds[i] = pipe.Exists(ctx, keyPrivacyReceipt(telegramUserID, id))
			}
			if _, err := pipe.Exec(ctx); err != nil {
				return purged, fmt.Errorf("redis exec check privacy receipts %d: %w", telegramUserID, err)
			}
			stale := make([]any, 0)
			for i, id := range ids {
				exists, cmdErr := cmds[i].Result()
				if cmdErr != nil {
					return purged, fmt.Errorf("redis exists privacy receipt %d/%s: %w", telegramUserID, id, cmdErr)
				}
				if exists == 0 {
					stale = append(stale, id)
				}
			}
			if len(stale) == 0 {
				continue
			}
			if err := s.rdb.SRem(ctx, key, stale...).Err(); err != nil {
				return purged, fmt.Errorf("redis srem stale privacy receipts %d: %w", telegramUserID, err)
			}
			purged += len(stale)
		}
		cursor = nextCursor
		if cursor == 0 {
			return purged, nil
		}
	}
}
