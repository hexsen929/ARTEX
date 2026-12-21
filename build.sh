#!/usr/bin/env bash
# OpenAI cross-platform release builder.
#
# The default mode builds one target and embeds the already-exported frontend.
# `./build.sh --release` builds and packages all supported desktop/server targets.
#
# Environment variables:
#   OPENAI_TARGET_OS=linux             One target OS in single-target mode.
#   OPENAI_TARGET_ARCH=amd64           One target arch in single-target mode.
#   OPENAI_TARGETS=linux/amd64,...     Comma-separated targets for multi-target mode.
#   OPENAI_BUILD_VERSION=vX.Y.Z        Version embedded in the binary and archive name.
#   OPENAI_OUTPUT=/path/to/openai       Explicit binary path in single-target mode.
#   OPENAI_OUTPUT_DIR=dist             Directory for default binary paths.
#   OPENAI_PACKAGE=1                   Create a zip archive for each target.
#   OPENAI_PACKAGE_DIR=dist            Directory for release archives.
#   OPENAI_COMPRESS=off                UPX mode: off, auto, or required.
#   OPENAI_UPX_ARGS="--best --lzma"    Arguments passed to UPX.
#   OPENAI_SKIP_FRONTEND=1             Reuse server/webui/dist (for CI artifact builds).
#   OPENAI_SKIP_NPM_CI=1               Skip npm ci while rebuilding the frontend.
#   OPENAI_GOSUMDB=sum.golang.org      Go checksum database.
set -euo pipefail

cd "$(cd "$(dirname "$0")" && pwd)"

info() { printf '\033[36m[*]\033[0m %s\n' "$*"; }
ok() { printf '\033[32m[+]\033[0m %s\n' "$*"; }
warn() { printf '\033[33m[!]\033[0m %s\n' "$*" >&2; }
die() { printf '\033[31m[x]\033[0m %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage:
  ./build.sh                         Build for the current OS and architecture
  ./build.sh --target linux/amd64   Build one specific target
  ./build.sh --release               Build and package all supported targets

Options:
  --release              Build the amd64/arm64 targets for Linux, macOS, and Windows, and generate zips
  --target OS/ARCH       Set a single target, e.g. windows/amd64
  --upx                  Force UPX compression of the binary (may affect compatibility on some Linux environments)
  --no-compress          No UPX; use only Go linker trimming and zip compression
  --help                 Show this help

The multi-target list can be overridden via OPENAI_TARGETS, e.g.:
  OPENAI_TARGETS=linux/amd64,windows/amd64 ./build.sh --release
EOF
}

RELEASE_TARGETS_DEFAULT="linux/amd64,linux/arm64,darwin/amd64,darwin/arm64,windows/amd64"
OPENAI_RELEASE="${OPENAI_RELEASE:-0}"
OPENAI_COMPRESS="${OPENAI_COMPRESS:-off}"
OPENAI_PACKAGE="${OPENAI_PACKAGE:-0}"

while [ "$#" -gt 0 ]; do
  case "$1" in
    --release)
      OPENAI_RELEASE=1
      OPENAI_PACKAGE=1
      shift
      ;;
    --target)
      [ "$#" -ge 2 ] || die "--target requires an OS/ARCH argument"
      target_arg="$2"
      case "$target_arg" in
        */*)
          OPENAI_TARGET_OS="${target_arg%%/*}"
          OPENAI_TARGET_ARCH="${target_arg##*/}"
          OPENAI_TARGETS="$target_arg"
          ;;
        *) die "target must be OS/ARCH, e.g. linux/amd64" ;;
      esac
      shift 2
      ;;
    --no-compress)
      OPENAI_COMPRESS=0
      shift
      ;;
    --upx)
      OPENAI_COMPRESS=required
      shift
      ;;
    --help|-h)
      usage
      exit 0
      ;;
    *) die "unknown argument: $1 (use --help for usage)" ;;
  esac
done

command -v go >/dev/null 2>&1 || die "Go not detected (the project requires Go 1.26 or newer)"

OPENAI_GOSUMDB="${OPENAI_GOSUMDB:-sum.golang.org}"
if [ -z "${OPENAI_BUILD_VERSION:-}" ]; then
  if command -v git >/dev/null 2>&1 && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
    OPENAI_BUILD_VERSION="$(git describe --tags --always --dirty)"
  else
    OPENAI_BUILD_VERSION="dev"
  fi
fi
# Release tags are commonly passed with a v prefix; keep the binary version consistent.
OPENAI_BUILD_VERSION="${OPENAI_BUILD_VERSION#v}"
# Source revision, shown by /health and the UI next to the version. Docker builds
# pass it explicitly because the build context has no .git; a local build derives
# it from the checkout.
OPENAI_REVISION="${OPENAI_REVISION:-}"
if [ -z "$OPENAI_REVISION" ] && command -v git >/dev/null 2>&1 \
   && git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
  OPENAI_REVISION="$(git rev-parse HEAD 2>/dev/null || true)"
