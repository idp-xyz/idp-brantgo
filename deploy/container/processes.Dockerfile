# brant-api, brant-worker, brant-admin and brant-migrate. Nothing is compiled here: the build context is
# the unpacked release package (deploy/compose/compose.yaml).
FROM public.ecr.aws/docker/library/alpine:3.22@sha256:2e0b81d60597f449baa56dc25d355367869d2dca4cd57e866f1e2b52af3eb55f
COPY --chmod=0755 bin/ /opt/brant/bin/
COPY --chmod=0755 migrations/ /opt/brant/migrations/
COPY --chmod=0755 licenses/ /opt/brant/licenses/
COPY --chmod=0755 deploy/container/with-secrets.sh VERSION sbom.cdx.json /opt/brant/
ENV PATH=/opt/brant/bin:/usr/sbin:/usr/bin:/sbin:/bin
WORKDIR /opt/brant
USER 10001:10001
ENTRYPOINT ["/opt/brant/with-secrets.sh"]
