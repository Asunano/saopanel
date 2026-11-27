# syntax=docker/dockerfile:1
#
# saopanel image — multi-stage, FROM scratch (06 §4.1).
#
#   docker build -f deploy/Dockerfile -t saopanel:v0.1.0 .
#
# The build stage compiles both binaries; the runtime stage carries exactly one
# of them plus CA certificates. The SPA is already embedded in the binary, so
# there is no web server and no static file tree to mount.
#
# saopanel-agent is intentionally NOT in this image: container mode A manages
# remote nodes, and mode B runs the agent as a host systemd unit (06 §4.2).
# A privileged container with docker.sock is mode C and is not offered.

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
	&& mkdir -p /out/state \
	&& printf 'nobody:x:65534:65534:nobody:/opt/saopanel/state:/sbin/nologin\n' > /out/passwd \
	&& printf 'nobody:x:65534:\n' > /out/group

FROM scratch

# ACME and any outbound TLS need a trust store; scratch has none.
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

# A passwd entry keeps `id` and anything that resolves 65534 from failing.
COPY --from=build /out/passwd /etc/passwd
COPY --from=build /out/group /etc/group

COPY --from=build /out/saopanel /saopanel

# One root, and the volume is mounted on it (path-model §1). Only the state slot
# is written by the panel, so only it has to belong to the runtime user - a named
# volume inherits the ownership of the image path on first use.
COPY --from=build --chown=65534:65534 /out/state /opt/saopanel/state

USER 65534:65534

# data_dir is the installation root: the panel derives state/, log/ and the site
# tree from it (path-model §2). Only state/ is writable by the runtime user, and
# the volume is mounted on the root below.
ENV SAOPANEL_DATA=/opt/saopanel \
	SAOPANEL_LISTEN=:8080 \
	SAOPANEL_GOGC=50 \
	SAOPANEL_GOMEMLIMIT=64MiB

EXPOSE 8080

# No curl in scratch: the binary probes itself (cmd/saopanel/healthcheck.go).
# If you change the listen port, override this with your own address.
HEALTHCHECK --interval=30s --timeout=4s --start-period=15s --retries=3 \
	CMD ["/saopanel", "healthcheck", "-addr", "127.0.0.1:8080", "-timeout", "3s", "-quiet"]

ENTRYPOINT ["/saopanel"]
# No config file is baked in: -config is optional, env vars set the addresses.
CMD ["serve"]
