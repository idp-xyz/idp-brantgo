#!/bin/sh
# Gives the database Brant's two roles and gives them and the superuser the passwords of the installation's
# secret files, before every start: a changed file is a changed password, and a database restored from a time
# before the change gets today's.
set -eu
exec psql -q -v ON_ERROR_STOP=1 -v db="$PGDATABASE" <<'SQL'
\set superuser_password `cat /run/secrets/db_superuser_password`
\set migrator_password `cat /run/secrets/db_migrator_password`
\set app_password `cat /run/secrets/db_app_password`
\i /opt/brant/postgres/00_roles.sql
ALTER ROLE postgres PASSWORD :'superuser_password';
ALTER ROLE brant_migrator PASSWORD :'migrator_password';
ALTER ROLE brant_app PASSWORD :'app_password';
SQL
