#!/bin/sh
# Install the freshly built macOS app over /Applications/Todo.app, then remove
# the build copy so Spotlight/Alfred only ever index the installed app.
set -eu
cd "$(dirname "$0")/.."
app="build/darwin-arm64/Todo.app"
dest="/Applications/Todo.app"
id="life.marlon.todo.native"

test -d "$app" || { echo "missing $app; run make build first" >&2; exit 1; }
codesign --verify --deep --strict "$app"

osascript -e "tell application id \"$id\" to quit" >/dev/null 2>&1 || true
i=0
while pgrep -f "\.app/Contents/MacOS/Todo( Native)?$" >/dev/null 2>&1; do
	i=$((i + 1))
	[ "$i" -gt 40 ] && { echo "Todo is still running; quit it and retry" >&2; exit 1; }
	sleep 0.25
done

rm -rf "$dest"
ditto "$app" "$dest"
# The app was named "Todo Native" before; drop that copy too.
rm -rf "/Applications/Todo Native.app"
codesign --verify --deep --strict "$dest"
rm -rf "$app"
echo "installed $dest"
open "$dest"
