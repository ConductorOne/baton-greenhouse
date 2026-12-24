package connector

import (
	"testing"

	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
)

// Profile and status are set on the resource itself, not on the user trait.
func TestParseIntoUserResourceSetsResourceAttributes(t *testing.T) {
	for _, tc := range []struct {
		deactivated bool
		want        v2.Status_ResourceStatus
	}{
		{false, v2.Status_RESOURCE_STATUS_ENABLED},
		{true, v2.Status_RESOURCE_STATUS_DISABLED},
	} {
		r, err := parseIntoUserResource(models.User{ID: 3, FirstName: "A", LastName: "B", SiteAdmin: true, Deactivated: tc.deactivated})
		if err != nil {
			t.Fatal(err)
		}
		if got := r.GetStatus().GetStatus(); got != tc.want {
			t.Fatalf("deactivated=%v: expected status %s, got %s", tc.deactivated, tc.want, got)
		}
		if !r.GetProfile().GetFields()["is_admin"].GetBoolValue() || r.GetProfile().GetFields()["first_name"].GetStringValue() != "A" {
			t.Fatalf("expected resource-level profile, got %v", r.GetProfile())
		}
	}

	role, err := createRoleResource("9", "Job Admin: Standard", roleTypeJobAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if role.GetProfile().GetFields()["id"].GetStringValue() != "9" {
		t.Fatalf("expected role profile on the resource, got %v", role.GetProfile())
	}
}
