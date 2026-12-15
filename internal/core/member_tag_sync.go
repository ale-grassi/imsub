package core

import (
	"context"
	"errors"
	"fmt"
	"imsub/internal/platform/clock"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

const untrackedMemberTag = "Untracked"

type memberTagSyncStore interface {
	ManagedGroupByChatID(ctx context.Context, chatID int64) (ManagedGroup, bool, error)
	ListManagedGroups(ctx context.Context) ([]ManagedGroup, error)
	UserIdentity(ctx context.Context, telegramUserID int64) (UserIdentity, bool, error)
	ListTrackedGroupMemberIDs(ctx context.Context, chatID int64) ([]int64, error)
	ListUntrackedGroupMemberIDs(ctx context.Context, chatID int64) ([]int64, error)
	ListManagedMemberTags(ctx context.Context, chatID int64) ([]ManagedMemberTag, error)
	UpsertManagedMemberTag(ctx context.Context, item ManagedMemberTag) error
	RemoveManagedMemberTag(ctx context.Context, chatID, telegramUserID int64) error
	RemoveManagedMemberTagsForGroup(ctx context.Context, chatID int64) error
	RemoveTrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error
	RemoveUntrackedGroupMember(ctx context.Context, chatID, telegramUserID int64) error
	UpdateManagedGroupMemberTagSyncEnabled(ctx context.Context, chatID int64, enabled bool) error
}

type memberTagSetter interface {
	SetMemberTag(ctx context.Context, groupChatID, telegramUserID int64, tag string) error
}

type memberTagMemberSnapshot interface {
	DumpMembersByChatID(ctx context.Context, chatID int64) ([]TelegramMember, error)
	SelfUserID() int64
}

// MemberTagSyncService applies and reconciles Telegram member tags managed by ImSub.
type MemberTagSyncService struct {
	store     memberTagSyncStore
	setter    memberTagSetter
	bootstrap *GroupBootstrapService
	snapshot  memberTagMemberSnapshot
	logger    *slog.Logger
	now       func() time.Time
}

// MemberTagSyncCounts reports a single sync run.
type MemberTagSyncCounts struct {
	Groups                   int
	Set                      int
	Cleared                  int
	Noop                     int
	Errors                   int
	Departed                 int
	TrackedStored            int
	UntrackedStored          int
	DesiredTracked           int
	DesiredUntracked         int
	ExistingTags             int
	SnapshotMembers          int
	SnapshotMissingTracked   int
	SnapshotMissingUntracked int
}

// NewMemberTagSyncService creates a member-tag sync service.
func NewMemberTagSyncService(store memberTagSyncStore, setter memberTagSetter, bootstrap *GroupBootstrapService, snapshot memberTagMemberSnapshot, logger *slog.Logger) *MemberTagSyncService {
	if logger == nil {
		logger = slog.Default()
	}
	return &MemberTagSyncService{
		store:     store,
		setter:    setter,
		bootstrap: bootstrap,
		snapshot:  snapshot,
		logger:    logger,
		now:       clock.Now,
	}
}

// ApplyTrackedMemberTag applies the tracked-member tag when per-group sync is enabled.
func (s *MemberTagSyncService) ApplyTrackedMemberTag(ctx context.Context, group ManagedGroup, telegramUserID int64) error {
	if !group.MemberTagSyncEnabled {
		return nil
	}
	identity, ok, err := s.store.UserIdentity(ctx, telegramUserID)
	if err != nil {
		return fmt.Errorf("load user identity: %w", err)
	}
	if !ok {
		return nil
	}
	if err := s.setOwnedTag(ctx, group.ChatID, telegramUserID, trackedMemberTag(identity)); err != nil {
		// A refusal for one member (typically the chat owner) says nothing
		// about the rest of the group, so it must not disable sync.
		return err
	}
	return nil
}

// ApplyUntrackedMemberTag applies the Untracked tag when per-group sync is enabled.
func (s *MemberTagSyncService) ApplyUntrackedMemberTag(ctx context.Context, group ManagedGroup, telegramUserID int64) error {
	if !group.MemberTagSyncEnabled {
		return nil
	}
	if err := s.setOwnedTag(ctx, group.ChatID, telegramUserID, untrackedMemberTag); err != nil {
		// A refusal for one member (typically the chat owner) says nothing
		// about the rest of the group, so it must not disable sync.
		return err
	}
	return nil
}

// ClearManagedTag clears an ImSub-owned tag for a specific member.
func (s *MemberTagSyncService) ClearManagedTag(ctx context.Context, chatID, telegramUserID int64) error {
	if s == nil || s.store == nil || s.setter == nil || chatID == 0 || telegramUserID == 0 {
		return nil
	}
	if err := s.setter.SetMemberTag(ctx, chatID, telegramUserID, ""); err != nil {
		if !isMemberTagUserGone(err) {
			return fmt.Errorf("clear member tag: %w", err)
		}
		// Telegram already has no clearable member here; drop our stale marker so
		// the periodic reconciler does not retry the same impossible clear forever.
		if err := s.store.RemoveManagedMemberTag(ctx, chatID, telegramUserID); err != nil {
			return fmt.Errorf("remove stale managed member tag: %w", err)
		}
		return nil
	}
	if err := s.store.RemoveManagedMemberTag(ctx, chatID, telegramUserID); err != nil {
		return fmt.Errorf("remove managed member tag: %w", err)
	}
	return nil
}

// ForgetManagedTag removes ImSub's stored tag marker for a member who has
// already left or been removed from the chat, without calling Telegram's
// setChatMemberTag (which always returns USER_NOT_PARTICIPANT for departed users).
func (s *MemberTagSyncService) ForgetManagedTag(ctx context.Context, chatID, telegramUserID int64) error {
	if s == nil || s.store == nil || chatID == 0 || telegramUserID == 0 {
		return nil
	}
	if err := s.store.RemoveManagedMemberTag(ctx, chatID, telegramUserID); err != nil {
		return fmt.Errorf("remove managed member tag: %w", err)
	}
	return nil
}

func (s *MemberTagSyncService) forgetDepartedMember(ctx context.Context, chatID, telegramUserID int64) error {
	if err := s.store.RemoveTrackedGroupMember(ctx, chatID, telegramUserID); err != nil {
		return fmt.Errorf("remove tracked group member: %w", err)
	}
	if err := s.store.RemoveUntrackedGroupMember(ctx, chatID, telegramUserID); err != nil {
		return fmt.Errorf("remove untracked group member: %w", err)
	}
	if err := s.store.RemoveManagedMemberTag(ctx, chatID, telegramUserID); err != nil {
		return fmt.Errorf("remove managed member tag: %w", err)
	}
	return nil
}

func isMemberTagUserGone(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "user_not_participant") || strings.Contains(msg, "user not participant")
}

