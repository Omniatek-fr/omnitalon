#!/bin/sh
# Removes Omnitalon for the current user, and asks what to do with the models it downloaded.
#   ./uninstall.sh                  asks (keeps them when there is no terminal)
#   ./uninstall.sh --keep-models | --delete-models
# Only what install.sh wrote and what the program created is removed. Files of the user are never touched.
set -eu

home=${HOME:?HOME is not set}
data=${XDG_DATA_HOME:-$home/.local/share}
app=$home/.local/opt/omnitalon
bin=$home/.local/bin

choice=
case "${1:-}" in
--keep-models) choice=keep ;;
--delete-models) choice=delete ;;
"") ;;
*) echo "usage: uninstall.sh [--keep-models | --delete-models]" >&2; exit 2 ;;
esac
if [ -z "$choice" ]; then
	choice=keep
	if [ -r /dev/tty ] && [ -w /dev/tty ]; then
		printf 'Also delete the models that Omnitalon downloaded? [y/N] ' >/dev/tty
		read -r answer </dev/tty || answer=
		case $answer in y | Y | yes | YES) choice=delete ;; esac
	fi
fi

if [ -x "$app/omnitalon" ]; then
	"$app/omnitalon" stop >/dev/null 2>&1 || true
	"$app/omnitalon" uninstall --models "$choice" || echo "the program could not remove its data" >&2
fi

# The link only if it is ours.
if [ -L "$bin/omnitalon" ] && [ "$(readlink "$bin/omnitalon")" = "$app/omnitalon" ]; then
	rm -f "$bin/omnitalon"
fi
rm -f "$data/applications/omnitalon.desktop" "$data/icons/hicolor/256x256/apps/omnitalon.png" "$data/icons/hicolor/scalable/apps/omnitalon.svg"
rm -f "$app/omnitalon" "$app/LICENSE" "$app/THIRD_PARTY.md"
rm -rf "$app/licenses"
rmdir "$app" 2>/dev/null || true
# This script runs from $app/uninstall.sh: removed last.
rm -f "$app/uninstall.sh"
rmdir "$app" 2>/dev/null || true
echo "Omnitalon is removed."
