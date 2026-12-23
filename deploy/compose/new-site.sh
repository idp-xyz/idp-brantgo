#!/bin/sh
# Makes the directory of a new installation: deploy/compose/new-site.sh /etc/idp-brant
#
# It holds site.env to fill in, new random passwords for the three database roles, and the passphrase the
# backups are encrypted with. Take a copy of secrets/ to a place that is neither this host nor the store of
# the backups before anything is running: without the passphrase no backup can be read again.
#
# The directory is for its owner alone. The files in it are readable, because the containers they are given
# to run as different users.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
umask 077
mkdir "$1" # fails when the directory exists: nothing here is made twice
cd "$1"
umask 022
mkdir secrets tls ca web alertmanagers
cp "$here/site.env.example" site.env
random() { od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n'; }
for name in db_superuser_password db_migrator_password db_app_password; do
  random > "secrets/$name"
done
cat > secrets/backup_repository.conf <<CONF
[global]
repo1-cipher-pass=$(random)
repo1-s3-key=
repo1-s3-key-secret=
CONF
echo "$PWD is made. Fill in site.env, tls/ and the store's key in secrets/backup_repository.conf;"
echo "then keep a copy of secrets/ apart from this host and from the store."
