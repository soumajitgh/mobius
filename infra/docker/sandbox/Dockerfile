FROM ghcr.io/anomalyco/opencode:2.7.0@sha256:eec89022e4457f0d8039f279ac30a12724c705a78f5d24ed57cbca2db0d7739c AS opencode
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
COPY infra/docker/sandbox/codex/package.json infra/docker/sandbox/codex/package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund \
    && install -d /opt/mobius/node/bin /opt/mobius/node/lib/node_modules \
    && cp /usr/local/bin/node /opt/mobius/node/bin/node \
    && cp -R /usr/local/lib/node_modules/npm /opt/mobius/node/lib/node_modules/npm

# Install the Claude Code ACP adapter from its lock file, for the target
# platform: npm keeps only the Claude CLI binary for the image's architecture.
FROM node:24.24.0-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8 AS claude
WORKDIR /opt/mobius/claude-acp
COPY infra/docker/sandbox/claude/package.json infra/docker/sandbox/claude/package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund

# Download the pinned Antigravity CLI for the target architecture and verify its
# SHA-256 digest. make harness-catalog updates the version and both digests.
FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391 AS antigravity
ARG TARGETARCH
ARG ANTIGRAVITY_VERSION=1.6.4
ARG ANTIGRAVITY_SHA256_X64=67034c90fbd89a50bf474a1031c2aef8a4af9233ee9bab085a103636cd417ff0
ARG ANTIGRAVITY_SHA256_ARM64=eeade1b2b4f13bb950c1eceea202ba3ed3476ddc09a356ee442c711293361564
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates curl tar gzip \
    && rm -rf /var/lib/apt/lists/* \
    && case "$TARGETARCH" in \
        amd64) arch="x64"; sha="$ANTIGRAVITY_SHA256_X64" ;; \
        arm64) arch="arm64"; sha="$ANTIGRAVITY_SHA256_ARM64" ;; \
        *) echo "unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac \
    && curl -fsSL "https://github.com/google-antigravity/antigravity-cli/releases/download/${ANTIGRAVITY_VERSION}/agy_cli_linux_${arch}.tar.gz" -o /tmp/antigravity.tar.gz \
    && echo "${sha}  /tmp/antigravity.tar.gz" | sha256sum -c - \
    && install -d /opt/mobius/antigravity \
    && tar -xzf /tmp/antigravity.tar.gz --no-same-owner -C /opt/mobius/antigravity antigravity \
    && chmod 0755 /opt/mobius/antigravity/antigravity \
    && rm -f /tmp/antigravity.tar.gz

# Install Playwright MCP, the harness's browser tools, from its lock file, and
# the headless Chromium build that Playwright release pins, for the target
# platform. Drop the ffmpeg Playwright adds for video recording, which Mobius
# does not use.
FROM node:24.24.0-bookworm-slim@sha256:115c0283a4266dd3efe6c0cd3841738842d8fd66fb8b4fd2eebbaee2ff7d27b8 AS browser
WORKDIR /opt/mobius/browser/mcp
COPY infra/docker/sandbox/browser/package.json infra/docker/sandbox/browser/package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund \
    && PLAYWRIGHT_BROWSERS_PATH=/opt/mobius/browser/ms-playwright \
       node node_modules/playwright-core/cli.js install --only-shell chromium \
    && rm -rf /opt/mobius/browser/ms-playwright/ffmpeg-* \
    && set -- /opt/mobius/browser/ms-playwright/chromium_headless_shell-*/chrome-headless-shell-linux*/chrome-headless-shell \
    && test -x "$1" && ln -s "$1" /opt/mobius/browser/chromium

