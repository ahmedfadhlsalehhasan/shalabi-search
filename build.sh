#!/usr/bin/env bash
# Build Shalabi Search for Windows x64 (works on Linux or in Git Bash).
#   ./build.sh app        -> dist/ShalabiSearch.exe
#   ./build.sh installer  -> dist/ShalabiSearch-Setup.exe  (embeds payload/ShalabiSearch.exe)
#   ./build.sh msix       -> dist/ShalabiSearch.msix       (needs MSIX_IDENTITY_NAME, MSIX_PUBLISHER, MSIX_PUBLISHER_DISPLAY_NAME)
#   ./build.sh all        -> all of the above (unsigned)
set -euo pipefail
cd "$(dirname "$0")"
VERSION="${VERSION:-$(cat VERSION)}"
VER="${VERSION}.0"
VERC="${VER//./,}"
RC="$(command -v llvm-rc || ls /usr/bin/llvm-rc-* 2>/dev/null | sort -V | tail -1)"
CVT="$(command -v llvm-cvtres || ls /usr/bin/llvm-cvtres-* 2>/dev/null | sort -V | tail -1)"
mkdir -p dist build
gen() { sed -e "s/@VER@/${VER}/g" -e "s/@VERC@/${VERC}/g" "$1.in" > "$1"; }
export GOOS=windows GOARCH=amd64 CGO_ENABLED=0

build_app() {
  gen app.rc; gen app.manifest
  "$RC" /fo build/app.res app.rc
  "$CVT" /machine:x64 /out:rsrc_windows_amd64.syso build/app.res >/dev/null
  go build -trimpath -ldflags "-H windowsgui -buildid= -X main.appVersion=${VERSION}" -o dist/ShalabiSearch.exe .
  echo "built dist/ShalabiSearch.exe ${VERSION}"
}

build_installer() {
  mkdir -p payload
  [ -f payload/ShalabiSearch.exe ] || cp dist/ShalabiSearch.exe payload/ShalabiSearch.exe
  gen setup.rc; gen setup.manifest
  "$RC" /fo build/setup.res setup.rc
  "$CVT" /machine:x64 /out:rsrc_windows_amd64.syso build/setup.res >/dev/null
  go build -trimpath -tags installer -ldflags "-H windowsgui -buildid= -X main.version=${VERSION}" -o dist/ShalabiSearch-Setup.exe .
  echo "built dist/ShalabiSearch-Setup.exe ${VERSION}"
}

build_msix() {
  python3 make_msix.py --exe dist/ShalabiSearch.exe --version "${VER}" --out dist/ShalabiSearch.msix
}

case "${1:-all}" in
  app) build_app ;;
  installer) build_installer ;;
  msix) build_msix ;;
  all) build_app; rm -f payload/ShalabiSearch.exe; build_installer
       if [ -n "${MSIX_IDENTITY_NAME:-}" ]; then build_msix; fi ;;
  *) echo "usage: $0 [app|installer|msix|all]"; exit 1 ;;
esac
