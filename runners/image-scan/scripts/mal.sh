#!/bin/sh
# Start the Malcontent binary inside its copied root filesystem.
set -eu
root=/opt/malcontent
loader="$(find "$root/usr/lib" "$root/usr/lib64" "$root/lib" "$root/lib64" \
    -name 'ld-linux*.so*' -type f 2>/dev/null | head -n 1)"
if [ -x "$root/usr/bin/upx" ]; then
    export MALCONTENT_UPX_PATH=/usr/local/bin/malcontent-upx
fi
# A statically linked build has no use for the loader.
libs="$root/usr/local/lib:$root/usr/lib:$root/usr/lib64:$root/lib:$root/lib64"
if [ -n "$loader" ] && "$loader" --verify "$root/usr/bin/mal"; then
    exec "$loader" --inhibit-cache --library-path "$libs" "$root/usr/bin/mal" "$@"
fi
exec "$root/usr/bin/mal" "$@"
