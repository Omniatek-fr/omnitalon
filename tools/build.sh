#!/bin/sh
# Builds everything of one version in dist/: the Windows programs (omnitalon.exe with a console, for commands, and
# omnitalonw.exe without one, for shortcuts), the Linux program, the archives, the Windows installer when Inno Setup is
# there, and the checksums of all of them. The macOS archive leaves here with the signature of the Go linker only: the
# release seals the application on a Mac, with tools/macos-sign.sh.
# Usage: tools/build.sh <version>      (the assets must exist: go run ./tools/assets)
# Inno Setup: iscc in the PATH, or ISCC=<path to ISCC.exe> run under wine. OMNITALON_REQUIRE_INSTALLER=1 fails without it.
set -eu

version="${1:?usage: tools/build.sh <version>}"
case "$version" in
*[!0-9A-Za-z._-]*) echo "version: letters, digits, '.', '_' and '-' only" >&2; exit 2 ;;
esac

cd "$(dirname "$0")/.."
# A program built from a modified tree cannot be traced to a commit: refuse, unless the caller says otherwise.
if [ -n "$(git status --porcelain)" ] && [ "${OMNITALON_ALLOW_DIRTY:-}" != "1" ]; then
	echo "the working tree has changes: commit them, or set OMNITALON_ALLOW_DIRTY=1" >&2
	exit 1
fi

# The interface goes first: the program embeds it.
if [ -f web/package.json ]; then
	(cd web && npm ci && npm run build)
fi

rm -rf dist
export CGO_ENABLED=0
mkdir -p dist

build() { # goos goarch file [extra linker flags]
	GOOS="$1" GOARCH="$2" go build -trimpath -ldflags "-s -w ${4:-} -X main.version=$version" -o "dist/$3" ./cmd/omnitalon
}
build windows amd64 "omnitalon-$version-windows-amd64.exe"
build windows amd64 "omnitalonw-$version-windows-amd64.exe" -H=windowsgui
build linux amd64 "omnitalon-$version-linux-amd64"

# The license texts must be those of the versions linked in: a dependency was updated without its text otherwise.
same() { # folder in licenses/, file, original
	cmp "licenses/$1/$2" "$3/$2" || { echo "licenses/$1/$2 is not the text of the version used" >&2; exit 1; }
}
module() { go list -m -f '{{.Dir}}' "$1"; }
same go LICENSE "$(go env GOROOT)"
same go PATENTS "$(go env GOROOT)"
same go LICENSE "$(module golang.org/x/sys)"
same wazero LICENSE "$(module github.com/tetratelabs/wazero)"
same wazero NOTICE "$(module github.com/tetratelabs/wazero)"
same go-sqlite3 LICENSE "$(module github.com/ncruces/go-sqlite3)"
same go-sqlite3-wasm LICENSE "$(module github.com/ncruces/go-sqlite3-wasm/v6)"
same toml COPYING "$(module github.com/BurntSushi/toml)"
same julianday LICENSE "$(module github.com/ncruces/julianday)"
# Every folder of licenses/ is named in THIRD_PARTY.md, and the files that are embedded exist.
for d in licenses/*/; do
	d="$(basename "$d")"
	grep -qF "\`$d/" THIRD_PARTY.md || { echo "licenses/$d is not named in THIRD_PARTY.md" >&2; exit 1; }
done
for f in installer/assets/omnitalon.ico installer/assets/omnitalon.icns installer/assets/omnitalon-256.png installer/assets/omnitalon.svg; do
	[ -f "$f" ] || { echo "$f is missing: go run ./tools/icons installer/assets/omnitalon.svg installer/assets" >&2; exit 1; }
done

# What each archive holds, folder by folder. The licenses of the interface, when it has its own, come with it.
legal() { # stage folder
	cp LICENSE THIRD_PARTY.md "$1/"
	cp -R licenses "$1/licenses"
	if [ -d web/licenses ]; then cp -R web/licenses "$1/licenses/web"; fi
}
win="dist/stage/windows"
lin="dist/stage/linux"
mkdir -p "$win" "$lin"
cp "dist/omnitalon-$version-windows-amd64.exe" "$win/omnitalon.exe"
cp "dist/omnitalonw-$version-windows-amd64.exe" "$win/omnitalonw.exe"
cp installer/assets/omnitalon.ico "$win/"
legal "$win"
cp "dist/omnitalon-$version-linux-amd64" "$lin/omnitalon"
cp installer/install.sh installer/uninstall.sh installer/assets/omnitalon-256.png installer/assets/omnitalon.svg "$lin/"
legal "$lin"
chmod 755 "$lin/omnitalon" "$lin/install.sh" "$lin/uninstall.sh"

mac="dist/stage/macos"
app="$mac/Omnitalon.app/Contents"
mkdir -p "$app/MacOS" "$app/Resources"
build darwin arm64 "stage/macos/Omnitalon.app/Contents/MacOS/omnitalon"
# CFBundleVersion holds numbers only: 1.2.3 for 1.2.3-beta.4.
number="${version%%-*}"
case "$number" in "" | *[!0-9.]*) number=0 ;; esac
sed -e "s/@VERSION@/$version/" -e "s/@NUMBER@/$number/" installer/macos/Info.plist >"$app/Info.plist"
cp installer/assets/omnitalon.icns installer/macos/uninstall.sh "$app/Resources/"
cp installer/macos/install.sh installer/macos/uninstall.sh "$mac/"
legal "$app/Resources"
chmod 755 "$app/MacOS/omnitalon" "$app/Resources/uninstall.sh" "$mac/install.sh" "$mac/uninstall.sh"

# install.sh checks these digests before it copies anything.
for d in "$lin" "$mac"; do
	(cd "$d" && find . -type f ! -name files.sha256 | sort | sed 's|^\./||' | xargs sha256sum >files.sha256)
done

pack() { # archive, stage folder
	go run ./tools/pack "dist/$1" "omnitalon-$version" "$(git show -s --format=%ct HEAD)" "$2=."
}
pack "omnitalon-$version-windows-amd64.zip" "$win"
pack "omnitalon-$version-linux-amd64.tar.gz" "$lin"
pack "omnitalon-$version-macos-arm64.tar.gz" "$mac"

# The installer.
iscc=""
if command -v iscc >/dev/null 2>&1; then
	iscc="iscc"
elif [ -n "${ISCC:-}" ] && command -v wine >/dev/null 2>&1; then
	iscc="wine $ISCC"
fi
if [ -n "$iscc" ]; then
	# shellcheck disable=SC2086
	$iscc "/DVersion=$version" "/DSourceDir=..\\dist\\stage\\windows" installer/omnitalon.iss
	[ -f "dist/omnitalon-$version-setup.exe" ] || { echo "the installer was not written" >&2; exit 1; }
elif [ "${OMNITALON_REQUIRE_INSTALLER:-}" = "1" ]; then
	echo "no Inno Setup: install it, or set ISCC and wine" >&2
	exit 1
else
	echo "no Inno Setup here: the installer is not built" >&2
fi

rm -rf dist/stage
cd dist
sha256sum "omnitalon-$version"-* "omnitalonw-$version"-* > SHA256SUMS
cat SHA256SUMS
echo "commit $(git rev-parse HEAD)"
ls -l "omnitalon-$version"-* "omnitalonw-$version"-*
