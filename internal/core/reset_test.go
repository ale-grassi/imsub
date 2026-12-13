package core

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"imsub/internal/events"
)

type resetFakeStore struct {
	trackedGroupIDs      map[int64][]int64
	trackedMemberIDs     map[int64][]int64
	activeCreators       []Creator
	creatorGroups        map[string][]ManagedGroup
	subscriberByCreator  map[string]map[string]bool
	deleteAllUserDataErr error
	getIdentityFn        func(ctx context.Context, telegramUserID int64) (UserIdentity, bool, error)
	getCreatorFn         func(ctx context.Context, ownerTelegramID int64) (Creator, bool, error)

	deleteCreatorCount int
	deleteCreatorNames []string
	deleteCreatorErr   error

	deleteAllCalledWith int64
}

type resetKickRecorder struct {
	calls    [][2]int64
	failChat map[int64]error
}

func (r *resetKickRecorder) kick(_ context.Context, groupChatID int64, telegramUserID int64, _ KickReason) error {
	r.calls = append(r.calls, [2]int64{groupChatID, telegramUserID})
	if r.failChat != nil {
		if err, ok := r.failChat[groupChatID]; ok {
			return err
		}
	}
	return nil
}

func (f *resetFakeStore) ListTrackedGroupIDsForUser(_ context.Context, telegramUserID int64) ([]int64, error) {
	return append([]int64(nil), f.trackedGroupIDs[telegramUserID]...), nil
}

func (f *resetFakeStore) ListTrackedGroupMemberIDs(_ context.Context, chatID int64) ([]int64, error) {
	return append([]int64(nil), f.trackedMemberIDs[chatID]...), nil
}

func (f *resetFakeStore) ListActiveCreators(context.Context) ([]Creator, error) {
	return append([]Creator(nil), f.activeCreators...), nil
}

func (f *resetFakeStore) ListManagedGroupsByCreator(_ context.Context, creatorID string) ([]ManagedGroup, error) {
	return append([]ManagedGroup(nil), f.creatorGroups[creatorID]...), nil
}

func (f *resetFakeStore) ManagedGroupByChatID(_ context.Context, chatID int64) (ManagedGroup, bool, error) {
	for _, groups := range f.creatorGroups {
		for _, group := range groups {
			if group.ChatID == chatID {
				return group, true, nil
			}
		}
	}
	return ManagedGroup{}, false, nil
}

func (f *resetFakeStore) IsCreatorSubscriber(_ context.Context, creatorID, twitchUserID string) (bool, error) {
	return f.subscriberByCreator[creatorID][twitchUserID], nil
}

func (f *resetFakeStore) UserIdentity(ctx context.Context, telegramUserID int64) (UserIdentity, bool, error) {
	if f.getIdentityFn != nil {
		return f.getIdentityFn(ctx, telegramUserID)
	}
	return UserIdentity{}, false, nil
}

func (f *resetFakeStore) OwnedCreatorForUser(ctx context.Context, ownerTelegramID int64) (Creator, bool, error) {
	if f.getCreatorFn != nil {
		return f.getCreatorFn(ctx, ownerTelegramID)
	}
	return Creator{}, false, nil
}

func (f *resetFakeStore) DeleteAllUserData(_ context.Context, telegramUserID int64) error {
	f.deleteAllCalledWith = telegramUserID
	return f.deleteAllUserDataErr
}

func (f *resetFakeStore) CreateMemberCleanupJob(_ context.Context, job MemberCleanupJob) (MemberCleanupJob, error) {
	job.ID = "job-1"
	job.TotalTargets = len(job.Targets)
	return job, nil
}

func (f *resetFakeStore) DeleteCreatorData(_ context.Context, _ int64) (int, []string, error) {
	return f.deleteCreatorCount, append([]string(nil), f.deleteCreatorNames...), f.deleteCreatorErr
}