func isMemberTagPermissionFailure(err error) bool {
	return memberTagPermissionFailureReason(err) != ""
}

func memberTagPermissionFailureReason(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "chat_creator_required") {
		return "chat_creator_required"
	}
	return ""
}

type memberTagSyncDisabledError struct {
	chatID int64
	reason string
	err    error
}

func (e memberTagSyncDisabledError) Error() string {
	return fmt.Sprintf("member tag sync disabled for chat %d: %s", e.chatID, e.reason)
}

func (e memberTagSyncDisabledError) Unwrap() error {
	return e.err
}

// IsMemberTagSyncDisabledError reports whether a tag operation disabled sync for a group.
func IsMemberTagSyncDisabledError(err error) bool {
	var disabled memberTagSyncDisabledError
	return errors.As(err, &disabled)
}

// SyncGroup refreshes and reconciles member tags for one group.
func (s *MemberTagSyncService) SyncGroup(ctx context.Context, chatID int64, fullRefresh bool) (MemberTagSyncCounts, error) {
	if s == nil || s.store == nil || s.setter == nil {
		return MemberTagSyncCounts{}, nil
	}
	group, ok, err := s.store.ManagedGroupByChatID(ctx, chatID)
	if err != nil {
		return MemberTagSyncCounts{}, fmt.Errorf("load managed group: %w", err)
	}
	if !ok || !group.MemberTagSyncEnabled {
		return MemberTagSyncCounts{}, nil
	}
	if fullRefresh && s.bootstrap != nil {
		if err := s.bootstrap.BootstrapGroup(ctx, group); err != nil {
			return MemberTagSyncCounts{}, fmt.Errorf("bootstrap group: %w", err)
		}
	}
	return s.syncKnownMembers(ctx, group)
}