# Download pinned OpenVSCode Server for the target architecture and verify its
# SHA-256 digest. It stays under /opt/mobius/openvscode-server off PATH so
# projects keep their own toolchains.
FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391 AS editor
ARG TARGETARCH
ARG OPENVSCODE_VERSION=1.109.5
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates curl tar gzip \
    && rm -rf /var/lib/apt/lists/* \
    && case "$TARGETARCH" in \
        amd64) arch="x64"; sha="b433bf4f0227321a7014d8460d10a8f958adc0f45aa79bd889e84e65e8f88363" ;; \
        arm64) arch="arm64"; sha="36d9c14036489b63de84ebace837fcacf7e60e669a0dc715802c5443684ea4dc" ;; \
        *) echo "unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac \
    && tarball="openvscode-server-v${OPENVSCODE_VERSION}-linux-${arch}.tar.gz" \
    && curl -fsSL "https://github.com/gitpod-io/openvscode-server/releases/download/openvscode-server-v${OPENVSCODE_VERSION}/${tarball}" -o "/tmp/${tarball}" \
    && echo "${sha}  /tmp/${tarball}" | sha256sum -c - \
    && install -d /opt/mobius/openvscode-server \
    && tar -xzf "/tmp/${tarball}" --strip-components=1 -C /opt/mobius/openvscode-server \
    && rm -f "/tmp/${tarball}"

# Download pinned mise for the target architecture and verify its SHA-256
# digest. Sessions install the toolchains a repository pins in mise.toml or
# .tool-versions with it, into the project's tool cache.
FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391 AS mise
ARG TARGETARCH
ARG MISE_VERSION=2026.12.8
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates curl \
    && rm -rf /var/lib/apt/lists/* \
    && case "$TARGETARCH" in \
        amd64) arch="x64"; sha="c2857f0ac537563ddd883127d8f7f8278d9cce7bf3705559eb4bf19ff7116b1d" ;; \
        arm64) arch="arm64"; sha="75b611916d658173af128abce62c8b9ed1614e1e902d65b036098db0366f6b8b" ;; \
        *) echo "unsupported architecture: $TARGETARCH" >&2; exit 1 ;; \
    esac \
    && curl -fsSL "https://github.com/jdx/mise/releases/download/v${MISE_VERSION}/mise-v${MISE_VERSION}-linux-${arch}" -o /usr/local/bin/mise \
    && echo "${sha}  /usr/local/bin/mise" | sha256sum -c - \
    && chmod 0755 /usr/local/bin/mise

# Cross-compile the runner natively instead of emulating Go for each platform.
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine3.23@sha256:f70850ef6ce341e8b6427f677049145d63c0b7ce002d4d7e3d464828b1b96dcd AS build
ARG TARGETOS TARGETARCH
WORKDIR /src/apps/server
ENV GOTOOLCHAIN=local
COPY apps/server/go.mod apps/server/go.sum ./
COPY apps/server/cmd/runner ./cmd/runner
COPY apps/server/internal/runtime ./internal/runtime
COPY apps/server/internal/platform/nanoid ./internal/platform/nanoid
COPY apps/server/internal/platform/secretstore ./internal/platform/secretstore
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -mod=readonly -trimpath -o /mobius-runner ./cmd/runner

FROM ubuntu:24.04@sha256:168a88cc61bdd95c8f871e3903d4e0a525e340c2b28a70dadd6d1503ecc7c391
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    git gh bash curl wget ca-certificates build-essential unzip tar coreutils \
    # The shared libraries headless Chromium links, and fonts to draw pages.
    libglib2.0-0t64 libnspr4 libnss3 libatk1.0-0t64 libatspi2.0-0t64 libdbus-1-3 libasound2t64 \
    libatk-bridge2.0-0t64 libcups2t64 libpango-1.0-0 libcairo2 \
    libx11-6 libxcb1 libxcomposite1 libxdamage1 libxext6 libxfixes3 libxrandr2 libxkbcommon0 libgbm1 \
    fontconfig fonts-liberation fonts-noto-color-emoji \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --create-home --uid 10001 --shell /bin/bash mobius \
    && install -d -o mobius -g mobius /workspace \
    && git config --system init.defaultBranch main \
    && git config --system pull.ff only
COPY --from=build /mobius-runner /mobius-runner
COPY --from=opencode /opt/mobius/opencode /opt/mobius/opencode
# Node stays off PATH: it runs only the Codex and Claude Code adapters, and
# npm to install newer ones, so projects keep their own toolchains.
COPY --from=codex /opt/mobius/node /opt/mobius/node
COPY --from=codex /opt/mobius/codex-acp /opt/mobius/codex-acp
COPY --from=claude /opt/mobius/claude-acp /opt/mobius/claude-acp
COPY --from=antigravity /opt/mobius/antigravity /opt/mobius/antigravity
COPY --from=browser /opt/mobius/browser /opt/mobius/browser
COPY --from=editor /opt/mobius/openvscode-server /opt/mobius/openvscode-server
COPY --from=mise /usr/local/bin/mise /usr/local/bin/mise
# Serve the binary's own interpreter path (/lib/ld-musl-<arch>.so.1) and point
# musl's loader at the bundled C++ runtime instead of Ubuntu's glibc libraries.
RUN set -- /opt/mobius/opencode/ld-musl-*.so.1 \
    && loader="${1##*/}" \
    && ln -s "$1" "/lib/$loader" \
    && echo /opt/mobius/opencode > "/etc/${loader%.so.1}.path" \
    && ln -s /opt/mobius/opencode/opencode /usr/local/bin/opencode \
    && ln -s /opt/mobius/antigravity/antigravity /usr/local/bin/antigravity \
    && printf '%s\n' '#!/bin/sh' 'exec /opt/mobius/node/bin/node /opt/mobius/codex-acp/node_modules/@agentclientprotocol/codex-acp/dist/index.js "$@"' > /usr/local/bin/codex-acp \
    && chmod 0755 /usr/local/bin/codex-acp \
    && printf '%s\n' '#!/bin/sh' 'exec /opt/mobius/node/bin/node /opt/mobius/codex-acp/node_modules/@openai/codex/bin/codex.js "$@"' > /usr/local/bin/codex \
    && chmod 0755 /usr/local/bin/codex \
    && printf '%s\n' '#!/bin/sh' 'exec /opt/mobius/node/bin/node /opt/mobius/claude-acp/node_modules/@agentclientprotocol/claude-agent-acp/dist/index.js "$@"' > /usr/local/bin/claude-acp \
    && chmod 0755 /usr/local/bin/claude-acp \
    && set -- /opt/mobius/claude-acp/node_modules/@anthropic-ai/claude-agent-sdk-linux-*/claude \
    && if [ -x "$1" ]; then ln -s "$1" /usr/local/bin/claude; \
       else printf '%s\n' '#!/bin/sh' 'exec /opt/mobius/node/bin/node /opt/mobius/claude-acp/node_modules/@anthropic-ai/claude-agent-sdk/cli.js "$@"' > /usr/local/bin/claude && chmod 0755 /usr/local/bin/claude; fi
COPY --from=build /src/apps/server/internal/runtime/runner/licenses/ /usr/share/licenses/mobius/
COPY infra/docker/sandbox/mobius-prompt.sh /etc/profile.d/mobius-prompt.sh
EXPOSE 8081
# Mobius runs a project's own sandbox image only when it carries this label,
# which images built FROM this one inherit.
LABEL mobius.sandbox.base="v1"
# The harness versions this image bundles, which must match
# apps/server/internal/modules/harness/catalog.json. make harness-catalog updates both.
LABEL mobius.sandbox.harnesses="opencode=2.6.7,codex=2.18.0,claude=0.120.1,antigravity=1.6.4"
USER mobius
WORKDIR /workspace
RUN opencode --version && codex-acp --version && codex --version && claude-acp --version && claude --version && AGY_CLI_DISABLE_AUTO_UPDATE=true HOME=/tmp/antigravity-check antigravity --version && rm -rf /tmp/antigravity-check && /opt/mobius/browser/chromium --version && /opt/mobius/openvscode-server/bin/openvscode-server --version && mise --version
ENTRYPOINT ["/mobius-runner"]

HEALTHCHECK --interval=10s --timeout=3s CMD ["/mobius-runner","healthcheck"]
