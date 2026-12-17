#!/bin/bash
# End-to-end check of baton-greenhouse against the mock in cmd/test-server.
# Expects the connector and baton on PATH-relative paths given by CONNECTOR and
# BATON, the mock already running at BATON_BASE_URL, and the auth env vars for
# one auth method (see .github/workflows/ci.yaml). Revoking Site Admin cannot
# be undone, so this replaces the shared grant/revoke/re-grant sync test.
set -euo pipefail

CONNECTOR="${CONNECTOR:-./baton-greenhouse}"
BATON="${BATON:-baton}"
FILE="${FILE:-sync.c1z}"
EXPECT_USERS="${EXPECT_USERS:?}"
EXPECT_ROLES="${EXPECT_ROLES:?}"
EXPECT_GRANTS="${EXPECT_GRANTS:?}"

sync() { rm -f "$FILE"; "$CONNECTOR" --file "$FILE"; }
count() { "$BATON" resources --file "$FILE" --output-format json | jq "[.resources[] | select(.resource.id.resourceType==\"$1\")] | length"; }
grants() { "$BATON" grants --file "$FILE" --output-format json | jq '.grants | length'; }
site_admins() { "$BATON" grants --file "$FILE" --entitlement role:site_admin:assigned --output-format json | jq -r '[.grants[]?.principal.id.resource] | join(" ")'; }

echo "::group::Bad credentials are rejected"
if [ "${BATON_AUTH_METHOD:-}" = "oauth-client-credentials" ]; then
  bad=(env BATON_GREENHOUSE_CLIENT_SECRET=invalid)
else
  bad=(env BATON_USERNAME=invalid)
fi
set +e
out=$("${bad[@]}" "$CONNECTOR" --file bad.c1z 2>&1)
code=$?
set -e
if [ "$code" -eq 0 ] || ! grep -q "Unauthenticated" <<<"$out"; then
  echo "$out" | tail -20
  echo "::error::sync with bad credentials should fail with Unauthenticated (exit $code)"
  exit 1
fi
echo "::endgroup::"

echo "::group::Sync"
sync
users=$(count user); roles=$(count role); total=$(grants)
echo "users=$users roles=$roles grants=$total"
if [ "$users" != "$EXPECT_USERS" ] || [ "$roles" != "$EXPECT_ROLES" ] || [ "$total" != "$EXPECT_GRANTS" ]; then
  echo "::error::unexpected counts (expected users=$EXPECT_USERS roles=$EXPECT_ROLES grants=$EXPECT_GRANTS)"
  exit 1
fi
echo "::endgroup::"

echo "::group::Revoke Site Admin"
# Skip user 1: it is the on-behalf-of admin for v1 writes.
principal=$(site_admins | tr ' ' '\n' | grep -vx 1 | head -n1)
if [ -z "$principal" ]; then
  echo "::error::no site admin to revoke"; exit 1
fi
grant_id=$("$BATON" grants --file "$FILE" --entitlement role:site_admin:assigned --output-format json |
  jq -r --arg p "$principal" '.grants[] | select(.principal.id.resource == $p) | .grant.id')
"$CONNECTOR" --file "$FILE" --revoke-grant "$grant_id"
sync
if site_admins | tr ' ' '\n' | grep -qx "$principal"; then
  echo "::error::user $principal is still a site admin after revoke"; exit 1
fi
echo "::endgroup::"

echo "::group::Create account"
email="ci-created@example.com"
"$CONNECTOR" --file "$FILE" --create-account-login "$email" --create-account-email "$email" \
  --create-account-profile "{\"email\":\"$email\",\"first_name\":\"CI\",\"last_name\":\"Created\"}"
sync
if ! "$BATON" resources --file "$FILE" --output-format json |
  jq -e --arg e "$email" '[.resources[] | select(.resource.id.resourceType=="user") | .resource.annotations[]? | .emails[]?.address] | index($e)' >/dev/null; then
  echo "::error::created account $email not found after sync"; exit 1
fi
echo "::endgroup::"

echo "test-server e2e passed"