func TestSubLinkedGroupIDsForUser(t *testing.T) {
	t.Parallel()

	st := &resetFakeStore{
		trackedGroupIDs: map[int64][]int64{
			7: {222, 111, 222},
		},
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, nil)

	got, err := svc.SubLinkedGroupIDsForUser(t.Context(), 7)
	if err != nil {
		t.Fatalf("SubLinkedGroupIDsForUser(%d) returned error %v, want nil", 7, err)
	}
	want := []int64{111, 222}
	if !slices.Equal(got, want) {
		t.Errorf("SubLinkedGroupIDsForUser(%d) = %v, want %v", 7, got, want)
	}
}

func TestSubLinkedGroupIDsForUserIncludesCanonicalFallback(t *testing.T) {
	t.Parallel()

	st := &resetFakeStore{
		getIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
			return UserIdentity{TwitchUserID: "tw-7"}, true, nil
		},
		activeCreators: []Creator{{ID: "c1"}, {ID: "c2"}},
		creatorGroups: map[string][]ManagedGroup{
			"c1": {{ChatID: 111}, {ChatID: 222}},
			"c2": {{ChatID: 333}},
		},
		subscriberByCreator: map[string]map[string]bool{
			"c1": {"tw-7": true},
			"c2": {"tw-7": false},
		},
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, nil)

	got, err := svc.SubLinkedGroupIDsForUser(t.Context(), 7)
	if err != nil {
		t.Fatalf("SubLinkedGroupIDsForUser(%d) returned error %v, want nil", 7, err)
	}
	want := []int64{111, 222}
	if !slices.Equal(got, want) {
		t.Errorf("SubLinkedGroupIDsForUser(%d) = %v, want %v", 7, got, want)
	}
}

func TestSubLinkedGroupIDsForUserUnionsTrackedAndCanonicalGroups(t *testing.T) {
	t.Parallel()

	st := &resetFakeStore{
		trackedGroupIDs: map[int64][]int64{
			7: {222, 111},
		},
		getIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
			return UserIdentity{TwitchUserID: "tw-7"}, true, nil
		},
		activeCreators: []Creator{{ID: "c1"}},
		creatorGroups: map[string][]ManagedGroup{
			"c1": {{ChatID: 222}, {ChatID: 333}},
		},
		subscriberByCreator: map[string]map[string]bool{
			"c1": {"tw-7": true},
		},
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, nil)

	got, err := svc.SubLinkedGroupIDsForUser(t.Context(), 7)
	if err != nil {
		t.Fatalf("SubLinkedGroupIDsForUser(%d) returned error %v, want nil", 7, err)
	}
	want := []int64{111, 222, 333}
	if !slices.Equal(got, want) {
		t.Errorf("SubLinkedGroupIDsForUser(%d) = %v, want %v", 7, got, want)
	}
}

func TestResetViewerDataAndRevokeGroupAccess(t *testing.T) {
	t.Parallel()

	st := &resetFakeStore{
		trackedGroupIDs: map[int64][]int64{
			9: {300, 100},
		},
	}
	var kicked []int64
	svc := NewResetService(
		st,
		func(_ context.Context, groupChatID int64, _ int64, _ KickReason) error {
			kicked = append(kicked, groupChatID)
			if groupChatID == 300 {
				return errors.New("telegram failure")
			}
			return nil
		},
		nil,
		slog.New(slog.DiscardHandler),
	)

	var resolution GroupResolutionStats
	count, resolution, err := svc.ResetViewerDataAndRevokeGroupAccess(t.Context(), 9)
	if err != nil {
		t.Fatalf("ResetViewerDataAndRevokeGroupAccess(%d) returned error %v, want nil", 9, err)
	}
	if count != 2 {
		t.Errorf("ResetViewerDataAndRevokeGroupAccess(%d) count = %d, want %d", 9, count, 2)
	}
	if resolution.TrackedCount != 2 || resolution.TotalCount != 2 {
		t.Errorf("ResetViewerDataAndRevokeGroupAccess(%d) resolution = %+v, want tracked=2 total=2", 9, resolution)
	}
	if !slices.Equal(kicked, []int64{100, 300}) {
		t.Errorf("ResetViewerDataAndRevokeGroupAccess(%d) kicked groups = %v, want %v", 9, kicked, []int64{100, 300})
	}
	if st.deleteAllCalledWith != 9 {
		t.Errorf("ResetViewerDataAndRevokeGroupAccess(%d) DeleteAllUserData arg = %d, want %d", 9, st.deleteAllCalledWith, 9)
	}
}

