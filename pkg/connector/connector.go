// Package connector implements the Greenhouse connector for baton.
package connector

import (
	"context"
	"fmt"
	"io"

	"github.com/conductorone/baton-greenhouse/pkg/client"
	cfg "github.com/conductorone/baton-greenhouse/pkg/config"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/annotations"
	"github.com/conductorone/baton-sdk/pkg/connectorbuilder"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Connector implements the baton connector interface for Greenhouse.
type Connector struct {
	client client.Client
}

// ResourceSyncers returns a ResourceSyncer for each resource type that should be synced from the upstream service.
func (d *Connector) ResourceSyncers(_ context.Context) []connectorbuilder.ResourceSyncer {
	return []connectorbuilder.ResourceSyncer{
		newUserBuilder(d.client),
		newRoleBuilder(d.client),
	}
}

// Asset takes an input AssetRef and attempts to fetch it using the connector's authenticated http client
// It streams a response, always starting with a metadata object, following by chunked payloads for the asset.
func (d *Connector) Asset(_ context.Context, _ *v2.AssetRef) (string, io.ReadCloser, error) {
	return "", nil, nil
}

// Metadata returns metadata about the connector.
func (d *Connector) Metadata(_ context.Context) (*v2.ConnectorMetadata, error) {
	return &v2.ConnectorMetadata{
		DisplayName: "Greenhouse Connector",
		Description: "Connector to sync users to Greenhouse",
		AccountCreationSchema: &v2.ConnectorAccountCreationSchema{
			FieldMap: map[string]*v2.ConnectorAccountCreationSchema_Field{
				"email": {
					DisplayName: "Email",
					Required:    true,
					Description: "Email address of the user",
					Field: &v2.ConnectorAccountCreationSchema_Field_StringField{
						StringField: &v2.ConnectorAccountCreationSchema_StringField{},
					},
					Placeholder: "user@example.com",
					Order:       1,
				},
				"first_name": {
					DisplayName: "First Name",
					Required:    true,
					Description: "User's first name",
					Field: &v2.ConnectorAccountCreationSchema_Field_StringField{
						StringField: &v2.ConnectorAccountCreationSchema_StringField{},
					},
					Placeholder: "John",
					Order:       2,
				},
				"last_name": {
					DisplayName: "Last Name",
					Required:    true,
					Description: "User's last name",
					Field: &v2.ConnectorAccountCreationSchema_Field_StringField{
						StringField: &v2.ConnectorAccountCreationSchema_StringField{},
					},
					Placeholder: "Travolta",
					Order:       3,
				},
			},
		},
	}, nil
}

// Validate reads the first page of user roles and of users, both needed by every
// sync. With OAuth client credentials this also fetches a token, so bad credentials,
// a missing list scope, or an on-behalf-of user who is not a Site Admin (Greenhouse
// then returns no users) fail at setup rather than on the first sync.
func (d *Connector) Validate(ctx context.Context) (annotations.Annotations, error) {
	if _, _, _, err := d.client.ListUserRoles(ctx, ""); err != nil {
		return nil, fmt.Errorf("baton-greenhouse: failed to validate credentials: %w", err)
	}
	if _, _, _, err := d.client.ListUsers(ctx, ""); err != nil {
		return nil, fmt.Errorf("baton-greenhouse: failed to validate credentials: %w", err)
	}
	return nil, nil
}

// New returns a new instance of the connector. The auth method is the field group
// selected in the configuration: OAuth client credentials use Harvest v3, and the
// API token group uses Harvest v1. An empty auth method resolves to the API token
// group, so configurations that never selected one keep using v1.
func New(ctx context.Context, ghc *cfg.Greenhouse, authMethod string) (*Connector, error) {
	var (
		c   client.Client
		err error
	)

	switch authMethod {
	case cfg.OAuthClientCredsGroup:
		c, err = client.NewV3(ctx, ghc.GreenhouseClientId, ghc.GreenhouseClientSecret, ghc.OnBehalfOfUserId, ghc.BaseUrl)
	case cfg.APITokenGroup, "":
		c, err = client.NewV1(ctx, ghc.Username, ghc.On_behalf_of_email, ghc.BaseUrl)
	default:
		return nil, status.Errorf(codes.InvalidArgument,
			"baton-greenhouse: unknown auth method %q; use %q or %q", authMethod, cfg.APITokenGroup, cfg.OAuthClientCredsGroup)
	}
	if err != nil {
		return nil, fmt.Errorf("baton-greenhouse: unable to create a connector: %w", err)
	}

	return &Connector{
		client: c,
	}, nil
}
