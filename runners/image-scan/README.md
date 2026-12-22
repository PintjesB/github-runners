# Image-scan runner

`general-runner` plus `skopeo`, `zstd` and the Malcontent `mal` binary, for the
image security jobs in `PintjesB/docker-compose`. It has no Docker daemon and
needs no Docker socket or extra group.

`mal` is copied from the digest-pinned Chainguard image at build time. The
digest is exposed as `MALCONTENT_DIGEST`, and the scan scripts refuse to run
when it differs from the digest they reviewed. Change both repositories
together.

Running `mal` directly has less isolation than the earlier
`docker run --network none --read-only` sandbox: a flaw in one of its parsers
would run as the runner user, with network access and the runner's files.
Keep this listener dedicated to image scans and free of deployment secrets.
