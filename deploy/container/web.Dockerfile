# nginx in front of the API with the workbench's files. The build context is an unpacked release package
# that was made with the workbench (make release WEB=...).
FROM public.ecr.aws/nginx/nginx-unprivileged:stable-alpine@sha256:c3fc8fa482be50ef709c6438eb1bc98d50dbfe5a9b48be90711b8814f4dfd701
COPY --chmod=0755 web/ /usr/share/nginx/html/
COPY --chmod=0755 web.csp /etc/brant/web.csp
COPY --chmod=0755 deploy/nginx/brant.conf.template /etc/nginx/templates/default.conf.template
COPY --chmod=0755 deploy/nginx/web-csp.envsh /docker-entrypoint.d/16-web-csp.envsh
# Only these variables are put into the template, and nginx resolves names with the container's own resolver.
ENV NGINX_ENVSUBST_FILTER=^(BRANT_|NGINX_LOCAL_RESOLVERS) NGINX_ENTRYPOINT_LOCAL_RESOLVERS=1
