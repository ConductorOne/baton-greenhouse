![Baton Logo](./docs/images/baton-logo.png)

# `baton-greenhouse` [![Go Reference](https://pkg.go.dev/badge/github.com/conductorone/baton-greenhouse.svg)](https://pkg.go.dev/github.com/conductorone/baton-greenhouse) ![ci](https://github.com/conductorone/baton-greenhouse/actions/workflows/ci.yaml/badge.svg) ![verify](https://github.com/conductorone/baton-greenhouse/actions/workflows/verify.yaml/badge.svg)

`baton-greenhouse` is a connector for [Greenhouse](https://www.greenhouse.com/) built using the [Baton SDK](https://github.com/conductorone/baton-sdk).

Check out [Baton](https://github.com/conductorone/baton-sdk) to learn more the project in general.

# Getting Started

The connector supports two authentication methods:

- **OAuth client credentials (Harvest v3)**: create a **Harvest v3 (OAuth)** credential in Greenhouse (Configure > Dev Center > API Credential Management) and pass its Client ID and Client Secret with `--auth-method oauth-client-credentials`. Set `--on-behalf-of-user-id` to the numeric user ID of a Site Admin, since Greenhouse only lists users and roles for a Site Admin (a sync fails if it gets no users).
- **API token (Harvest v1, legacy)**: pass a Harvest API key with `--username`. Greenhouse deprecated Harvest v1/v2 with a published removal date of August 31, 2026; the exact cutoff depends on your organization, and Harvest v1 may already be off for yours (requests then fail with 401).

See [docs/connector.mdx](docs/connector.mdx) for the permissions each method needs.

## brew

```
brew install conductorone/baton/baton conductorone/baton/baton-greenhouse

# OAuth client credentials (Harvest v3)
baton-greenhouse --auth-method oauth-client-credentials \
  --greenhouse-client-id CLIENT_ID --greenhouse-client-secret CLIENT_SECRET \
  --on-behalf-of-user-id SITE_ADMIN_USER_ID

# API token (Harvest v1, legacy)
baton-greenhouse --username API_TOKEN

baton resources
```

## docker

```
docker run --rm -v $(pwd):/out \
  -e BATON_AUTH_METHOD=oauth-client-credentials \
  -e BATON_GREENHOUSE_CLIENT_ID=client-id -e BATON_GREENHOUSE_CLIENT_SECRET=client-secret \
  -e BATON_ON_BEHALF_OF_USER_ID=site-admin-user-id \
  public.ecr.aws/conductorone/baton-greenhouse:latest -f "/out/sync.c1z"
```

## source

```
git clone --depth 1 https://github.com/ConductorOne/baton-sdk && (cd baton-sdk && go install ./cmd/baton)
go install github.com/conductorone/baton-greenhouse/cmd/baton-greenhouse@main

baton-greenhouse --auth-method oauth-client-credentials \
  --greenhouse-client-id CLIENT_ID --greenhouse-client-secret CLIENT_SECRET \
  --on-behalf-of-user-id SITE_ADMIN_USER_ID

baton resources
```

# Data Model

`baton-greenhouse` will pull down information about the following resources:
  - Users
  - Roles for Job Permissions
  - Roles for Future Job Permissions

# Contributing, Support and Issues

We started Baton because we were tired of taking screenshots and manually
building spreadsheets. We welcome contributions, and ideas, no matter how
small&mdash;our goal is to make identity and permissions sprawl less painful for
everyone. If you have questions, problems, or ideas: Please open a GitHub Issue!

See [CONTRIBUTING.md](https://github.com/ConductorOne/baton/blob/main/CONTRIBUTING.md) for more details.

# `baton-greenhouse` Command Line Usage

```
baton-greenhouse

Usage:
  baton-greenhouse [flags]
  baton-greenhouse [command]

Available Commands:
  capabilities       Get connector capabilities
  completion         Generate the autocompletion script for the specified shell
  config             Get the connector config schema
  health-check       Check the health of a running connector
  help               Help about any command

Flags:
      --auth-method string                               ($BATON_AUTH_METHOD)
      --client-id string                                 The client ID used to authenticate with ConductorOne ($BATON_CLIENT_ID)
      --client-secret string                             The client secret used to authenticate with ConductorOne ($BATON_CLIENT_SECRET)
      --external-resource-c1z string                     The path to the c1z file to sync external baton resources with ($BATON_EXTERNAL_RESOURCE_C1Z)
      --external-resource-entitlement-id-filter string   The entitlement that external users, groups must have access to sync external baton resources ($BATON_EXTERNAL_RESOURCE_ENTITLEMENT_ID_FILTER)
      --external-resource-traits strings                 Resource type traits (e.g. "user", "group", "app") to sync and match from the external resource c1z. When unset the matcher falls back to user and group; passing this flag replaces the full set rather than adding to it. ($BATON_EXTERNAL_RESOURCE_TRAITS)
  -f, --file string                                      The path to the c1z file to sync with ($BATON_FILE) (default "sync.c1z")
      --greenhouse-client-id string                      required: The Client ID for Greenhouse Harvest API v3 OAuth2 authentication ($BATON_GREENHOUSE_CLIENT_ID)
      --greenhouse-client-secret string                  required: The Client Secret for Greenhouse Harvest API v3 OAuth2 authentication ($BATON_GREENHOUSE_CLIENT_SECRET)
      --health-check[=true|false]                        Enable the HTTP health check endpoint ($BATON_HEALTH_CHECK)
      --health-check-port int                            Port for the HTTP health check endpoint ($BATON_HEALTH_CHECK_PORT) (default 8081)
  -h, --help[=true|false]                                help for baton-greenhouse
      --http-timeout-seconds int                         HTTP client timeout in seconds (max 1800) ($BATON_HTTP_TIMEOUT_SECONDS) (default 300)
      --keep-previous-sync-c1z[=true|false]              Keep the previously synced c1z on disk to enable ETag replay across service-mode syncs (requires a connector that supports ETag replay; costs one c1z of local disk) ($BATON_KEEP_PREVIOUS_SYNC_C1Z)
      --log-format string                                The output format for logs: json, console ($BATON_LOG_FORMAT) (default "json")
      --log-level string                                 The log level: debug, info, warn, error ($BATON_LOG_LEVEL) (default "info")
      --log-level-debug-expires-at string                The timestamp indicating when debug-level logging should expire ($BATON_LOG_LEVEL_DEBUG_EXPIRES_AT)
      --log-path strings                                 The file path to write logs to ($BATON_LOG_PATH)
      --on-behalf-of-user-id string                      Optional. Numeric Greenhouse user ID to act as. Every request runs with this user's permissions and writes are attributed to them in the audit log. If empty, requests run as the credential's integration service user. ($BATON_ON_BEHALF_OF_USER_ID)
      --on_behalf_of_email string                        Email of the Site Admin user ($BATON_ON_BEHALF_OF_EMAIL)
      --otel-collector-endpoint string                   The endpoint of the OpenTelemetry collector to send observability data to (used for both tracing and logging if specific endpoints are not provided) ($BATON_OTEL_COLLECTOR_ENDPOINT)
      --parallel-sync[=true|false]                       Deprecated: use --workers instead. ($BATON_PARALLEL_SYNC)
  -p, --provisioning[=true|false]                        This must be set in order for provisioning actions to be enabled ($BATON_PROVISIONING)
      --skip-entitlements-and-grants[=true|false]        This must be set to skip syncing of entitlements and grants ($BATON_SKIP_ENTITLEMENTS_AND_GRANTS)
      --skip-full-sync[=true|false]                      This must be set to skip a full sync ($BATON_SKIP_FULL_SYNC)
      --storage-engine string                            The storage engine to use when opening the sync c1z file. Only pebble is supported; defaults to pebble when unset. ($BATON_STORAGE_ENGINE)
      --sync-resource-types strings                      The resource type IDs to sync ($BATON_SYNC_RESOURCE_TYPES)
      --sync-resources strings                           The resource IDs to sync ($BATON_SYNC_RESOURCES)
      --task-concurrency int                             The number of Baton tasks to run concurrently in service mode. Tasks may include sync, grant, revoke, and more. Minimum value is 1, maximum value is 100. ($BATON_TASK_CONCURRENCY) (default 3)
      --ticketing[=true|false]                           This must be set to enable ticketing support ($BATON_TICKETING)
      --username string                                  Legacy Harvest API key (Harvest v1). Greenhouse deprecated Harvest v1/v2 (removal date August 31, 2026); use OAuth client credentials instead. ($BATON_USERNAME)
  -v, --version[=true|false]                             version for baton-greenhouse
      --workers int                                      The number of sync workers to use. -1 for auto-detect, 0 for sequential, >0 for parallel ($BATON_WORKERS)

Use "baton-greenhouse [command] --help" for more information about a command.
```
