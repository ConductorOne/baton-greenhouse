package config

import (
	"github.com/conductorone/baton-sdk/pkg/field"
)

// Auth method (field group) names. The SDK passes the selected one to the connector
// as the auth method. A configuration with no auth method resolves to the default
// group, the v1 API token, so configurations that never selected one keep working.
const (
	APITokenGroup         = "api-token"
	OAuthClientCredsGroup = "oauth-client-credentials" //nolint:gosec // field group name, not a credential
)

var (
	usernameField = field.StringField(
		"username",
		field.WithDisplayName("Greenhouse username (API token)"),
		field.WithDescription("Legacy Harvest API key (Harvest v1). Greenhouse deprecated Harvest v1/v2 (removal date August 31, 2026); use OAuth client credentials instead."),
		field.WithIsSecret(true),
	)
	onBehalfOfEmailField = field.StringField(
		"on_behalf_of_email",
		field.WithDisplayName("On behalf of"),
		field.WithDescription("Email of the Site Admin user"),
	)
	clientIDField = field.StringField(
		"greenhouse-client-id",
		field.WithDisplayName("Greenhouse Client ID"),
		field.WithDescription("The Client ID for Greenhouse Harvest API v3 OAuth2 authentication"),
		field.WithRequired(true),
	)
	clientSecretField = field.StringField(
		"greenhouse-client-secret",
		field.WithDisplayName("Greenhouse Client Secret"),
		field.WithDescription("The Client Secret for Greenhouse Harvest API v3 OAuth2 authentication"),
		field.WithRequired(true),
		field.WithIsSecret(true),
	)
	onBehalfOfUserIDField = field.StringField(
		"on-behalf-of-user-id",
		field.WithDisplayName("On behalf of (User ID)"),
		field.WithDescription(
			"Optional. Numeric Greenhouse user ID to act as. Every request runs with this user's permissions "+
				"and writes are attributed to them in the audit log. "+
				"If empty, requests run as the credential's integration service user.",
		),
	)
	BaseURLField = field.StringField(
		"base-url",
		field.WithDescription("Override the Greenhouse API URL (for testing)"),
		field.WithHidden(true),
		field.WithExportTarget(field.ExportTargetCLIOnly),
	)

	// FieldRelationships defines relationships between the fields listed in
	// ConfigurationFields that can be automatically validated. For example, a
	// username and password can be required together, or an access token can be
	// marked as mutually exclusive from the username password pair.
	FieldRelationships = []field.SchemaFieldRelationship{}
)

// Config defines the configuration fields for the Greenhouse connector.
//
//go:generate go run ./gen
var Config = field.NewConfiguration(
	[]field.SchemaField{
		usernameField,
		onBehalfOfEmailField,
		clientIDField,
		clientSecretField,
		onBehalfOfUserIDField,
		BaseURLField,
	},
	field.WithConnectorDisplayName("Greenhouse"),
	field.WithHelpUrl("/docs/baton/greenhouse"),
	field.WithIconUrl("/static/app-icons/greenhouse.svg"),
	field.WithFieldGroups([]field.SchemaFieldGroup{
		{
			Name:        APITokenGroup,
			DisplayName: "API token (Harvest v1, legacy)",
			HelpText:    "Legacy Harvest API key. Greenhouse deprecated Harvest v1/v2 (removal August 31, 2026; cutoffs vary by organization); it may already fail with 401.",
			Fields:      []field.SchemaField{usernameField, onBehalfOfEmailField, BaseURLField},
			// Default, so a configuration with no auth method resolves to the v1 token.
			Default: true,
		},
		{
			Name:        OAuthClientCredsGroup,
			DisplayName: "OAuth client credentials (Harvest v3)",
			HelpText:    "Authenticate with a Harvest v3 (OAuth) credential's client ID and client secret.",
			Fields:      []field.SchemaField{clientIDField, clientSecretField, onBehalfOfUserIDField, BaseURLField},
		},
	}),
)

// ValidateConfig is run after the configuration is loaded. Required fields are
// checked by the SDK against the selected field group, so nothing else is needed.
func ValidateConfig(_ *Greenhouse) error {
	return nil
}