func TestDeleteCreatorDataPassthrough(t *testing.T) {
	t.Parallel()

	st := &resetFakeStore{
		deleteCreatorCount: 1,
		deleteCreatorNames: []string{"creator-a"},
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, nil)

	count, names, err := svc.DeleteCreatorData(t.Context(), 42)
	if err != nil {
		t.Fatalf("DeleteCreatorData(%d) returned error %v, want nil", 42, err)
	}
	if count != 1 || !slices.Equal(names, []string{"creator-a"}) {
		t.Errorf("DeleteCreatorData(%d) = (count=%d, names=%v), want (count=%d, names=%v)", 42, count, names, 1, []string{"creator-a"})
	}
}

func TestExecuteBothReset(t *testing.T) {
	t.Parallel()

	svc := NewResetService(
		&resetFakeStore{
			getIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
				return UserIdentity{TwitchLogin: "viewer1"}, true, nil
			},
			deleteCreatorCount: 2,
			deleteCreatorNames: []string{"c1", "c2"},
		},
		func(context.Context, int64, int64, KickReason) error { return nil },
		nil,
		nil,
	)

	// Override linked groups for deterministic count in this unit test.
	svc.store = &resetFakeStore{
		getIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
			return UserIdentity{TwitchLogin: "viewer1"}, true, nil
		},
		trackedGroupIDs:    map[int64][]int64{7: {1, 2, 3}},
		deleteCreatorCount: 2,
		deleteCreatorNames: []string{"c1", "c2"},
	}

	got, err := svc.ExecuteBothReset(t.Context(), 7, CreatorResetKeepMembers)
	if err != nil {
		t.Fatalf("ExecuteBothReset(%d) returned error %v, want nil", 7, err)
	}
	type comparableResult struct {
		HasIdentity  bool
		Identity     UserIdentity
		GroupCount   int
		DeletedCount int
	}
	gotCore := comparableResult{
		HasIdentity:  got.HasIdentity,
		Identity:     got.Identity,
		GroupCount:   got.GroupCount,
		DeletedCount: got.DeletedCount,
	}
	wantCore := comparableResult{
		HasIdentity:  true,
		Identity:     UserIdentity{TwitchLogin: "viewer1"},
		GroupCount:   3,
		DeletedCount: 2,
	}
	if gotCore != wantCore {
		t.Errorf("ExecuteBothReset(%d) core = %+v, want %+v", 7, gotCore, wantCore)
	}
	if !slices.Equal(got.DeletedNames, []string{"c1", "c2"}) {
		t.Errorf("ExecuteBothReset(%d).DeletedNames = %v, want %v", 7, got.DeletedNames, []string{"c1", "c2"})
	}
	if got.GroupResolution.TotalCount != 3 || got.GroupResolution.TrackedCount != 3 {
		t.Errorf("ExecuteBothReset(%d).GroupResolution = %+v, want tracked=3 total=3", 7, got.GroupResolution)
	}
}

func TestExecuteViewerResetNoIdentity(t *testing.T) {
	t.Parallel()

	svc := NewResetService(&resetFakeStore{}, func(context.Context, int64, int64, KickReason) error { return nil }, nil, nil)
	got, err := svc.ExecuteViewerReset(t.Context(), 1)
	if err != nil {
		t.Fatalf("ExecuteViewerReset(%d) returned error %v, want nil", 1, err)
	}
	if got.HasIdentity {
		t.Errorf("ExecuteViewerReset(%d).HasIdentity = %t, want %t", 1, got.HasIdentity, false)
	}
}

