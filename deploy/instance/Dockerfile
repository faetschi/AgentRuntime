# Build context: the repository root. Its files are mounted and written anew, never copied: COPY brings their ACLs along,
# which overrule even --chmod, and a clone inherits those of the folder it is in.
FROM golang:1.27-bookworm@sha256:d545147393d9f53226bb60624f0f53a6173493c9d3eb456ec800e15b9152036e AS go

FROM node:26-bookworm-slim@sha256:91800df00693b328158b9ed5ed77eb28d63afdba500fed37789eed57dc17e214

RUN apt-get update \
	&& apt-get install -y --no-install-recommends \
		build-essential ca-certificates curl gh git openssh-client python3 python3-pip python3-venv ripgrep \
	&& rm -rf /var/lib/apt/lists/*

COPY --from=go /usr/local/go /usr/local/go
RUN ln -s /usr/local/go/bin/go /usr/local/go/bin/gofmt /usr/local/bin/

# The system's certificates and the company's own. Most tools read the system's list; these have a list of their own:
# Node and npm, Python's requests, pip in a virtual environment, and programs that bring their own OpenSSL.
RUN --mount=type=bind,source=deploy/ca,target=/ca --mount=type=bind,source=deploy/trust-ca.sh,target=/trust-ca.sh sh /trust-ca.sh
ENV NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt \
	REQUESTS_CA_BUNDLE=/etc/ssl/certs/ca-certificates.crt \
	PIP_CERT=/etc/ssl/certs/ca-certificates.crt \
	SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt

# From a lock file, so every build gets the same dependencies.
RUN --mount=type=bind,source=deploy/instance/pi-roam,target=/from \
	install -D -m 644 -t /opt/pi-roam /from/package.json /from/package-lock.json \
	&& cd /opt/pi-roam && npm ci --no-audit --no-fund && npm cache clean --force \
	&& ln -s /opt/pi-roam/node_modules/@earendil-works/pi-roam/dist/pi-roam.js /usr/local/bin/pi-roam

# Maui, a look people can switch on (docs/operations.md). Not under plugins/: what is there is always on.
# The checksum is of the archive without its compression, which GitHub may change.
RUN mkdir -p /opt/agentruntime/optional/maui && cd /opt/agentruntime/optional/maui \
	&& curl -fsSL --retry 3 https://codeload.github.com/tanishqkancharla/pi-roam-maui/tar.gz/c35fba77494ed99f6cb9fa0a069b4faaa830d279 | gunzip >/tmp/maui.tar \
	&& echo "652265f6f5fe0337c824ad5f6ca844f60e53bae20d3ac73c428b1e0815e389a9  /tmp/maui.tar" | sha256sum -c \
	&& tar -xf /tmp/maui.tar --strip-components=1 --no-same-owner \
		--exclude=.github --exclude=screenshots --exclude=test --exclude=tools --exclude=AGENTS.md --exclude=README.md \
	&& rm /tmp/maui.tar \
	&& printf '%s\n' "Commit Mono, the font in fonts.ts, under the licence in OFL.txt:" \
		"Copyright (c) 2023 Eigil Nikolajsen (eigi0088@gmail.com)" \
		"Copyright 2023 Commit Mono authors (https://github.com/eigilnikolajsen/commit-mono)" >OFL-COPYRIGHT.txt

# uid and gid 1000: the manager starts the container as 1000:1000.
RUN userdel -r node && useradd --create-home --uid 1000 --user-group --shell /bin/bash pi

# Debian refuses `pip install --user` without this.
RUN printf '[global]\nbreak-system-packages = true\n' > /etc/pip.conf
# A login shell resets PATH; user-installed tools go last so they can't replace the image's.
RUN echo 'export PATH="$PATH:$HOME/.local/bin:$HOME/go/bin"' > /etc/profile.d/agentruntime.sh

# Both folders must be root's and writable by no one else, or Pi Roam refuses the policy.
RUN --mount=type=bind,source=deploy/instance,target=/from --mount=type=bind,source=plugins/bridge,target=/bridge \
	install -m 755 /from/start.sh /usr/local/bin/agentruntime-start \
	&& install -D -m 644 -t /etc/pi /from/pi.json \
	&& install -D -m 644 -t /opt/agentruntime/plugins/bridge /bridge/plugin.json /bridge/package.json /bridge/*.ts \
	&& chmod -R u=rwX,go=rX /etc/pi /opt/agentruntime

# The user writes only to the home and to /tmp, which are volumes with the disk limit. A new /tmp volume gets what the
# image has there, and could not delete root's files.
RUN find /tmp -mindepth 1 -delete && rm -rf /var/tmp && ln -s /tmp /var/tmp && chmod 755 /run/lock

ENV NPM_CONFIG_PREFIX=/home/pi/.local \
	PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/home/pi/.local/bin:/home/pi/go/bin \
	SHELL=/bin/bash \
	LANG=C.UTF-8
# Go programs use as many threads as the instance has CPUs, not as many as the server has. New ones do so by themselves,
# but not esbuild, with which Pi Roam builds its page at each start: with too many threads it took twice as long.
ENV GODEBUG=containermaxprocs=1
USER 1000:1000
WORKDIR /home/pi
EXPOSE 8799
CMD ["/usr/local/bin/agentruntime-start"]