// CleanupGroup clears all ImSub-owned tags for one group.
func (s *MemberTagSyncService) CleanupGroup(ctx context.Context, chatID int64) (MemberTagSyncCounts, error) {
	if s == nil || s.store == nil || s.setter == nil || chatID == 0 {
		return MemberTagSyncCounts{}, nil
	}
	owned, err := s.store.ListManagedMemberTags(ctx, chatID)
	if err != nil {
		return MemberTagSyncCounts{}, fmt.Errorf("list managed member tags: %w", err)
	}
	counts := MemberTagSyncCounts{}
	for _, item := range owned {
		if err := s.ClearManagedTag(ctx, chatID, item.TelegramUserID); err != nil {
			counts.Errors++
			s.logger.Warn("clear managed member tag failed", "chat_id", chatID, "telegram_user_id", item.TelegramUserID, "error", err)
			continue
		}
		counts.Cleared++
	}
	return counts, nil
}

// SyncEnabledGroups reconciles member tags for all enabled groups.
func (s *MemberTagSyncService) SyncEnabledGroups(ctx context.Context) (MemberTagSyncCounts, error) {
	if s == nil || s.store == nil || s.setter == nil {
		return MemberTagSyncCounts{}, nil
	}
	groups, err := s.store.ListManagedGroups(ctx)
	if err != nil {
		return MemberTagSyncCounts{}, fmt.Errorf("list managed groups: %w", err)
	}
	total := MemberTagSyncCounts{}
	for _, group := range groups {
		if !group.MemberTagSyncEnabled {
			continue
		}
		total.Groups++
		counts, syncErr := s.syncKnownMembers(ctx, group)
		total.Set += counts.Set
		total.Cleared += counts.Cleared
		total.Noop += counts.Noop
		total.Errors += counts.Errors
		total.Departed += counts.Departed
		total.TrackedStored += counts.TrackedStored
		total.UntrackedStored += counts.UntrackedStored
		total.DesiredTracked += counts.DesiredTracked
		total.DesiredUntracked += counts.DesiredUntracked
		total.ExistingTags += counts.ExistingTags
		total.SnapshotMembers += counts.SnapshotMembers
		total.SnapshotMissingTracked += counts.SnapshotMissingTracked
		total.SnapshotMissingUntracked += counts.SnapshotMissingUntracked
		if syncErr != nil {
			if IsMemberTagSyncDisabledError(syncErr) {
				continue
			}
			total.Errors++
			s.logger.Warn("member tag group sync failed", "chat_id", group.ChatID, "creator_id", group.CreatorID, "error", syncErr)
		}
	}
	return total, nil
}

