package core

import (
	"errors"
	"fmt"
)

// MemberRole classifies a Telegram group member observed through an MTProto
// membership dump.
type MemberRole string

// Dumped member roles.
const (
	MemberRoleMember     MemberRole = "member"
	MemberRoleRestricted MemberRole = "restricted"
	MemberRoleAdmin      MemberRole = "admin"
	MemberRoleCreator    MemberRole = "creator"
)

// TelegramMember is one Telegram user observed through an MTProto membership dump.
type TelegramMember struct {
	TelegramUserID int64
	Username       string
	DisplayName    string
	IsBot          bool
	Role           MemberRole
}

// TelegramMemberStatusText normalizes a dumped member role into the persistence status field.
func TelegramMemberStatusText(member TelegramMember) string {
	if member.Role == "" {
		return string(MemberRoleMember)
	}
	return string(member.Role)
}

// BootstrapStageError reports the group-bootstrap stage that failed.
type BootstrapStageError struct {
	Stage string
	Err   error
}

func (e BootstrapStageError) Error() string {
	return fmt.Sprintf("%s: %v", e.Stage, e.Err)
}

func (e BootstrapStageError) Unwrap() error {
	return e.Err
}

// BootstrapStage returns the normalized bootstrap stage for err, if any.
func BootstrapStage(err error) (string, bool) {
	var stageErr BootstrapStageError
	if !errors.As(err, &stageErr) {
		return "", false
	}
	return stageErr.Stage, true
}
