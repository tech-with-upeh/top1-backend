package models

import (
	"time"
	"uuid"
)

// Business member statuses.
const (
	BusinessMemberStatusInvited = "invited"
	BusinessMemberStatusActive  = "active"
	BusinessMemberStatusRemoved = "removed"
)

// Business member roles. These are persisted as strings and are not ordered;
// the role a member holds decides whether they may represent the business for
// tier-2 verification.
const (
	BusinessRoleOwner     = "owner"
	BusinessRoleAdmin     = "admin"
	BusinessRoleCFO       = "cfo"
	BusinessRoleCTO       = "cto"
	BusinessRoleLegal     = "legal"
	BusinessRoleFinance   = "finance"
	BusinessRoleMarketing = "marketing"
	BusinessRoleEmployee  = "employee"
)

var businessRoles = map[string]struct{}{
	BusinessRoleOwner:     {},
	BusinessRoleAdmin:     {},
	BusinessRoleCFO:       {},
	BusinessRoleCTO:       {},
	BusinessRoleLegal:     {},
	BusinessRoleFinance:   {},
	BusinessRoleMarketing: {},
	BusinessRoleEmployee:  {},
}

// representativeRoles are the roles allowed to complete tier-2 identity
// verification on behalf of a business. Marketing/employee are view-only until
// a product decision says otherwise.
var representativeRoles = map[string]struct{}{
	BusinessRoleOwner:   {},
	BusinessRoleAdmin:   {},
	BusinessRoleCFO:     {},
	BusinessRoleCTO:     {},
	BusinessRoleLegal:   {},
	BusinessRoleFinance: {},
}

// businessVerificationRoles are the roles allowed to start tier-3 (business /
// registry) verification on behalf of the business.
var businessVerificationRoles = map[string]struct{}{
	BusinessRoleOwner:   {},
	BusinessRoleAdmin:   {},
	BusinessRoleCFO:     {},
	BusinessRoleLegal:   {},
	BusinessRoleFinance: {},
}

func IsValidBusinessRole(role string) bool {
	_, ok := businessRoles[role]
	return ok
}

func CanRepresentBusiness(role string) bool {
	_, ok := representativeRoles[role]
	return ok
}

func CanVerifyBusiness(role string) bool {
	_, ok := businessVerificationRoles[role]
	return ok
}

// BusinessMember is one person's link to a business, active or invited.
type BusinessMember struct {
	ID        uuid.UUID  `json:"id"`
	ProfileID uuid.UUID  `json:"profile_id"`
	UserID    *uuid.UUID `json:"user_id,omitempty"`
	Email     string     `json:"email"`
	Role      string     `json:"role"`
	Status    string     `json:"status"`
	InvitedBy *uuid.UUID `json:"invited_by,omitempty"`
	InvitedAt time.Time  `json:"invited_at"`
	JoinedAt  *time.Time `json:"joined_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}
