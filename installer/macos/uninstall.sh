#!/bin/sh
# Removes Omnitalon from a Mac for the current user, and asks what to do with the models it downloaded.
#   sh uninstall.sh                  asks (keeps them when there is no terminal)
#   sh uninstall.sh --keep-models | --delete-models
# The copy inside an Omnitalon.app removes that one, the other one removes ~/Applications/Omnitalon.app. Only what
# install.sh wrote and what the program created is removed. Files of the user are never touched.
set -eu

say() { # French, English
	case "${LC_ALL:-${LC_MESSAGES:-${LANG:-}}}" in
	fr*) printf '%s\n' "$1" ;;
	*) printf '%s\n' "$2" ;;
	esac
}

home=${HOME:?HOME is not set}
link=$home/.local/bin/omnitalon
here=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
case "$here" in
*/Omnitalon.app/Contents/Resources) app=${here%/Contents/Resources} ;;
*) app=$home/Applications/Omnitalon.app ;;
esac
program=$app/Contents/MacOS/omnitalon

choice=
case "${1:-}" in
--keep-models) choice=keep ;;
--delete-models) choice=delete ;;
"") ;;
*) echo "usage: uninstall.sh [--keep-models | --delete-models]" >&2; exit 2 ;;
esac
if [ ! -x "$program" ]; then
	say "Omnitalon n'est pas dans $app." "Omnitalon is not in $app." >&2
	exit 1
fi
if [ -z "$choice" ]; then
	choice=keep
	if (: </dev/tty >/dev/tty) 2>/dev/null; then
		say "Effacer aussi les modèles téléchargés par Omnitalon ? [o/N]" "Also delete the models that Omnitalon downloaded? [y/N]" >/dev/tty
		read -r answer </dev/tty || answer=
		case $answer in o | O | oui | OUI | y | Y | yes | YES) choice=delete ;; esac
	fi
fi

"$program" stop >/dev/null 2>&1 || true
"$program" uninstall --models "$choice" ||
	say "Le programme n'a pas pu effacer ses données." "The program could not remove its data." >&2

# The link only if it is ours.
if [ -L "$link" ] && [ "$(readlink "$link")" = "$program" ]; then
	rm -f "$link"
fi
cd "$home"
rm -rf "$app" # and this script with it, when it runs from there: the shell keeps the file open
say "Omnitalon est désinstallé." "Omnitalon is removed."
