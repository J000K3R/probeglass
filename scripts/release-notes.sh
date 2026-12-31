#!/bin/sh
#
# release-notes.sh — the body of a GitHub release: a short list of what changed.
#
# Not a paragraph of commit subjects. `--generate-notes` says which commits landed,
# which is a different question, and one that nobody outside this repository can
# answer usefully. The changelog is written for a reader: what changed, in an order
# somebody chose, grouped by what kind of change it is.
#
# The release page opens with the changelog's headlines: the lead sentence of every
# bullet, under the section it belongs to. A release note that starts with a screen of
# prose is one nobody reads. The whole section follows below them, folded, so that the
# page is complete without sending anybody to CHANGELOG.md.
#
# The version still has to have a section of its own, and the script fails if it
# does not. That check is the point of running this before `gh release create`: a
# release whose notes are empty is worse than no release, because it is published,
# it is what the tag page shows, and nobody notices until somebody reads it. The
# failure is the reminder that `## [Unreleased]` has to become a version number
# before the tag.
#
# Usage:  scripts/release-notes.sh 0.2.0
#
set -eu

version="${1:-}"
if [ -z "$version" ]; then
  echo "usage: $0 <version>   (without the leading v — the tag is v0.2.0, this is 0.2.0)" >&2
  exit 2
fi

# The changelog sits beside the script's parent, so that this works from any
# directory the workflow happens to run in.
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
changelog="$root/CHANGELOG.md"
[ -f "$changelog" ] || { echo "$0: no CHANGELOG.md at $changelog" >&2; exit 2; }

# This version's own section: from its heading to the next one at the same level.
# `index(...) == 1` rather than a regex, because the heading text is interpolated
# and a version number contains dots, which a regex would read as metacharacters.
# The second stop is for the link definitions at the foot of the file — the
# `[0.2.0]: https://...` lines that make each heading a link, and which follow the
# last version with no heading of their own.
section=$(awk -v want="## [$version]" '
  index($0, want) == 1     { found = 1; next }
  found && /^## \[/        { exit }
  found && /^\[[^]]+\]:/   { exit }
  found                    { print }
' "$changelog")

if [ -z "$(printf '%s' "$section" | tr -d '[:space:]')" ]; then
  echo "$0: CHANGELOG.md has no section headed '## [$version]'." >&2
  echo "" >&2
  echo "Before tagging, rename the '## [Unreleased]' heading to '## [$version] - $(date +%Y-%m-%d)'" >&2
  echo "and add a fresh '## [Unreleased]' above it. A release is a version of the" >&2
  echo "changelog, and there is nothing to publish until the changelog says so." >&2
  exit 1
fi

# The headlines: the first bold phrase of every bullet, under its section. A
# bullet without one falls back to its first sentence, and a very long one is cut
# at a word boundary. Continuation lines belong to the bullet above and are not
# headlines, which is why only a line starting with "- " is read.
summary=$(printf '%s\n' "$section" | awk '
  /^### / { heading = $0; next }
  /^- / {
    item = substr($0, 3)
    if (match(item, /^\*\*[^*]+\*\*/)) {
      item = substr(item, RSTART, RLENGTH)
      sub(/\.\*\*$/, "**", item)
    } else if (substr(item, 1, 2) == "**") {
      # The bold phrase wraps onto the next line. Keep the words of this line
      # rather than printing an unclosed "**", which would bold the rest of the
      # release.
      item = substr(item, 3)
      if (length(item) > 110) item = substr(item, 1, 107)
      sub(/[ ,;:]$/, "", item)
      item = item "..."
    } else {
      if (match(item, /\. /)) item = substr(item, 1, RSTART)
      if (length(item) > 110) item = substr(item, 1, 107) "..."
      sub(/\.$/, "", item)
    }
    if (heading != last) {
      if (last != "") print ""
      if (heading != "") print heading
      last = heading
    }
    print "- " item
  }
')

# A section with no bullets is still a release, and printing it is better than
# printing nothing.
if [ -z "$(printf '%s' "$summary" | tr -d '[:space:]')" ]; then
  summary=$section
fi

# An emoji in front of each heading, here and in the folded part below, so that the
# kinds of change can be told apart at a glance. CHANGELOG.md itself stays plain.
decorate() {
  sed -e 's/^### Added$/### ✨ Added/' \
      -e 's/^### Changed$/### 🔧 Changed/' \
      -e 's/^### Fixed$/### 🐛 Fixed/' \
      -e 's/^### Security$/### 🔒 Security/' \
      -e 's/^### Removed$/### 🧹 Removed/' \
      -e 's/^### Notes$/### 📝 Notes/'
}

# What a section says before its first heading is about the release as a whole. It opens
# the page, and is left out of the folded part so that it is not read twice.
lead=$(printf '%s\n' "$section" | awk '/^### /{exit} {print}')
if [ -n "$(printf '%s' "$lead" | tr -d '[:space:]')" ] && [ "$summary" != "$section" ]; then
  printf '%s\n\n' "$lead" | sed '/./,$!d' | awk '
    /^[[:space:]]*$/ { if (held != "") print held "\n"; held = ""; next }
    { held = held == "" ? $0 : held " " $0 }
    END { if (held != "") print held }'
  section=$(printf '%s\n' "$section" | awk '/^### /{on=1} on')
fi

printf '%s\n' "$summary" | decorate

# The whole section, folded. GitHub shows every line break of a release body, unlike
# one in a file, so the wrapped lines of a paragraph or a bullet are joined first. A
# fenced block, a table and an indented list keep their lines.
printf '\n<details>\n<summary><b>All changes in detail</b></summary>\n\n'
printf '%s\n' "$section" | awk '
  function flush() { if (held != "") print held; held = "" }
  /^[[:space:]]*```/                       { flush(); fenced = !fenced; print; next }
  fenced                                   { print; next }
  /^[[:space:]]*$/                         { flush(); print ""; next }
  /^#/ || /^[[:space:]]*\|/                { flush(); print; next }
  /^[[:space:]]*([-*]|[0-9]+\.) /          { flush(); held = $0; next }
  { line = $0; if (held != "") { sub(/^[[:space:]]+/, "", line); held = held " " line } else held = line }
  END { flush() }
' | decorate
printf '\n</details>\n'
