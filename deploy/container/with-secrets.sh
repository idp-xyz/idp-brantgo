#!/bin/sh
# Runs a process with its secrets: for every variable SECRET_<NAME>, which holds the path of a file, the
# process gets the variable <NAME> with what the file holds. So a secret is in a file and in the process that
# needs it, not in the compose file, an image or what docker inspect shows.
set -eu
for name in $(env | sed -n 's/^SECRET_\([A-Z0-9_]*\)=.*/\1/p'); do
  eval "path=\$SECRET_$name"
  value=$(cat "$path")
  export "$name=$value"
  unset "SECRET_$name"
done
exec "$@"