func TestExecuteCreatorResetKeepMembersSkipsKicks(t *testing.T) {
	t.Parallel()

	rec := &resetKickRecorder{}
	svc := NewResetService(&resetFakeStore{
		getCreatorFn: func(context.Context, int64) (Creator, bool, error) {
			return Creator{ID: "c1", OwnerTelegramID: 7}, true, nil
		},
		creatorGroups: map[string][]ManagedGroup{
			"c1": {{ChatID: 1001}, {ChatID: 1002}},
		},
		deleteCreatorCount: 1,
		deleteCreatorNames: []string{"creator-a"},
	}, rec.kick, nil, nil)

	got, err := svc.ExecuteCreatorReset(t.Context(), 7, CreatorResetKeepMembers)
	if err != nil {
		t.Fatalf("ExecuteCreatorReset keep returned error %v, want nil", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("kick calls = %v, want none", rec.calls)
	}
	if got.CreatorCleanup.ManagedGroupCount != 2 || got.CreatorCleanup.Action != CreatorResetKeepMembers {
		t.Fatalf("cleanup = %+v, want groups=2 action=keep_members", got.CreatorCleanup)
	}
}

func TestExecuteCreatorResetKickTrackedMembers(t *testing.T) {
	t.Parallel()

	rec := &resetKickRecorder{}
	svc := NewResetService(&resetFakeStore{
		getCreatorFn: func(context.Context, int64) (Creator, bool, error) {
			return Creator{ID: "c1", OwnerTelegramID: 7}, true, nil
		},
		creatorGroups: map[string][]ManagedGroup{
			"c1": {{ChatID: 1001}, {ChatID: 1002}},
		},
		trackedMemberIDs: map[int64][]int64{
			1001: {11, 12},
			1002: {13},
		},
		deleteCreatorCount: 1,
		deleteCreatorNames: []string{"creator-a"},
	}, rec.kick, nil, nil)

	got, err := svc.ExecuteCreatorReset(t.Context(), 7, CreatorResetKickTrackedMembers)
	if err != nil {
		t.Fatalf("ExecuteCreatorReset kick returned error %v, want nil", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("kick calls = %v, want none (cleanup should be queued)", rec.calls)
	}
	if got.CreatorCleanup.TargetedMembershipCount != 3 || !got.CreatorCleanup.Queued || got.CreatorCleanup.QueueFailed {
		t.Fatalf("cleanup = %+v, want targets=3 queued=true queue_failed=false", got.CreatorCleanup)
	}
}

func TestExecuteCreatorResetKickTrackedMembersContinuesOnFailures(t *testing.T) {
	t.Parallel()

	rec := &resetKickRecorder{failChat: map[int64]error{1001: errors.New("telegram failure")}}
	svc := NewResetService(&resetFakeStore{
		getCreatorFn: func(context.Context, int64) (Creator, bool, error) {
			return Creator{ID: "c1", OwnerTelegramID: 7}, true, nil
		},
		creatorGroups: map[string][]ManagedGroup{
			"c1": {{ChatID: 1001}, {ChatID: 1002}},
		},
		trackedMemberIDs: map[int64][]int64{
			1001: {11},
			1002: {12},
		},
		deleteCreatorCount: 1,
		deleteCreatorNames: []string{"creator-a"},
	}, rec.kick, nil, nil)

	got, err := svc.ExecuteCreatorReset(t.Context(), 7, CreatorResetKickTrackedMembers)
	if err != nil {
		t.Fatalf("ExecuteCreatorReset kick returned error %v, want nil", err)
	}
	if len(rec.calls) != 0 {
		t.Fatalf("kick calls = %v, want none (cleanup should be queued)", rec.calls)
	}
	if got.CreatorCleanup.TargetedMembershipCount != 2 || !got.CreatorCleanup.Queued || got.CreatorCleanup.QueueFailed {
		t.Fatalf("cleanup = %+v, want targets=2 queued=true queue_failed=false", got.CreatorCleanup)
	}
}

type resetFakeEventSubCleaner struct {
	deletedCreatorIDs []string
	err               error
}

func (f *resetFakeEventSubCleaner) DeleteEventSubsForCreator(_ context.Context, creatorID string) error {
	f.deletedCreatorIDs = append(f.deletedCreatorIDs, creatorID)
	return f.err
}

func TestDeleteCreatorDataCallsEventSubCleaner(t *testing.T) {
	t.Parallel()

	cleaner := &resetFakeEventSubCleaner{}
	st := &resetFakeStore{
		getCreatorFn: func(_ context.Context, _ int64) (Creator, bool, error) {
			return Creator{ID: "c1"}, true, nil
		},
		deleteCreatorCount: 1,
		deleteCreatorNames: []string{"creator-a"},
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, nil)
	svc.SetEventSubCleaner(cleaner)

	count, names, err := svc.DeleteCreatorData(t.Context(), 42)
	if err != nil {
		t.Fatalf("DeleteCreatorData(%d) returned error %v, want nil", 42, err)
	}
	if count != 1 || !slices.Equal(names, []string{"creator-a"}) {
		t.Errorf("DeleteCreatorData(%d) = (count=%d, names=%v), want (count=%d, names=%v)", 42, count, names, 1, []string{"creator-a"})
	}
	if !slices.Equal(cleaner.deletedCreatorIDs, []string{"c1"}) {
		t.Errorf("EventSub cleaner called with %v, want %v", cleaner.deletedCreatorIDs, []string{"c1"})
	}
}

func TestDeleteCreatorDataContinuesOnCleanerError(t *testing.T) {
	t.Parallel()

	cleaner := &resetFakeEventSubCleaner{err: errors.New("twitch down")}
	st := &resetFakeStore{
		getCreatorFn: func(_ context.Context, _ int64) (Creator, bool, error) {
			return Creator{ID: "c1"}, true, nil
		},
		deleteCreatorCount: 1,
		deleteCreatorNames: []string{"creator-a"},
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, slog.New(slog.DiscardHandler))
	svc.SetEventSubCleaner(cleaner)

	count, _, err := svc.DeleteCreatorData(t.Context(), 42)
	if err != nil {
		t.Fatalf("DeleteCreatorData(%d) returned error %v, want nil (cleaner failure is non-fatal)", 42, err)
	}
	if count != 1 {
		t.Errorf("DeleteCreatorData(%d) count = %d, want %d", 42, count, 1)
	}
}

func TestLoadScopesPropagatesError(t *testing.T) {
	t.Parallel()

	svc := NewResetService(
		&resetFakeStore{
			getIdentityFn: func(context.Context, int64) (UserIdentity, bool, error) {
				return UserIdentity{}, false, errors.New("boom")
			},
		},
		func(context.Context, int64, int64, KickReason) error { return nil },
		nil,
		nil,
	)
	_, err := svc.LoadScopes(t.Context(), 1)
	if err == nil {
		t.Fatal("LoadScopes(1) error = nil, want non-nil")
	}
}

type resetFakeTokenRevoker struct {
	revoked   []string
	refreshed []string
	revokeFn  func(ctx context.Context, token string) error
	refreshFn func(ctx context.Context, refreshToken string) (TokenResponse, error)
	err       error
}

func (f *resetFakeTokenRevoker) RevokeToken(ctx context.Context, token string) error {
	f.revoked = append(f.revoked, token)
	if f.revokeFn != nil {
		return f.revokeFn(ctx, token)
	}
	return f.err
}

type resetFakeTokenRevokerWithRefresh struct {
	*resetFakeTokenRevoker
}

func (f *resetFakeTokenRevokerWithRefresh) RefreshToken(ctx context.Context, refreshToken string) (TokenResponse, error) {
	f.refreshed = append(f.refreshed, refreshToken)
	if f.refreshFn != nil {
		return f.refreshFn(ctx, refreshToken)
	}
	return TokenResponse{}, errors.New("unexpected refresh")
}

type resetRecordingSink struct {
	evts []events.Event
}

func (s *resetRecordingSink) Emit(_ context.Context, evt events.Event) {
	s.evts = append(s.evts, evt)
}

func TestDeleteCreatorDataRevokesTokensBestEffort(t *testing.T) {
	t.Parallel()

	revoker := &resetFakeTokenRevoker{err: errors.New("twitch unavailable")}
	sink := &resetRecordingSink{}
	st := &resetFakeStore{
		getCreatorFn: func(_ context.Context, _ int64) (Creator, bool, error) {
			return Creator{ID: "c1", AccessToken: "at-1", RefreshToken: "rt-1"}, true, nil
		},
		deleteCreatorCount: 1,
		deleteCreatorNames: []string{"creator-a"},
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, slog.New(slog.DiscardHandler))
	svc.SetTokenRevoker(revoker)
	svc.SetObserver(sink)

	count, _, err := svc.DeleteCreatorData(t.Context(), 42)
	if err != nil {
		t.Fatalf("DeleteCreatorData() error = %v, want nil even if revoke fails", err)
	}
	if count != 1 {
		t.Fatalf("DeleteCreatorData() count = %d, want 1", count)
	}
	want := []string{"at-1", "rt-1"}
	if !slices.Equal(revoker.revoked, want) {
		t.Fatalf("revoked tokens = %v, want %v", revoker.revoked, want)
	}
	if len(sink.evts) != 2 || sink.evts[0].Name != events.NameTwitchTokenRevoke || sink.evts[0].Fields["kind"] != "access" || sink.evts[0].Outcome != "failed" ||
		sink.evts[1].Fields["kind"] != "refresh" || sink.evts[1].Outcome != "failed" {
		t.Fatalf("emitted events = %+v, want access/failed and refresh/failed", sink.evts)
	}

	// If DeleteCreatorData fails in Redis, tokens must NOT be revoked so the
	// stored creator record is not left with dead credentials.
	revokerFail := &resetFakeTokenRevoker{}
	stFail := &resetFakeStore{
		getCreatorFn: func(_ context.Context, _ int64) (Creator, bool, error) {
			return Creator{ID: "c1", AccessToken: "at-1", RefreshToken: "rt-1"}, true, nil
		},
		deleteCreatorErr: errors.New("redis down"),
	}
	svcFail := NewResetService(stFail, func(context.Context, int64, int64, KickReason) error { return nil }, nil, slog.New(slog.DiscardHandler))
	svcFail.SetTokenRevoker(revokerFail)
	if _, _, err := svcFail.DeleteCreatorData(t.Context(), 42); err == nil {
		t.Fatal("DeleteCreatorData(redis down) error = nil, want non-nil")
	}
	if len(revokerFail.revoked) != 0 {
		t.Fatalf("revoked tokens after failed delete = %v, want empty", revokerFail.revoked)
	}
}

func TestDeleteCreatorDataExpiredAccessRefreshesAndRevokes(t *testing.T) {
	t.Parallel()

	base := &resetFakeTokenRevoker{
		revokeFn: func(_ context.Context, token string) error {
			switch token {
			case "expired-at":
				return ErrTokenAlreadyInvalid
			case "fresh-at":
				return nil
			case "rotated-rt":
				return ErrTokenAlreadyInvalid
			default:
				return errors.New("unexpected token: " + token)
			}
		},
		refreshFn: func(_ context.Context, refreshToken string) (TokenResponse, error) {
			if refreshToken != "live-rt" {
				return TokenResponse{}, errors.New("unexpected refresh token")
			}
			return TokenResponse{AccessToken: "fresh-at", RefreshToken: "rotated-rt"}, nil
		},
	}
	revoker := &resetFakeTokenRevokerWithRefresh{resetFakeTokenRevoker: base}
	sink := &resetRecordingSink{}
	st := &resetFakeStore{
		getCreatorFn: func(_ context.Context, _ int64) (Creator, bool, error) {
			return Creator{ID: "c1", AccessToken: "expired-at", RefreshToken: "live-rt"}, true, nil
		},
		deleteCreatorCount: 1,
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, slog.New(slog.DiscardHandler))
	svc.SetTokenRevoker(revoker)
	svc.SetObserver(sink)

	if _, _, err := svc.DeleteCreatorData(t.Context(), 42); err != nil {
		t.Fatalf("DeleteCreatorData() error = %v", err)
	}
	if !slices.Equal(base.refreshed, []string{"live-rt"}) {
		t.Fatalf("refreshed = %v, want [live-rt]", base.refreshed)
	}
	if !slices.Equal(base.revoked, []string{"expired-at", "fresh-at", "rotated-rt"}) {
		t.Fatalf("revoked = %v, want [expired-at fresh-at rotated-rt]", base.revoked)
	}
	wantOutcomes := []string{"access:already_invalid", "access:ok", "refresh:already_invalid"}
	gotOutcomes := make([]string, 0, len(sink.evts))
	for _, evt := range sink.evts {
		if evt.Name == events.NameTwitchTokenRevoke {
			gotOutcomes = append(gotOutcomes, evt.Fields["kind"]+":"+evt.Outcome)
		}
	}
	if !slices.Equal(gotOutcomes, wantOutcomes) {
		t.Fatalf("revoke events = %v, want %v", gotOutcomes, wantOutcomes)
	}
}

func TestDeleteCreatorDataAlreadyDeadRefreshTokenStopsEarly(t *testing.T) {
	t.Parallel()

	base := &resetFakeTokenRevoker{
		revokeFn: func(_ context.Context, _ string) error {
			return ErrTokenAlreadyInvalid
		},
		refreshFn: func(_ context.Context, _ string) (TokenResponse, error) {
			return TokenResponse{}, ErrTokenAlreadyInvalid
		},
	}
	revoker := &resetFakeTokenRevokerWithRefresh{resetFakeTokenRevoker: base}
	sink := &resetRecordingSink{}
	st := &resetFakeStore{
		getCreatorFn: func(_ context.Context, _ int64) (Creator, bool, error) {
			return Creator{ID: "c1", AccessToken: "expired-at", RefreshToken: "dead-rt"}, true, nil
		},
		deleteCreatorCount: 1,
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, slog.New(slog.DiscardHandler))
	svc.SetTokenRevoker(revoker)
	svc.SetObserver(sink)

	if _, _, err := svc.DeleteCreatorData(t.Context(), 42); err != nil {
		t.Fatalf("DeleteCreatorData() error = %v", err)
	}
	if !slices.Equal(base.revoked, []string{"expired-at"}) {
		t.Fatalf("revoked = %v, want [expired-at] only", base.revoked)
	}
	wantOutcomes := []string{"access:already_invalid", "refresh:already_invalid"}
	gotOutcomes := make([]string, 0, len(sink.evts))
	for _, evt := range sink.evts {
		if evt.Name == events.NameTwitchTokenRevoke {
			gotOutcomes = append(gotOutcomes, evt.Fields["kind"]+":"+evt.Outcome)
		}
	}
	if !slices.Equal(gotOutcomes, wantOutcomes) {
		t.Fatalf("revoke events = %v, want %v", gotOutcomes, wantOutcomes)
	}
}

func TestDeleteCreatorDataRevokeTimeoutBoundsSlowTwitch(t *testing.T) {
	t.Parallel()

	revoker := &resetFakeTokenRevoker{
		revokeFn: func(ctx context.Context, _ string) error {
			<-ctx.Done()
			return ctx.Err()
		},
	}
	sink := &resetRecordingSink{}
	st := &resetFakeStore{
		getCreatorFn: func(_ context.Context, _ int64) (Creator, bool, error) {
			return Creator{ID: "c1", AccessToken: "at-1"}, true, nil
		},
		deleteCreatorCount: 1,
	}
	svc := NewResetService(st, func(context.Context, int64, int64, KickReason) error { return nil }, nil, slog.New(slog.DiscardHandler))
	svc.SetTokenRevoker(revoker)
	svc.SetObserver(sink)
	svc.SetTokenRevokeTimeout(20 * time.Millisecond)

	start := time.Now()
	if _, _, err := svc.DeleteCreatorData(t.Context(), 42); err != nil {
		t.Fatalf("DeleteCreatorData() error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("DeleteCreatorData() took %v, expected bounded timeout", elapsed)
	}
	if len(sink.evts) != 1 || sink.evts[0].Outcome != "failed" {
		t.Fatalf("events = %+v, want single access/failed event", sink.evts)
	}
}
