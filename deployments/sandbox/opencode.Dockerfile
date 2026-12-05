ARG MOBIUS_SANDBOX_BASE_IMAGE=mobius-sandbox:dev
FROM ${MOBIUS_SANDBOX_BASE_IMAGE}
ARG TARGETARCH
USER 0:0
RUN --mount=from=opencode-release,source=/opencode.tar.gz,target=/tmp/opencode.tar.gz \
    case "$TARGETARCH" in \
        amd64) checksum=fc0f81522aceeabac47693d88389efa2bc517ce74c2c38fd6967819fcc6e4d3b ;; \
        arm64) checksum=3207fb5cdec448d479242c0f1a14f4f7bdfcad3a79209b5eb8f9003725e93711 ;; \
        *) exit 1 ;; \
    esac && \
    echo "$checksum  /tmp/opencode.tar.gz" | sha256sum -c - && \
    install -d -m 0755 /opt/mobius/bin /etc/opencode && \
    tar -xOzf /tmp/opencode.tar.gz opencode > /opt/mobius/bin/opencode && \
    chmod 0555 /opt/mobius/bin/opencode
COPY --chmod=0444 deployments/sandbox/opencode.json /etc/opencode/opencode.json
USER 10001:10001
RUN test -r /etc/opencode/opencode.json && \
    home=$(mktemp -d) && \
    HOME="$home" /opt/mobius/bin/opencode --version | grep -Fx "opencode v2.3.0" && \
    rm -r "$home"
