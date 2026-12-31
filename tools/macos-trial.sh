#!/bin/bash
# Tries the macOS archive for real, on a Mac that has no Omnitalon (the machines of GitHub): installs it, opens it, runs the
# checks of the program with its tiny model, kills it and looks for what stays, uninstalls it.
# Usage: tools/macos-trial.sh <version> <archive>
# It downloads llama.cpp and a tiny model. Nothing starts when something named Omnitalon is already in the home folder.
set -euo pipefail

version="${1:?usage: tools/macos-trial.sh <version> <archive>}"
archive="${2:?usage: tools/macos-trial.sh <version> <archive>}"
# On a machine of GitHub, the whole work folder: beside the repository, the runner keeps notes in a folder of the same name.
checkout=${RUNNER_WORKSPACE:+$(dirname "$RUNNER_WORKSPACE")}
checkout=${checkout:-$(cd "$(dirname "$0")/.." && pwd)}
app="$HOME/Applications/Omnitalon.app"
omnitalon="$HOME/.local/bin/omnitalon"
programs="$HOME/(Applications/Omnitalon[.]app/Contents/MacOS|[.]local/bin)/omnitalon" # for pgrep, on whole command lines

step() { printf '\n== %s\n' "$*"; }
die() {
	echo "FAILED: $*" >&2
	exit 1
}
# Every file named after the program in the home folder, except this repository and what Go writes.
ours() {
	find "$HOME" \( -path "$checkout" -o -path "$HOME/Library/Caches/go-*" -o -path "$HOME/go" \) -prune -o \
		-iname '*omnitalon*' -print 2>/dev/null || true
}
within() { # seconds, command: tries until it succeeds
	local left=$1
	shift
	until "$@"; do
		left=$((left - 1))
		[ "$left" -gt 0 ] || return 1
		sleep 1
	done
}
gone() { ! kill -0 "$1" 2>/dev/null; }
running() { pgrep -f "$programs" >/dev/null; }
stopped() { ! running; }

before=$(ours)
[ -z "$before" ] || die "Omnitalon is already here: $before"
work=$(mktemp -d)
trap 'pkill -9 -f "$programs" 2>/dev/null || true; rm -rf "$work"' EXIT

step "install"
tar -xzf "$archive" -C "$work"
"$work/omnitalon-$version/install.sh"
said=$("$omnitalon" version)
[ "$said" = "omnitalon $version" ] || die "installed program: '$said'"
codesign --verify --strict --verbose=2 "$app"
[ -f "$app/Contents/Resources/LICENSE" ] || die "the license is not installed"

step "diag"
"$omnitalon" diag

step "report"
"$omnitalon" report --out "$work/report.txt"
cat "$work/report.txt"

step "interface"
"$omnitalon" --no-browser >"$work/interface.txt" 2>&1 &
pid=$!
within 30 grep -q 'http://127' "$work/interface.txt" || die "no address: $(cat "$work/interface.txt")"
address=$(sed -n 's|.*\(http://127[^/]*\)/.*|\1|p' "$work/interface.txt")
curl -fsS "$address/" >"$work/page.html"
grep -q '<title>Omnitalon' "$work/page.html" || die "another page: $(cat "$work/page.html")"
"$omnitalon" stop
within 20 gone "$pid" || die "the program is still there after stop"

step "opened like in the Finder"
open -g "$app"
within 30 running || die "the application does not start"
sleep 8
running || die "the application started, then ended"
# The second start is the one of a user who closed the page.
open -g "$app" || die "the application does not open a second time while it runs"
sleep 3 # a second program that finds the first one ends by itself
"$omnitalon" stop
within 20 stopped || die "the application is still there after stop"

step "proof: sandbox, engine with the tiny model"
"$omnitalon" proof --work "$work/proof" --out "$work/proof.json" || {
	cat "$work/proof.md"
	die "proof"
}

# What the program started ends with it, even killed. $2 is the name of the line that gives the number of the child.
tied() { # hidden command, line
	step "$1: killed in the middle"
	"$omnitalon" "$1" --dir "$work/$1" >"$work/$1.txt" 2>&1 &
	local parent=$! child
	within 300 grep -q "^$2 " "$work/$1.txt" || die "$1: $(cat "$work/$1.txt")"
	child=$(sed -n "s/^$2 //p" "$work/$1.txt")
	ps -o pid= -o command= -p "$child" || die "$1: no process $child"
	kill -9 "$parent"
	within 10 gone "$child" || {
		kill -9 "$child"
		die "$1: process $child is still there 10 s after the program"
	}
}
tied hold-engine PID
tied hold-sandbox CHILD

step "uninstall"
sh "$app/Contents/Resources/uninstall.sh" --delete-models
stopped || die "a program is still there"
after=$(ours)
[ -z "$after" ] || die "left behind: $after"
echo "nothing is left"
