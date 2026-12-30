#!/bin/sh
# Installs Omnitalon for the current user: no root, no service, nothing started with the session.
#   ./install.sh
# Files: ~/.local/opt/omnitalon (program), ~/.local/bin/omnitalon (link), a menu entry and an icon under
# $XDG_DATA_HOME (default ~/.local/share). The files of the archive are checked against files.sha256 first; the
# checksum file travels in the same archive, so it detects a damaged transfer, not a tampered archive: compare the
# archive with SHA256SUMS published beside it.
set -eu

if [ "$(id -u)" -eq 0 ]; then
	echo "run this script as your own user, not as root" >&2
	exit 1
fi
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
home=${HOME:?HOME is not set}
data=${XDG_DATA_HOME:-$home/.local/share}
app=$home/.local/opt/omnitalon
bin=$home/.local/bin

cd "$here"
if [ ! -f files.sha256 ]; then
	echo "files.sha256 is missing: this is not the archive of a release" >&2
	exit 1
fi
sha256sum -c --quiet files.sha256

# A running program holds its files and its model: ask it to stop.
if [ -x "$app/omnitalon" ]; then
	"$app/omnitalon" stop >/dev/null 2>&1 || true
fi

mkdir -p "$app" "$bin" "$data/applications" "$data/icons/hicolor/256x256/apps" "$data/icons/hicolor/scalable/apps"
# A running program cannot be overwritten ("Text file busy"): copy beside it, then replace by rename.
cp omnitalon "$app/omnitalon.new"
chmod 755 "$app/omnitalon.new"
mv -f "$app/omnitalon.new" "$app/omnitalon"
cp uninstall.sh "$app/uninstall.sh"
cp LICENSE THIRD_PARTY.md "$app/"
rm -rf "$app/licenses"
cp -R licenses "$app/licenses"
chmod 755 "$app/omnitalon" "$app/uninstall.sh"
cp omnitalon-256.png "$data/icons/hicolor/256x256/apps/omnitalon.png"
cp omnitalon.svg "$data/icons/hicolor/scalable/apps/omnitalon.svg"
ln -sf "$app/omnitalon" "$bin/omnitalon"

# Exec: the Desktop Entry specification quotes a word with double quotes and puts a backslash before " ` $ and \.
exec_word() {
	case $1 in
	*[!A-Za-z0-9_./:@%+=,-]*) printf '"%s"' "$(printf '%s' "$1" | sed -e 's/\\/\\\\\\\\/g' -e 's/"/\\"/g' -e 's/`/\\`/g' -e 's/\$/\\$/g' -e 's/%/%%/g')" ;;
	*) printf '%s' "$1" | sed -e 's/%/%%/g' ;;
	esac
}
cat >"$data/applications/omnitalon.desktop" <<DESKTOP
[Desktop Entry]
Type=Application
Version=1.0
Name=Omnitalon
Exec=$(exec_word "$app/omnitalon")
Icon=omnitalon
Terminal=false
Categories=Utility;
DESKTOP

echo "Omnitalon is installed in $app"
case ":$PATH:" in
*":$bin:"*) ;;
*) echo "Add $bin to your PATH to run \"omnitalon\" from a terminal." ;;
esac
