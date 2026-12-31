#!/bin/sh
# Prints the Homebrew formula for the archives in dist/.
# Usage: scripts/formula.sh v1.2.3 [base url]
set -eu

version=${1:?usage: $0 <version> [base url]}
number=${version#v}
base=${2:-https://github.com/robbespo00/portlore/releases/download/$version}
cd "$(dirname "$0")/.."

archive_lines() {
  archive="portlore_${number}_$1.tar.gz"
  sum=$(awk -v name="./$archive" '$2 == name { print $1 }' dist/checksums.txt)
  [ -n "$sum" ] || { echo "$archive is not in dist/checksums.txt" >&2; exit 1; }
  printf '      url "%s/%s"\n      sha256 "%s"\n' "$base" "$archive" "$sum"
}

# Read before printing, because a failure inside the text would go unnoticed.
darwin_arm64=$(archive_lines darwin_arm64)
darwin_amd64=$(archive_lines darwin_amd64)
linux_arm64=$(archive_lines linux_arm64)
linux_amd64=$(archive_lines linux_amd64)

cat <<FORMULA
class Portlore < Formula
  desc "Home page for your localhost: what runs on which port, and what usually does"
  homepage "https://github.com/robbespo00/portlore"
  version "$number"
  license "MIT"

  on_macos do
    on_arm do
$darwin_arm64
    end
    on_intel do
$darwin_amd64
    end
  end

  on_linux do
    depends_on "lsof"

    on_arm do
$linux_arm64
    end
    on_intel do
$linux_amd64
    end
  end

  def install
    bin.install "portlore"
  end

  def caveats
    <<~EOS
      Run the dashboard now and at every login:
        portlore start

      Before uninstalling, stop it:
        portlore stop
    EOS
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/portlore version")
    assert_match(/^\\d+$/, shell_output("#{bin}/portlore free 8000").strip)
  end
end
FORMULA
