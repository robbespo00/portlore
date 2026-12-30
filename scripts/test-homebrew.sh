#!/bin/sh
# Installs two locally built versions with Homebrew, one after the other, and
# checks that the background service follows. Made for CI: it installs and
# removes portlore on the machine it runs on.
set -eu
cd "$(dirname "$0")/.."

tap=local/portlore
brew tap-new --no-git "$tap" >/dev/null
formula="$(brew --repository "$tap")/Formula/portlore.rb"

publish() {
  rm -rf dist
  scripts/build-release.sh "$1"
  mkdir -p "/tmp/portlore-$1"
  cp dist/*.tar.gz "/tmp/portlore-$1/"
  scripts/formula.sh "$1" "file:///tmp/portlore-$1" >"$formula"
}

expect() {
  for _ in $(seq 60); do
    if portlore status | grep -F "$1"; then return; fi
    sleep 1
  done
  echo "expected: $1" >&2
  portlore status >&2 || true
  cat ~/Library/Logs/portlore.log >&2 || true
  exit 1
}

publish v0.0.1
brew install "$tap/portlore"
brew test "$tap/portlore"
portlore start
expect "portlore v0.0.1 is running"

publish v0.0.2
brew upgrade "$tap/portlore"
expect "portlore v0.0.2 is running"

portlore stop
! portlore status
portlore stop | grep "was not running"
brew uninstall portlore
