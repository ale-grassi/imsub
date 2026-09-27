package mtproto

import (
	"errors"
	"testing"

	"github.com/gotd/td/telegram/peers"
	"github.com/gotd/td/telegram/peers/members"

	"imsub/internal/core"
)

func TestNewRejectsInvalidConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		appID   int
		appHash string
		session string
		wantErr error
	}{
		{name: "invalid app id", appHash: "hash", session: "c2Vzc2lvbg==", wantErr: errInvalidAppID},
		{name: "missing app hash", appID: 1, session: "c2Vzc2lvbg==", wantErr: errAppHashRequired},
		{name: "empty session", appID: 1, appHash: "hash", session: "", wantErr: errSessionEmpty},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := New(tc.appID, tc.appHash, tc.session)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("New() error = %v, want errors.Is(_, %v)=true", err, tc.wantErr)
			}
		})
	}
}

func TestRoleFromStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		status      members.Status
		wantRole    core.MemberRole
		wantInclude bool
	}{
		{status: members.Plain, wantRole: core.MemberRoleMember, wantInclude: true},
		{status: members.Creator, wantRole: core.MemberRoleCreator, wantInclude: true},
		{status: members.Admin, wantRole: core.MemberRoleAdmin, wantInclude: true},
		{status: members.Banned, wantRole: core.MemberRoleRestricted, wantInclude: false},
		{status: members.Left, wantRole: core.MemberRoleRestricted, wantInclude: false},
	}

	for _, tc := range tests {
		gotRole, gotInclude := roleFromStatus(tc.status)
		if gotRole != tc.wantRole || gotInclude != tc.wantInclude {
			t.Fatalf("roleFromStatus(%v) = (%q, %v), want (%q, %v)", tc.status, gotRole, gotInclude, tc.wantRole, tc.wantInclude)
		}
	}
}

func TestPeerManagerOptionsCachesUsers(t *testing.T) {
	t.Parallel()

	if _, ok := peerManagerOptions().Cache.(*peers.InmemoryCache); !ok {
		t.Fatalf("Cache = %T, want *peers.InmemoryCache so member dumps reuse page users", peerManagerOptions().Cache)
	}
}