fi
OPENAI_OUTPUT_DIR="${OPENAI_OUTPUT_DIR:-dist}"
OPENAI_PACKAGE_DIR="${OPENAI_PACKAGE_DIR:-$OPENAI_OUTPUT_DIR}"
OPENAI_UPX_ARGS="${OPENAI_UPX_ARGS:---best --lzma}"

if [ "${OPENAI_RELEASE}" = "1" ]; then
  OPENAI_TARGETS="${OPENAI_TARGETS:-$RELEASE_TARGETS_DEFAULT}"
else
  OPENAI_TARGET_OS="${OPENAI_TARGET_OS:-$(GOSUMDB="$OPENAI_GOSUMDB" go env GOOS)}"
  OPENAI_TARGET_ARCH="${OPENAI_TARGET_ARCH:-$(GOSUMDB="$OPENAI_GOSUMDB" go env GOARCH)}"
  OPENAI_TARGETS="${OPENAI_TARGETS:-${OPENAI_TARGET_OS}/${OPENAI_TARGET_ARCH}}"
fi

if [ "${OPENAI_SKIP_FRONTEND:-0}" = "1" ]; then
  [ -d server/webui/dist ] || die "OPENAI_SKIP_FRONTEND=1 but server/webui/dist does not exist"
else
  command -v npm >/dev/null 2>&1 || die "npm not detected (building the frontend static assets requires Node.js/npm)"
  # Next.js 16 requires Node >= 20.9; CI and the Dockerfile use Node 22.
  node_ver="$(node --version 2>/dev/null | sed 's/^v//')"
  node_major="${node_ver%%.*}"; node_rest="${node_ver#*.}"; node_minor="${node_rest%%.*}"
  if [ -z "$node_major" ] || [ "$node_major" -lt 20 ] || { [ "$node_major" -eq 20 ] && [ "${node_minor:-0}" -lt 9 ]; }; then
    die "Node.js >= 20.9 is required to build the frontend (found ${node_ver:-none}); Node 22 LTS recommended. Install via nvm/fnm/NodeSource, or set OPENAI_SKIP_FRONTEND=1 to reuse server/webui/dist."
  fi
  command -v rsync >/dev/null 2>&1 || die "rsync not detected"
  info "Building frontend static assets"
  if [ "${OPENAI_SKIP_NPM_CI:-0}" != "1" ]; then
    (cd web && npm ci --ignore-scripts)
  fi
  (cd web && npm run build:static)
  info "Syncing frontend assets to server/webui/dist"
  mkdir -p server/webui/dist
  rsync -a --delete web/out/ server/webui/dist/
fi

compress_binary() {
  binary="$1"
  goos="$2"
  case "$OPENAI_COMPRESS" in
    0|off|false|none)
      info "Skipping UPX: $binary"
      return 0
      ;;
    auto|required|true|1) ;;
    *) die "OPENAI_COMPRESS must be off, auto, or required" ;;
  esac

  if ! command -v upx >/dev/null 2>&1; then
    if [ "$OPENAI_COMPRESS" = "required" ]; then
      die "OPENAI_COMPRESS=required but upx was not detected"
    fi
    warn "upx not detected; keeping the linker-compressed result: $binary"
    return 0
  fi

  before=$(wc -c < "$binary" | tr -d ' ')
  upx_args="$OPENAI_UPX_ARGS"
  [ "$goos" = "darwin" ] && upx_args="$upx_args --force-macos"
  # shellcheck disable=SC2086
  if ! upx $upx_args -- "$binary"; then
    if [ "$OPENAI_COMPRESS" = "required" ]; then
      die "UPX compression failed: $binary"
    fi
    warn "UPX does not support this target format; keeping the uncompressed binary: $binary"
    return 0
  fi
  after=$(wc -c < "$binary" | tr -d ' ')
  ok "UPX compression done: $binary (${before} -> ${after} bytes)"
}

