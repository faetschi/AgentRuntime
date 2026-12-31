# edge, manager, egress and the admin commands. Build context: the repository root.

FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS trusted
COPY deploy/trust-ca.sh /
RUN --mount=type=bind,source=deploy/ca,target=/ca sh /trust-ca.sh

# The admin pages that run in the browser. They end up as files in the binary: no Node on the server.
FROM node:26-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214 AS pages
COPY --from=trusted /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
ENV NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt
WORKDIR /src/web/admin
COPY web/admin/package.json web/admin/package-lock.json web/admin/.npmrc ./
RUN npm ci
COPY web/admin ./
RUN npm run build

FROM trusted AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd cmd
COPY internal internal
COPY --from=pages /src/internal/edge/app/dist internal/edge/app/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /agentruntime ./cmd/agentruntime

# Alpine rather than scratch for the health checks' wget.
FROM alpine:3@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /agentruntime /usr/local/bin/agentruntime
# New volumes at /data and /keys take these owners. The manager runs as root for the Docker socket (compose), without
# the right to ignore file permissions, so it reads the keys through the group.
RUN mkdir /data /keys && chown 10001:10001 /data /keys && chmod 700 /data && chmod 750 /keys
USER 10001:10001
ENTRYPOINT ["agentruntime"]
