# PostgreSQL 16.16 and pgBackRest, which archives its write-ahead log and its backups to a store outside this
# host (deploy/backup). The build context is the unpacked release package. A later 16.x is taken by changing
# this line and the version below: it starts on the volume as it is (ops/runbook-deploy.md, section 4).
FROM public.ecr.aws/docker/library/postgres:16.16-alpine@sha256:e7642ac3e515e24afb33f63eb6a21f3326e4c0ae6110129f5ef206ee48502c93
# pgBackRest's package asks for a package named postgresql. This image has its server from source, so an
# empty package of that name and version stands for it.
RUN apk add --no-cache --virtual postgresql=16.16-r0 bash \
 && apk add --no-cache pgbackrest=2.60.1-r0 busybox-extras jq
COPY --chmod=0755 deploy/backup/ /opt/brant/backup/
COPY --chmod=0755 deploy/postgres/ /opt/brant/postgres/
COPY --chmod=0755 deploy/container/with-secrets.sh /opt/brant/
RUN ln -sf /opt/brant/backup/pgbackrest.conf /etc/pgbackrest/pgbackrest.conf \
 && install -d -o postgres -g postgres /var/lib/brant-backup
USER postgres