package_binary() {
  binary="$1"
  goos="$2"
  goarch="$3"
  package_name="openai-${OPENAI_BUILD_VERSION}-${goos}-${goarch}"
  package_root="${OPENAI_PACKAGE_DIR}/${package_name}"
  archive="${OPENAI_PACKAGE_DIR}/${package_name}.zip"

  command -v zip >/dev/null 2>&1 || die "packaging requires zip"
  rm -rf "$package_root" "$archive"
  mkdir -p "$package_root"
  cp "$binary" "$package_root/"
  # The guardian start script is the official entry point: the page's one-click
  # update relies on it to relaunch the process after it exits; running the openai
  # binary directly means it never comes back up after an update. Ship only the one
  # matching the target OS.
  if [ "$goos" = "windows" ]; then
    cp start.bat "$package_root/"
  else
    cp start.sh "$package_root/"
    chmod +x "$package_root/start.sh"
  fi
  cp -R skills "$package_root/"
  # V0.5 domain corpus is a searchable offline reference bundle, not a direct skill.
  if [ -d data/v05 ]; then mkdir -p "$package_root/data"; cp -R data/v05 "$package_root/data/"; fi
  # Optional extension definitions and the explicit API importer accompany the
  # skills; neither is executed or imported when the application starts.
  mkdir -p "$package_root/packaging" "$package_root/scripts"
  cp -R packaging/local-capabilities "$package_root/packaging/"
  cp packaging/tools-manifest.json "$package_root/packaging/"
  cp scripts/import_capabilities.py scripts/import_offline_resources.py "$package_root/scripts/"
  cp config.example.json "$package_root/"
  if [ -f README.md ]; then cp README.md "$package_root/"; fi
  (cd "$OPENAI_PACKAGE_DIR" && zip -q -r -9 "$(basename "$archive")" "$(basename "$package_root")")
  rm -rf "$package_root"
  ok "Release archive: $archive"
}

build_target() {
  target="$1"
  case "$target" in
    */*) ;;
    *) die "invalid target: $target (must be OS/ARCH)" ;;
  esac
  goos="${target%%/*}"
  goarch="${target##*/}"
  case "$goos" in
    linux|darwin|windows) ;;
    *) die "unsupported OS: $goos (supported: linux, darwin, windows)" ;;
  esac

  binary_name="openai"
  [ "$goos" = "windows" ] && binary_name="openai.exe"
  if [ -n "${OPENAI_OUTPUT:-}" ] && [ "$OPENAI_RELEASE" != "1" ]; then
    output="$OPENAI_OUTPUT"
  else
    output="${OPENAI_OUTPUT_DIR}/openai-${goos}-${goarch}/${binary_name}"
  fi
  mkdir -p "$(dirname "$output")"

  info "Compiling ${goos}/${goarch}, version ${OPENAI_BUILD_VERSION}${OPENAI_REVISION:+ (${OPENAI_REVISION:0:12})}"
  LDFLAGS="-s -w -buildid= -X main.version=${OPENAI_BUILD_VERSION}"
  [ -n "${OPENAI_REVISION:-}" ] && LDFLAGS="${LDFLAGS} -X main.revision=${OPENAI_REVISION}"
  GOSUMDB="$OPENAI_GOSUMDB" \
  CGO_ENABLED=0 \
  GOOS="$goos" \
  GOARCH="$goarch" \
  go build \
    -tags embedui \
    -trimpath \
    -ldflags "${LDFLAGS}" \
    -o "$output" \
    ./cmd/openai

  compress_binary "$output" "$goos"
  if command -v file >/dev/null 2>&1; then file "$output"; fi
  if [ "$OPENAI_PACKAGE" = "1" ]; then package_binary "$output" "$goos" "$goarch"; fi
  ok "Build complete: $output"
}

write_checksums() {
  [ "$OPENAI_PACKAGE" = "1" ] || return 0
  checksum_file="$OPENAI_PACKAGE_DIR/SHA256SUMS"
  if command -v sha256sum >/dev/null 2>&1; then
    (cd "$OPENAI_PACKAGE_DIR" && for archive in *.zip; do sha256sum "$archive"; done > "$(basename "$checksum_file")")
  elif command -v shasum >/dev/null 2>&1; then
    (cd "$OPENAI_PACKAGE_DIR" && for archive in *.zip; do shasum -a 256 "$archive"; done > "$(basename "$checksum_file")")
  else
    warn "Neither sha256sum nor shasum detected; skipping SHA256SUMS"
    return 0
  fi
  ok "Checksum file: $checksum_file"
}

mkdir -p "$OPENAI_OUTPUT_DIR"
if [ "$OPENAI_PACKAGE" = "1" ]; then mkdir -p "$OPENAI_PACKAGE_DIR"; fi

old_ifs="$IFS"
IFS=','
read -r -a targets <<< "$OPENAI_TARGETS"
IFS="$old_ifs"
[ "${#targets[@]}" -gt 0 ] || die "OPENAI_TARGETS must not be empty"
for target in "${targets[@]}"; do
  target="${target//[[:space:]]/}"
  [ -n "$target" ] || continue
  build_target "$target"
done

if [ "$OPENAI_PACKAGE" = "1" ]; then
  write_checksums
  info "Release packages generated in: $OPENAI_PACKAGE_DIR"
fi
