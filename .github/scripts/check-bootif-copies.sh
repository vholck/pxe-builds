#!/bin/sh
# The initramfs script scripts/nfs-top/bootif-final-name exists twice: as a
# here-document in roots-build/get-debian-root.sh (the published Debian
# roots) and as roots-build/local/bootif-final-name (the roots-local recipe
# raspios). Both must run the same code; only their comments may differ.
# Run from the top of the repository: sh .github/scripts/check-bootif-copies.sh
set -eu
deb=roots-build/get-debian-root.sh
loc=roots-build/local/bootif-final-name
t=$(mktemp -d)
trap 'rm -rf "$t"' EXIT
sed -n '/scripts\/nfs-top\/bootif-final-name" <<'"'"'HOOK'"'"'$/,/^HOOK$/p' "$deb" | sed '1d;$d' > "$t/deb"
[ -s "$t/deb" ] || { echo "check-bootif-copies: no here-document HOOK for bootif-final-name in $deb" >&2; exit 1; }
grep -v '^[[:space:]]*#' "$t/deb" > "$t/deb.code"
grep -v '^[[:space:]]*#' "$loc" > "$t/loc.code"
if ! diff -u "$t/deb.code" "$t/loc.code"; then
  echo "check-bootif-copies: $loc differs from the copy in $deb (comments left out); change both" >&2
  exit 1
fi
echo "check-bootif-copies: $loc runs the same code as the copy in $deb ($(wc -l < "$t/loc.code") lines)"
