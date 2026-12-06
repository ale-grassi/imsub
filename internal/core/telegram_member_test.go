package core

import (
	"errors"
	"testing"
)

func TestBootstrapStageExtractsWrappedStageError(t *testing.T) {
	t.Parallel()

	stage, ok := BootstrapStage(errors.Join(errors.New("wrapper"), BootstrapStageError{Stage: "join_failed", Err: errors.New("boom")}))
	if !ok || stage != "join_failed" {
		t.Fatalf("BootstrapStage() = (%q, %v), want (%q, true)", stage, ok, "join_failed")
	}
}

func TestBootstrapStageNotFound(t *testing.T) {
	t.Parallel()

	stage, ok := BootstrapStage(errors.New("plain error"))
	if ok || stage != "" {
		t.Fatalf("BootstrapStage() = (%q, %v), want (\"\", false)", stage, ok)
	}
}

func TestTelegramMemberStatusTextDefaultsToMember(t *testing.T) {
	t.Parallel()

	if got := TelegramMemberStatusText(TelegramMember{}); got != string(MemberRoleMember) {
		t.Fatalf("TelegramMemberStatusText(TelegramMember{}) = %q, want %q", got, MemberRoleMember)
	}
}

func TestTelegramMemberStatusTextUsesRole(t *testing.T) {
	t.Parallel()

	if got := TelegramMemberStatusText(TelegramMember{Role: MemberRoleAdmin}); got != string(MemberRoleAdmin) {
		t.Fatalf("TelegramMemberStatusText(admin) = %q, want %q", got, MemberRoleAdmin)
	}
}
