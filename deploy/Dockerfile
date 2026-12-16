# syntax=docker/dockerfile:1
#
# saopanel image: the control plane and the node agent in one container.
#
#   docker build -f deploy/Dockerfile -t saopanel:v0.1.0 .
#
# Both processes ship together because a single container is a legitimate
# deployment shape: the agent owns the trees inside this container and the panel
# serves the UI, and they meet over loopback (deploy/entrypoint.sh). The earlier
# image left the agent out on the theory that only a host unit should own system
# state; that theory cost the container every node-level feature for no security
# gain — the container is unprivileged either way, and it cannot touch the host
# no matter how many of the two binaries run inside it.
#
# What the container still cannot do is systemd: no systemctl, no unit lifecycle.
# Starting an app or reloading nginx therefore fails here and has to happen on a
# host agent (deploy/README.md, "container modes").
#
# The runtime stage carries both prebuilt binaries: the build stage compiles,
# the runtime ships. `make docker` / the release pipeline drives it.

FROM golang:1.23-bookworm AS build

ARG VERSION=0.1.0-dev
ARG COMMIT=none
ARG BUILD_TIME=unknown
# Override behind a slow/blocked proxy, e.g.:
#   docker build --build-arg GOPROXY=https://goproxy.cn,direct ...
ARG GOPROXY=https://proxy.golang.org,direct

WORKDIR /src
ENV CGO_ENABLED=0 \
	GOPROXY=${GOPROXY}

# Dependencies first: go.mod/go.sum rarely change, the source changes often.
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT} -X main.BuildTime=${BUILD_TIME}" \
		-o /out/saopanel ./cmd/saopanel \
	&& go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X main.Version=${VERSION} -X main.Commit=${COMMIT} -X main.BuildTime=${BUILD_TIME}" \
		-o /out/saopanel-agent ./cmd/agent

# Alpine rather than scratch: the entrypoint is a shell script, and the agent
# needs a shell for nothing else but the container does need /bin/sh to start two
# processes and to stop them together.
FROM alpine:3.20

# ACME and any outbound TLS need a trust store; tzdata keeps log timestamps
# readable for the operator.
RUN apk add --no-cache ca-certificates tzdata util-linux

# The accounts the app manifests name in runtime.user, plus the group the
# database packages share with the panel (runtime.group: saopanel-db). On a
# host, install.sh creates them; a container has no install.sh, so the image is
# the deployment. Without them php-fpm, the database servers and Redis would
# fall back to root, and they refuse or must not run as root.
#
# The panel itself still runs as root inside this unprivileged container, so the
# saopanel-db membership is not what grants it access here; it is present so the
# same unit/package contract and manual `setpriv` runs behave like a host.
RUN addgroup -S saopanel-db \
    && addgroup -S saopanel && adduser -S -D -H -G saopanel saopanel \
    && addgroup saopanel saopanel-db \
    && addgroup -S www-php && adduser -S -D -H -G www-php www-php \
    && addgroup saopanel www-php \
    && addgroup -S mysql && adduser -S -D -H -G mysql mysql \
    && addgroup mysql saopanel-db \
    && addgroup -S postgres && adduser -S -D -H -G postgres postgres \
    && addgroup postgres saopanel-db \
    && addgroup -S redis && adduser -S -D -H -G redis redis \
    && addgroup redis saopanel-db \
    && addgroup -S memcached && adduser -S -D -H -G memcached memcached \
    && addgroup -S www-node && adduser -S -D -H -G www-node www-node \
    && mkdir -p /run/saopanel/redis \
    && chown redis:saopanel-db /run/saopanel/redis \
    && chmod 2770 /run/saopanel/redis \
    && mkdir -p /opt/saopanel/www /opt/saopanel/log/apps /opt/saopanel/data \
    && chown -R www-php:www-php /opt/saopanel/www

COPY --from=build /out/saopanel /usr/local/bin/saopanel
COPY --from=build /out/saopanel-agent /usr/local/bin/saopanel-agent
COPY deploy/entrypoint.sh /usr/local/bin/entrypoint
RUN chmod 0755 /usr/local/bin/entrypoint

# Root inside the container, on purpose: the agent chowns the trees it creates
# (site roots go to www-php, which exists only on a host install) and writes the
# app store's files. The container is not privileged and mounts no host path
# besides the data volume, so "root inside" is root over this container's own
# filesystem.
#
# The installation root is one directory (path-model §1); the volume mounts on
# it, so state, apps, sites and logs survive a new image.
ENV SAOPANEL_ROOT=/opt/saopanel \
	SAOPANEL_LISTEN=:8080 \
	SAOPANEL_GOGC=50 \
	SAOPANEL_GOMEMLIMIT=64MiB

EXPOSE 8080

# The binary probes itself, so the image needs no curl.
HEALTHCHECK --interval=30s --timeout=4s --start-period=20s --retries=3 \
	CMD ["/usr/local/bin/saopanel", "healthcheck", "-addr", "127.0.0.1:8080", "-timeout", "3s", "-quiet"]

ENTRYPOINT ["/usr/local/bin/entrypoint"]
