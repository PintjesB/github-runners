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
gosu runner cp /usr/bin/curl "$work/target/curl"
run_mal() {
    env HOME="$work" XDG_CACHE_HOME="$work/cache" TMPDIR="$work" \
        gosu runner mal --jobs 2 --format json --stats "$@" "$work/target"
}
# `analyze` reports every matching rule, so a networking binary must show up.
run_mal analyze > "$work/analyze.json"
jq -e '(.Files | length) >= 1' "$work/analyze.json" >/dev/null ||
    { echo "mal matched no rules:" >&2; head -c 2000 "$work/analyze.json" >&2; exit 1; }
# `scan`, used by the image jobs, lists only high-severity files.
env HOME="$work" XDG_CACHE_HOME="$work/cache" TMPDIR="$work" \
    gosu runner mal --jobs 2 --format json --stats --exit-extraction --max-depth 8 \
    --max-files 250000 scan "$work/target" > "$work/scan.json"
jq -e '.Stats' "$work/scan.json" >/dev/null

# Both client-only Docker commands used by the image review need no daemon.
[ ! -S /var/run/docker.sock ]
echo "image-scan runner capabilities verified without a Docker daemon"
