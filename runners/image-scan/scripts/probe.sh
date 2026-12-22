#!/usr/bin/env bash
set -euo pipefail

# Everything the general runner guarantees still has to hold.
/usr/local/bin/probe-general "$@"
set -x

for bin in skopeo zstd mal docker; do
    command -v "$bin" >/dev/null || { echo "missing $bin" >&2; exit 1; }
done
skopeo --version
zstd --version
# `skopeo copy` without --policy reads this file.
test -r /etc/containers/policy.json
[[ "${MALCONTENT_DIGEST:-}" =~ ^sha256:[0-9a-f]{64}$ ]]

# Real scan as the unprivileged listener user: loads the libraries, compiles
# the rules and emits the report shape the scan scripts parse.
work="$(gosu runner mktemp -d /tmp/mal-probe.XXXXXX)"
trap 'rm -rf "$work"' EXIT
gosu runner mkdir "$work/target"
# Malcontent counts only files that match a rule, so scan a networking binary.
gosu runner cp /usr/bin/curl "$work/target/curl"
env HOME="$work" XDG_CACHE_HOME="$work/cache" TMPDIR="$work" \
    gosu runner mal --jobs 2 --format json --stats scan "$work/target" > "$work/report.json"
jq -e '.Stats.ProcessedFiles >= 1 and (.Files | length) >= 1' "$work/report.json" >/dev/null ||
    { echo "unexpected mal report:" >&2; head -c 2000 "$work/report.json" >&2; exit 1; }

# Both client-only Docker commands used by the image review need no daemon.
[ ! -S /var/run/docker.sock ]
echo "image-scan runner capabilities verified without a Docker daemon"