func (s *MemberTagSyncService) syncKnownMembers(ctx context.Context, group ManagedGroup) (MemberTagSyncCounts, error) {
	liveMembers, hasSnapshot, err := s.snapshotRegularMembers(ctx, group.ChatID)
	if err != nil {
		s.logger.Warn("member tag live-members snapshot failed; falling back to stored membership", "chat_id", group.ChatID, "error", err)
	}
	trackedIDs, err := s.store.ListTrackedGroupMemberIDs(ctx, group.ChatID)
	if err != nil {
		return MemberTagSyncCounts{}, fmt.Errorf("list tracked group members: %w", err)
	}
	untrackedIDs, err := s.store.ListUntrackedGroupMemberIDs(ctx, group.ChatID)
	if err != nil {
		return MemberTagSyncCounts{}, fmt.Errorf("list untracked group members: %w", err)
	}
	counts := MemberTagSyncCounts{
		TrackedStored:   len(trackedIDs),
		UntrackedStored: len(untrackedIDs),
	}
	if hasSnapshot {
		counts.SnapshotMembers = len(liveMembers)
	}
	desired := make(map[int64]string, len(trackedIDs)+len(untrackedIDs))
	for _, telegramUserID := range trackedIDs {
		if hasSnapshot {
			if _, ok := liveMembers[telegramUserID]; !ok {
				counts.SnapshotMissingTracked++
				continue
			}
		}
		identity, ok, identityErr := s.store.UserIdentity(ctx, telegramUserID)
		if identityErr != nil {
			return MemberTagSyncCounts{}, fmt.Errorf("load tracked user identity %d: %w", telegramUserID, identityErr)
		}
		if !ok {
			continue
		}
		// Compare in the stored (sanitized) form; otherwise names longer than
		// Telegram's 16-rune limit never match and are re-set on every run.
		desired[telegramUserID] = sanitizeMemberTag(trackedMemberTag(identity))
		counts.DesiredTracked++
	}
	for _, telegramUserID := range untrackedIDs {
		if _, alreadyTracked := desired[telegramUserID]; alreadyTracked {
			continue
		}
		if hasSnapshot {
			if _, ok := liveMembers[telegramUserID]; !ok {
				counts.SnapshotMissingUntracked++
				continue
			}
		}
		desired[telegramUserID] = untrackedMemberTag
		counts.DesiredUntracked++
	}

	owned, err := s.store.ListManagedMemberTags(ctx, group.ChatID)
	if err != nil {
		return MemberTagSyncCounts{}, fmt.Errorf("list managed member tags: %w", err)
	}
	existing := make(map[int64]string, len(owned))
	for _, item := range owned {
		existing[item.TelegramUserID] = item.Tag
	}
	counts.ExistingTags = len(existing)

	permissionFailures := 0
	var firstPermissionErr error
	for telegramUserID, tag := range desired {
		if existing[telegramUserID] == tag {
			counts.Noop++
			continue
		}
		if err := s.setOwnedTag(ctx, group.ChatID, telegramUserID, tag); err != nil {
			if isMemberTagUserGone(err) {
				// The stored membership is stale: the user left while no leave
				// update reached us. Forget them so later runs stop retrying.
				if forgetErr := s.forgetDepartedMember(ctx, group.ChatID, telegramUserID); forgetErr != nil {
					counts.Errors++
					s.logger.Warn("forget departed group member failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", forgetErr)
					continue
				}
				counts.Departed++
				continue
			}
			counts.Errors++
			if isMemberTagPermissionFailure(err) {
				permissionFailures++
				if firstPermissionErr == nil {
					firstPermissionErr = err
				}
				s.logger.Warn("set managed member tag permission failure; skipping member",
					"chat_id", group.ChatID,
					"creator_id", group.CreatorID,
					"telegram_user_id", telegramUserID,
					"tag", tag,
					"reason", memberTagPermissionFailureReason(err),
					"error", err)
				continue
			}
			s.logger.Warn("set managed member tag failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "tag", tag, "error", err)
			continue
		}
		counts.Set++
	}
	// Telegram refuses tags on the chat owner with CHAT_CREATOR_REQUIRED, so a
	// single refusal is expected. Only treat it as a group-wide permission loss
	// when nothing in this run could be tagged at all.
	if permissionFailures > 0 && counts.Set == 0 && counts.Noop == 0 {
		return counts, s.disableMemberTagSync(ctx, group, memberTagPermissionFailureReason(firstPermissionErr), firstPermissionErr)
	}
	for telegramUserID := range existing {
		if _, ok := desired[telegramUserID]; ok {
			continue
		}
		if hasSnapshot {
			if _, ok := liveMembers[telegramUserID]; !ok {
				if err := s.store.RemoveManagedMemberTag(ctx, group.ChatID, telegramUserID); err != nil {
					counts.Errors++
					s.logger.Warn("remove snapshot-missing managed member tag failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
					continue
				}
				counts.Cleared++
				continue
			}
		}
		if err := s.ClearManagedTag(ctx, group.ChatID, telegramUserID); err != nil {
			counts.Errors++
			if isMemberTagPermissionFailure(err) {
				s.logger.Warn("clear stale managed member tag permission failure; skipping member",
					"chat_id", group.ChatID,
					"creator_id", group.CreatorID,
					"telegram_user_id", telegramUserID,
					"reason", memberTagPermissionFailureReason(err),
					"error", err)
				continue
			}
			s.logger.Warn("clear stale managed member tag failed", "chat_id", group.ChatID, "telegram_user_id", telegramUserID, "error", err)
			continue
		}
		counts.Cleared++
	}
	s.logSyncKnownMembersSummary(group, hasSnapshot, counts)
	return counts, nil
}

func (s *MemberTagSyncService) logSyncKnownMembersSummary(group ManagedGroup, hasSnapshot bool, counts MemberTagSyncCounts) {
	if s == nil || s.logger == nil {
		return
	}
	s.logger.Info("member tag sync group summary",
		"chat_id", group.ChatID,
		"creator_id", group.CreatorID,
		"snapshot_available", hasSnapshot,
		"snapshot_members", counts.SnapshotMembers,
		"tracked_stored", counts.TrackedStored,
		"untracked_stored", counts.UntrackedStored,
		"desired_tracked", counts.DesiredTracked,
		"desired_untracked", counts.DesiredUntracked,
		"existing_tags", counts.ExistingTags,
		"snapshot_missing_tracked", counts.SnapshotMissingTracked,
		"snapshot_missing_untracked", counts.SnapshotMissingUntracked,
		"set", counts.Set,
		"cleared", counts.Cleared,
		"noop", counts.Noop,
		"errors", counts.Errors,
		"departed", counts.Departed)
}

func (s *MemberTagSyncService) disableMemberTagSync(ctx context.Context, group ManagedGroup, reason string, cause error) error {
	if reason == "" {
		reason = "permission_failed"
	}
	if err := s.store.UpdateManagedGroupMemberTagSyncEnabled(ctx, group.ChatID, false); err != nil {
		return fmt.Errorf("disable member tag sync after %s: %w", reason, err)
	}
	if err := s.store.RemoveManagedMemberTagsForGroup(ctx, group.ChatID); err != nil {
		return fmt.Errorf("remove managed member tags after %s: %w", reason, err)
	}
	s.logger.Warn("member tag sync disabled for group", "chat_id", group.ChatID, "creator_id", group.CreatorID, "reason", reason)
	return memberTagSyncDisabledError{chatID: group.ChatID, reason: reason, err: cause}
}

func (s *MemberTagSyncService) snapshotRegularMembers(ctx context.Context, chatID int64) (map[int64]struct{}, bool, error) {
	if s == nil || s.snapshot == nil || chatID == 0 {
		return nil, false, nil
	}
	dumped, err := s.snapshot.DumpMembersByChatID(ctx, chatID)
	if err != nil {
		return nil, false, fmt.Errorf("dump members by chat id: %w", err)
	}
	selfUserID := s.snapshot.SelfUserID()
	members := make(map[int64]struct{}, len(dumped))
	for _, member := range dumped {
		if member.TelegramUserID == 0 || member.TelegramUserID == selfUserID || member.IsBot {
			continue
		}
		switch member.Role {
		case MemberRoleMember, MemberRoleRestricted:
			members[member.TelegramUserID] = struct{}{}
		case MemberRoleAdmin, MemberRoleCreator:
			continue
		}
	}
	return members, true, nil
}

func (s *MemberTagSyncService) setOwnedTag(ctx context.Context, chatID, telegramUserID int64, tag string) error {
	if s == nil || s.store == nil || s.setter == nil || chatID == 0 || telegramUserID == 0 {
		return nil
	}
	tag = sanitizeMemberTag(tag)
	if tag == "" {
		return nil
	}
	if err := s.setter.SetMemberTag(ctx, chatID, telegramUserID, tag); err != nil {
		return fmt.Errorf("set member tag: %w", err)
	}
	if err := s.store.UpsertManagedMemberTag(ctx, ManagedMemberTag{
		ChatID:         chatID,
		TelegramUserID: telegramUserID,
		Tag:            tag,
		UpdatedAt:      s.now(),
	}); err != nil {
		return fmt.Errorf("upsert managed member tag: %w", err)
	}
	return nil
}

func trackedMemberTag(identity UserIdentity) string {
	if name := strings.TrimSpace(identity.TwitchDisplayName); name != "" {
		return name
	}
	return identity.TwitchLogin
}

func sanitizeMemberTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	if utf8.RuneCountInString(tag) <= 16 {
		return tag
	}
	out := make([]rune, 0, 16)
	for _, r := range tag {
		out = append(out, r)
		if len(out) == 16 {
			break
		}
	}
	return strings.TrimSpace(string(out))
}
