package organization

import (
	"context"
	"strings"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/apperrors"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/pkg/errors"
)

// Repository defines the data access the service needs.
type Repository interface {
	CreateOrg(ctx context.Context, org model.Organization) error
	ListForUser(ctx context.Context, userID string) ([]*model.Organization, error)
	GetOrg(ctx context.Context, id string) (*model.Organization, error)
	RenameOrg(ctx context.Context, id, name string) error
	DeleteOrg(ctx context.Context, id string) error
	AddMember(ctx context.Context, id, orgID, userID string, role model.Role) error
	UpdateMemberRole(ctx context.Context, orgID, userID string, role model.Role) error
	RemoveMember(ctx context.Context, orgID, userID string) error
}

// UUIDService generates UUIDs.
type UUIDService interface {
	Generate() string
}

type service struct {
	repo        Repository
	uuidService UUIDService
}

// NewService creates a new organization service.
func NewService(repo Repository, uuidService UUIDService) *service {
	return &service{repo: repo, uuidService: uuidService}
}

// Identity and workspace scope are different: creating/listing organizations
// must use the authenticated actor, never the selected team's tenant ID.
func currentUserID(ctx context.Context) (string, error) {
	actor, ok := ctx.Value(user.UserContextKey).(*model.User)
	if !ok || actor == nil || actor.ID == "" {
		return "", apperrors.NewUnauthorizedError("authentication required")
	}
	return actor.ID, nil
}

func organizationName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return "", errors.New("organization name must contain 1 to 128 bytes")
	}
	return name, nil
}

func (s *service) authorize(ctx context.Context, id string, admin bool) (*model.Organization, error) {
	actorID, err := currentUserID(ctx)
	if err != nil {
		return nil, err
	}
	org, err := s.repo.GetOrg(ctx, id)
	if err != nil {
		return nil, err
	}
	if org.OwnerUserID == actorID {
		return org, nil
	}
	for _, member := range org.Members {
		if member.UserID == actorID && (!admin || member.Role == model.RoleAdmin) {
			return org, nil
		}
	}
	return nil, apperrors.NewUnauthorizedError("organization access denied")
}

func (s *service) Create(ctx context.Context, input model.CreateOrganizationInput) (*model.Organization, error) {
	name, err := organizationName(input.Name)
	if err != nil {
		return nil, err
	}
	userID, err := currentUserID(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "while loading current user")
	}

	org := model.Organization{
		ID:          s.uuidService.Generate(),
		Name:        name,
		OwnerUserID: userID,
	}
	if err := s.repo.CreateOrg(ctx, org); err != nil {
		return nil, errors.Wrap(err, "while creating organization")
	}

	// The owner is automatically an ADMIN member.
	if err := s.repo.AddMember(ctx, s.uuidService.Generate(), org.ID, userID, model.RoleAdmin); err != nil {
		return nil, errors.Wrap(err, "while adding owner as member")
	}

	return s.repo.GetOrg(ctx, org.ID)
}

func (s *service) List(ctx context.Context) ([]*model.Organization, error) {
	userID, err := currentUserID(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "while loading current user")
	}
	return s.repo.ListForUser(ctx, userID)
}

func (s *service) Get(ctx context.Context, id string) (*model.Organization, error) {
	return s.authorize(ctx, id, false)
}

func (s *service) Rename(ctx context.Context, id, name string) (*model.Organization, error) {
	if _, err := s.authorize(ctx, id, true); err != nil {
		return nil, err
	}
	name, err := organizationName(name)
	if err != nil {
		return nil, err
	}
	if err := s.repo.RenameOrg(ctx, id, name); err != nil {
		return nil, errors.Wrap(err, "while renaming organization")
	}
	return s.repo.GetOrg(ctx, id)
}

func (s *service) Delete(ctx context.Context, id string) error {
	if _, err := s.authorize(ctx, id, true); err != nil {
		return err
	}
	return s.repo.DeleteOrg(ctx, id)
}

func (s *service) AddMember(ctx context.Context, input model.AddOrganizationMemberInput) (*model.Organization, error) {
	org, err := s.authorize(ctx, input.OrganizationID, true)
	if err != nil {
		return nil, err
	}
	role := input.Role
	if !role.IsValid() {
		return nil, errors.New("invalid member role")
	}
	if input.UserID == org.OwnerUserID && role != model.RoleAdmin {
		return nil, errors.New("the organization owner must remain an administrator")
	}
	if err := s.repo.AddMember(ctx, s.uuidService.Generate(), input.OrganizationID, input.UserID, role); err != nil {
		return nil, errors.Wrap(err, "while adding member")
	}
	return s.repo.GetOrg(ctx, input.OrganizationID)
}

func (s *service) UpdateMemberRole(ctx context.Context, orgID, userID string, role model.Role) (*model.Organization, error) {
	org, err := s.authorize(ctx, orgID, true)
	if err != nil {
		return nil, err
	}
	if userID == org.OwnerUserID && role != model.RoleAdmin {
		return nil, errors.New("the organization owner must remain an administrator")
	}
	if !role.IsValid() {
		return nil, errors.Errorf("invalid role %q", role)
	}
	if err := s.repo.UpdateMemberRole(ctx, orgID, userID, role); err != nil {
		return nil, errors.Wrap(err, "while updating member role")
	}
	return s.repo.GetOrg(ctx, orgID)
}

func (s *service) RemoveMember(ctx context.Context, orgID, userID string) (*model.Organization, error) {
	org, err := s.authorize(ctx, orgID, true)
	if err != nil {
		return nil, err
	}
	if userID == org.OwnerUserID {
		return nil, errors.New("the organization owner cannot be removed")
	}
	if err := s.repo.RemoveMember(ctx, orgID, userID); err != nil {
		return nil, errors.Wrap(err, "while removing member")
	}
	return s.repo.GetOrg(ctx, orgID)
}
