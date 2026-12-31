#!/bin/sh
#
# release-link.sh — the link that opens GitHub's "new release" page, filled in.
#
# GitHub mails a release to everybody who watches the repository at the moment it is
# published, with the text it has at that moment. The release workflow writes the
# complete text, but only minutes later. So the page is opened with the headlines
# already in it, and the workflow replaces them with the complete text.
#
# Only the headlines, because the text travels in the address, and an address may not
# be as long as a whole changelog section.
#
# Usage:  scripts/release-link.sh 1.0.0
#
set -eu

version="${1:-}"
if [ -z "$version" ]; then
  echo "usage: $0 <version>   (without the leading v)" >&2
  exit 2
fi
repo="J000K3R/probeglass"
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

# Taken into a variable first: in a pipeline the failure of release-notes.sh for a
# version without a changelog section would be lost.
notes=$("$here/release-notes.sh" "$version")
headlines=$(printf '%s\n' "$notes" | sed '/^<details>$/,$d')

body="🚀 **ProbeGlass $version is out.**

**Container image:** \`ghcr.io/j000k3r/probeglass:$version\`

$headlines

All changes in detail: https://github.com/$repo/releases/tag/v$version"

encoded=$(printf '%s' "$body" | jq -sRr @uri)
printf 'https://github.com/%s/releases/new?tag=v%s&target=main&title=v%s&body=%s\n' \
  "$repo" "$version" "$version" "$encoded"
