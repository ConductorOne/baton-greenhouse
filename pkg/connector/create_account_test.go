package connector

import (
	"context"
	"testing"

	"github.com/conductorone/baton-greenhouse/pkg/client"
	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/types/resource"
	"google.golang.org/protobuf/types/known/structpb"
)

type createClient struct {
	client.Client
	created models.User
}

func (c *createClient) CreateUserAccount(_ context.Context, email, firstName, lastName string) (*models.User, error) {
	u := c.created
	u.PrimaryEmail, u.FirstName, u.LastName = email, firstName, lastName
	return &u, nil
}

// CreateAccount returns the same resource shape List emits for that user.
func TestCreateAccountMatchesSyncShape(t *testing.T) {
	ctx := context.Background()
	fc := &createClient{created: models.User{ID: 42, EmployeeID: "E-42"}}
	profile, err := structpb.NewStruct(map[string]any{"email": "new@example.com", "first_name": "New", "last_name": "Hire"})
	if err != nil {
		t.Fatal(err)
	}

	resp, _, _, err := newUserBuilder(fc).CreateAccount(ctx, &v2.AccountInfo{Profile: profile}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := resp.(*v2.CreateAccountResponse_SuccessResult).Resource

	want, err := parseIntoUserResource(models.User{ID: 42, EmployeeID: "E-42", PrimaryEmail: "new@example.com", FirstName: "New", LastName: "Hire"})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetId().GetResource() != "42" || got.GetDisplayName() != want.GetDisplayName() {
		t.Fatalf("unexpected resource id/name: %v %q", got.GetId(), got.GetDisplayName())
	}
	if s := resource.GetStatus(got).GetStatus(); s != v2.Status_RESOURCE_STATUS_ENABLED {
		t.Fatalf("expected enabled status, got %v", s)
	}
	gotFields := resource.GetProfile(got).GetFields()
	wantFields := resource.GetProfile(want).GetFields()
	if len(gotFields) != len(wantFields) {
		t.Fatalf("profile keys differ: got %v, want %v", gotFields, wantFields)
	}
	for k, v := range wantFields {
		if gotFields[k].AsInterface() != v.AsInterface() {
			t.Fatalf("profile %q: got %v, want %v", k, gotFields[k].AsInterface(), v.AsInterface())
		}
	}
}
