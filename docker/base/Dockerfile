FROM ghcr.io/anomalyco/opencode:2.4.5@sha256:43f16071bfdb76c734c30d9b93d56cbfd6702846f821ac28ada5d2dc386ba15a AS opencode
USER root
# Keep the pinned Alpine binary and its musl libraries together on Ubuntu.
# Do not patchelf the binary: OpenCode is a compiled Bun executable whose
# bundle is appended to the ELF file, and rewriting it segfaults on amd64.
RUN install -d /opt/mobius/opencode \
    && set -- /lib/ld-musl-*.so.1 \
    && cp -L "$1" /usr/lib/libstdc++.so.6 /usr/lib/libgcc_s.so.1 /usr/local/bin/opencode /opt/mobius/opencode/

# Install the Codex ACP adapter from its lock file, for the target platform:
# npm keeps only the Codex binary for the image's architecture.
FROM node:24.24.0-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8 AS codex
WORKDIR /opt/mobius/codex-acp
COPY docker/base/codex/package.json docker/base/codex/package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund \
    && install -d /opt/mobius/node/bin \
    && cp /usr/local/bin/node /opt/mobius/node/bin/node

# Install the Claude Code ACP adapter from its lock file, for the target
# platform: npm keeps only the Claude CLI binary for the image's architecture.
FROM node:24.24.0-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8 AS claude
WORKDIR /opt/mobius/claude-acp
COPY docker/base/claude/package.json docker/base/claude/package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund

# Cross-compile the runner natively instead of emulating Go for each platform.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS build
ARG TARGETOS TARGETARCH
WORKDIR /src/server
ENV GOTOOLCHAIN=local
COPY server/go.mod server/go.sum ./
COPY server/cmd/runner ./cmd/runner
COPY server/internal/runner ./internal/runner
COPY server/internal/nanoid ./internal/nanoid
COPY server/internal/secretstore ./internal/secretstore
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -o /mobius-runner ./cmd/runner

FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    git gh bash curl wget ca-certificates build-essential unzip tar coreutils \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 10001 --shell /bin/bash mobius \
    && install -d -o mobius -g mobius /workspace \
    && git config --system init.defaultBranch main \
    && git config --system pull.ff only
COPY --from=build /mobius-runner /mobius-runner
COPY --from=opencode /opt/mobius/opencode /opt/mobius/opencode
# Node stays off PATH: it runs only the Codex and Claude Code adapters, so
# projects keep their own toolchains.
COPY --from=codex /opt/mobius/node /opt/mobius/node
COPY --from=codex /opt/mobius/codex-acp /opt/mobius/codex-acp
COPY --from=claude /opt/mobius/claude-acp /opt/mobius/claude-acp
# Serve the binary's own interpreter path (/lib/ld-musl-<arch>.so.1) and point
# musl's loader at the bundled C++ runtime instead of Ubuntu's glibc libraries.
RUN set -- /opt/mobius/opencode/ld-musl-*.so.1 \
    && loader="${1##*/}" \
    && ln -s "$1" "/lib/$loader" \
    && echo /opt/mobius/opencode > "/etc/${loader%.so.1}.path" \
    && ln -s /opt/mobius/opencode/opencode /usr/local/bin/opencode \
    && printf '%s\n' '#!/bin/sh' 'exec /opt/mobius/node/bin/node /opt/mobius/codex-acp/node_modules/@agentclientprotocol/codex-acp/dist/index.js "$@"' > /usr/local/bin/codex-acp \
    && chmod 0755 /usr/local/bin/codex-acp \
    && printf '%s\n' '#!/bin/sh' 'exec /opt/mobius/node/bin/node /opt/mobius/claude-acp/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js "$@"' > /usr/local/bin/claude-acp \
    && chmod 0755 /usr/local/bin/claude-acp
COPY --from=build /src/server/internal/runner/licenses/ /usr/share/licenses/mobius/
COPY docker/base/mobius-prompt.sh /etc/profile.d/mobius-prompt.sh
EXPOSE 8081
USER mobius
WORKDIR /workspace
RUN opencode --version && codex-acp --version && claude-acp --version
ENTRYPOINT ["/mobius-runner"]

HEALTHCHECK --interval=10s --timeout=3s CMD ["/mobius-runner","healthcheck"]
