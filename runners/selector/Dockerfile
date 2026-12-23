FROM python:3.13-slim-bookworm@sha256:e7eb637a371cde6969075753238611dfda78dc9eeea4b5790708ebf4f1addee7

COPY route.py /app/route.py
COPY --chmod=755 scripts/probe.sh /usr/local/bin/probe

LABEL org.opencontainers.image.source="https://github.com/PintjesB/github-runners" \
      org.opencontainers.image.description="GitHub Actions runner fallback selector"

USER 1001:1001
ENTRYPOINT ["python3", "-u", "/app/route.py"]
CMD ["--watch"]
