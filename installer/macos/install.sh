#!/bin/sh
# Installs Omnitalon on a Mac for the current user: no administrator, no service, nothing started with the session.
#   ./install.sh
# Files: ~/Applications/Omnitalon.app and ~/.local/bin/omnitalon (link). The files of the archive are checked against
# files.sha256 first; the checksum file travels in the same archive, so it detects a damaged transfer, not a tampered
# archive: compare the archive with SHA256SUMS published beside it.
set -eu

say() { # French, English
	case "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}" in
	fr*) printf '%s\n' "$1" ;;
	*) printf '%s\n' "$2" ;;
	esac
}
stop() {
	say "$@" >&2
	exit 1
}

[ "$(id -u)" -ne 0 ] || stop "Lance ce script avec ton propre compte, sans sudo." "Run this script as your own user, without sudo."
[ "$(uname -s)" = Darwin ] || stop "Ce paquet est pour macOS." "This package is for macOS."
# uname -m says x86_64 in a Terminal under Rosetta: ask the chip.
[ "$(sysctl -n hw.optional.arm64 2>/dev/null || true)" = 1 ] ||
	stop "Omnitalon a besoin d'un Mac à puce Apple (M1 ou plus récent)." "Omnitalon needs a Mac with an Apple chip (M1 or later)."
system=$(sw_vers -productVersion)
major=${system%%.*}
minor=${system#*.}
minor=${minor%%.*}
if [ "$major" -lt 13 ] || { [ "$major" -eq 13 ] && [ "$minor" -lt 3 ]; }; then
	stop "Omnitalon a besoin de macOS 13.3 ou plus récent. Ce Mac a macOS $system." "Omnitalon needs macOS 13.3 or later. This Mac has macOS $system."
fi

here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
home=${HOME:?HOME is not set}
app=$home/Applications/Omnitalon.app
bin=$home/.local/bin
program=$app/Contents/MacOS/omnitalon

cd "$here"
[ -f files.sha256 ] || stop "files.sha256 manque : ce n'est pas l'archive d'une version." "files.sha256 is missing: this is not the archive of a release."
if ! checked=$(shasum -a 256 -c files.sha256 2>&1); then
	printf '%s\n' "$checked" | grep -v ': OK$' >&2 || true
	stop "L'archive est abîmée : télécharge-la de nouveau." "The archive is damaged: download it again."
fi

if [ -e "$app" ] && ! grep -q 'io\.github\.omniatek-fr\.omnitalon' "$app/Contents/Info.plist" 2>/dev/null; then
	stop "$app est une autre application : elle n'est pas remplacée." "$app is another application: it is not replaced."
fi
# A running program holds its files and its model: ask it to stop.
if [ -x "$program" ]; then
	"$program" stop >/dev/null 2>&1 || true
fi

# Never written over: macOS kills a signed program whose file changed in place. Copy beside it, then replace.
mkdir -p "$home/Applications" "$bin"
new=$home/Applications/.Omnitalon.new
rm -rf "$new"
cp -R Omnitalon.app "$new"
rm -rf "$app"
mv "$new" "$app"
ln -sf "$program" "$bin/omnitalon"

say "Omnitalon est installé dans $home/Applications. Ouvre-le depuis ce dossier ou avec Spotlight." \
	"Omnitalon is installed in $home/Applications. Open it from this folder or with Spotlight."
say "Dans le Terminal : ~/.local/bin/omnitalon help" "In the Terminal: ~/.local/bin/omnitalon help"
