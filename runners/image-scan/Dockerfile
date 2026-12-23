# syntax=docker/dockerfile:1.29
# Daemonless image-scan runner: general-runner plus the scanners that the
# PintjesB/docker-compose jobs previously ran through the host Docker socket.
# The Malcontent digest must match SCANNER_DIGEST in docker-compose
# (scripts/run_local_security_canary.py). Update both together.
FROM cgr.dev/chainguard/malcontent@sha256:dbe80994d240f0b927cf9acecfb98405071e625e6fdc8b07909ef979ffb96a68 AS malcontent

FROM ghcr.io/pintjesb/general-runner:1.0.12@sha256:9db4d5e79269913c1ee1727e4e4132c88077d68a4e584d895ad54624926500fe

RUN apt-get update \
 && apt-get install -y --no-install-recommends skopeo zstd \
 && rm -rf /var/lib/apt/lists/*

# Ubuntu's skopeo package ships no trust policy. Allow registry sources only;
# the scan scripts verify digests and publisher signatures themselves.
COPY --chown=root:root --chmod=0644 containers-policy.json /etc/containers/policy.json

# mal links against libraries from its own distribution. Keep that root
# filesystem intact and start mal with its own dynamic loader.
COPY --from=malcontent / /opt/malcontent/
COPY --chown=root:root --chmod=0755 scripts/mal.sh /usr/local/bin/mal
COPY --chown=root:root --chmod=0755 scripts/upx.sh /usr/local/bin/malcontent-upx
ENV MALCONTENT_DIGEST=sha256:dbe80994d240f0b927cf9acecfb98405071e625e6fdc8b07909ef979ffb96a68

# Fail the build early if the copied binary cannot start.
RUN mal --help >/dev/null

RUN mv /usr/local/bin/probe /usr/local/bin/probe-general
COPY --chown=root:root --chmod=0755 scripts/probe.sh /usr/local/bin/probe

LABEL org.opencontainers.image.title="image-scan-runner" \
      org.opencontainers.image.description="Daemonless GitHub Actions runner for image security scans" \
      org.opencontainers.image.source="https://github.com/PintjesB/github-runners"
