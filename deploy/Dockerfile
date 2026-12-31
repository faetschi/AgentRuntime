# edge, manager, egress and the admin commands. Build context: the repository root.
FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS build
WORKDIR /src
COPY deploy/trust-ca.sh /
RUN --mount=type=bind,source=deploy/ca,target=/ca sh /trust-ca.sh
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /agentruntime ./cmd/agentruntime

# Alpine rather than scratch for the health checks' wget.
FROM alpine:3@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /agentruntime /usr/local/bin/agentruntime
# New volumes at /data and /keys take these owners. The manager runs as root for the Docker socket (compose), without
# the right to ignore file permissions, so it reads the keys through the group, and /state is root's.
RUN mkdir /data /keys /state && chown 10001:10001 /data /keys && chmod 700 /data && chmod 750 /keys
USER 10001:10001
ENTRYPOINT ["agentruntime"]
