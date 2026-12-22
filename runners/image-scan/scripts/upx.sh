#!/bin/sh
# UPX from the Malcontent root filesystem, used to unpack packed binaries.
set -eu
root=/opt/malcontent
loader="$(find "$root/usr/lib" "$root/usr/lib64" "$root/lib" "$root/lib64" \
    -name 'ld-linux*.so*' -type f 2>/dev/null | head -n 1)"
libs="$root/usr/local/lib:$root/usr/lib:$root/usr/lib64:$root/lib:$root/lib64"
if [ -n "$loader" ] && "$loader" --verify "$root/usr/bin/upx"; then
    exec "$loader" --inhibit-cache --library-path "$libs" "$root/usr/bin/upx" "$@"
fi
exec "$root/usr/bin/upx" "$@"
