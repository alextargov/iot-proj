package model

import "time"

// Organization is a shared workspace with explicit membership and member roles.
// Personal resources remain scoped to users.id; shared resources use the org ID.
type Organization struct {
	ID          string
	Name        string
	OwnerUserID string
	Members     []OrganizationMember
	CreatedAt   *time.Time
	UpdatedAt   *time.Time
}

// OrganizationMember is a user's membership (and role) within an organization.
type OrganizationMember struct {
	ID             string
	OrganizationID string
	UserID         string
	Username       string
	Role           Role
	CreatedAt      *time.Time
}

// CreateOrganizationInput is the input for creating an organization.
type CreateOrganizationInput struct {
	Name string
}

// AddOrganizationMemberInput is the input for adding a member to an org.
type AddOrganizationMemberInput struct {
	OrganizationID string
	UserID         string
	Role           Role
}
