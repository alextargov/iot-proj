package organization

import (
	"context"
	"testing"

	"github.com/alextargov/iot-proj/components/orchestrator/internal/domain/user"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/model"
	"github.com/alextargov/iot-proj/components/orchestrator/internal/tenant"
)

type accessRepo struct {
	Repository
	org        *model.Organization
	listedUser string
	renamed    bool
}

func (r *accessRepo) GetOrg(context.Context, string) (*model.Organization, error) { return r.org, nil }
func (r *accessRepo) ListForUser(_ context.Context, id string) ([]*model.Organization, error) {
	r.listedUser = id
	return []*model.Organization{r.org}, nil
}
func (r *accessRepo) RenameOrg(context.Context, string, string) error { r.renamed = true; return nil }

func actorContext(id string) context.Context {
	ctx := context.WithValue(context.Background(), user.UserContextKey, &model.User{ID: id, Role: model.RoleAdmin})
	return tenant.SaveToContext(ctx, "selected-workspace")
}

func TestOrganizationListingUsesActorNotWorkspace(t *testing.T) {
	repo := &accessRepo{}
	svc := NewService(repo, nil)
	if _, err := svc.List(actorContext("actor")); err != nil {
		t.Fatal(err)
	}
	if repo.listedUser != "actor" {
		t.Fatalf("listed memberships for tenant instead of actor: %s", repo.listedUser)
	}
}

func TestOrganizationRequiresMembershipDespiteGlobalAdmin(t *testing.T) {
	repo := &accessRepo{org: &model.Organization{ID: "org", OwnerUserID: "owner"}}
	svc := NewService(repo, nil)
	if _, err := svc.Get(actorContext("unrelated"), "org"); err == nil {
		t.Fatal("unrelated user read organization")
	}
	if _, err := svc.Rename(actorContext("unrelated"), "org", "new name"); err == nil || repo.renamed {
		t.Fatal("unrelated user renamed organization")
	}
}

func TestViewerCannotManageOrganization(t *testing.T) {
	repo := &accessRepo{org: &model.Organization{ID: "org", OwnerUserID: "owner", Members: []model.OrganizationMember{{UserID: "member", Role: model.RoleViewer}}}}
	svc := NewService(repo, nil)
	if _, err := svc.Get(actorContext("member"), "org"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Rename(actorContext("member"), "org", "new name"); err == nil || repo.renamed {
		t.Fatal("VIEWER managed organization")
	}
}

func TestOwnerCannotBeDemotedOrRemoved(t *testing.T) {
	repo := &accessRepo{org: &model.Organization{ID: "org", OwnerUserID: "owner"}}
	svc := NewService(repo, nil)
	ctx := actorContext("owner")
	if _, err := svc.UpdateMemberRole(ctx, "org", "owner", model.RoleViewer); err == nil {
		t.Fatal("owner was demoted")
	}
	if _, err := svc.RemoveMember(ctx, "org", "owner"); err == nil {
		t.Fatal("owner was removed")
	}
	if _, err := svc.AddMember(ctx, model.AddOrganizationMemberInput{OrganizationID: "org", UserID: "owner", Role: model.RoleViewer}); err == nil {
		t.Fatal("owner was demoted via add-member upsert")
	}
}
