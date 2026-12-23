#!/bin/sh
# Runs docker compose for one installation of the package this file is in:
#
#   deploy/compose/site.sh /etc/idp-brant up -d
#
# The directory (new-site.sh makes it) holds all that is the installation's own: site.env, secrets/, tls/,
# ca/, web/, alertmanagers/ and, if the site needs more than site.env can say, compose.override.yaml. So an
# upgrade is the next package's site.sh with the same directory.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
BRANT_SITE=$(cd "$1" && pwd)
export BRANT_SITE
shift
if [ -f "$BRANT_SITE/compose.override.yaml" ]; then
  set -- -f "$BRANT_SITE/compose.override.yaml" "$@"
fi
exec docker compose --env-file "$here/../../VERSION" --env-file "$BRANT_SITE/site.env" -f "$here/compose.yaml" "$@"
