package connector

import (
	"fmt"

	"github.com/conductorone/baton-greenhouse/pkg/models"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/types/resource"
)

func parseIntoUserResource(user models.User) (*v2.Resource, error) {
	profile := map[string]interface{}{
		"first_name":  user.FirstName,
		"last_name":   user.LastName,
		"employee_id": user.EmployeeID,
		"is_admin":    user.SiteAdmin,
	}

	traitOptions := []resource.UserTraitOption{
		resource.WithEmployeeID(user.EmployeeID),
		resource.WithEmail(user.PrimaryEmail, true),
	}

	status := v2.Status_RESOURCE_STATUS_ENABLED
	if user.Deactivated {
		status = v2.Status_RESOURCE_STATUS_DISABLED
	}

	userResource, err := resource.NewUserResource(
		fmt.Sprintf("%s %s", user.FirstName, user.LastName),
		userResourceType,
		user.ID,
		traitOptions,
		resource.WithResourceProfile(profile),
		resource.WithResourceStatus(status, ""),
	)
	if err != nil {
		return nil, fmt.Errorf("cannot make user resource from user «%s %s» (id «%d»): %w", user.FirstName, user.LastName, user.ID, err)
	}

	return userResource, nil
}
