#!/usr/bin/env bash
# DeepSentry 一键交叉编译（版本取自 VERSION）

set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
cd "$ROOT"

APP_NAME="deepsentry"
OUTPUT_DIR="build"
APP_VERSION="$(tr -d '[:space:]' < VERSION)"
BUILD_TIME="${DEEPSENTRY_BUILD_LABEL:-$(date '+%Y-%m-%d')}"
LDFLAGS="-s -w -X 'ai-edr/internal/ui.Version=${APP_VERSION}' -X 'ai-edr/internal/ui.BuildTime=${BUILD_TIME}'"

STAGING="$(mktemp -d "${TMPDIR:-/tmp}/deepsentry-build.XXXXXX")"
trap 'rm -rf "$STAGING"' EXIT
mkdir -p "$STAGING/bin" "$OUTPUT_DIR/bin"

# Replace an executable by directory-entry swap. macOS can cache a security
# decision against an inode; overwriting an ad-hoc signed binary in place may
# leave the old path SIGKILLed even when its bytes are identical.
replace_file() {
  local src="$1" dst="$2"
  local tmp="${dst}.tmp.$$"
  cp "$src" "$tmp"
  chmod 0755 "$tmp"
  mv -f "$tmp" "$dst"
}

build_main() {
  local goos=$1 goarch=$2
  local out="$STAGING/${APP_NAME}-${goos}-${goarch}"
  [[ "$goos" == "windows" ]] && out="${out}.exe"

  echo "🔨 $goos/$goarch → $(basename "$out")"
  # Build the package, not a hand-maintained list of files. Go will select
  # console_windows.go/console_other.go through build tags, new entry files
  # cannot be silently omitted, and module metadata stays attributable.
  env CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch \
    go build -trimpath -buildvcs=false -ldflags "$LDFLAGS" -o "$out" ./cmd
}

build_aux() {
  local name=$1 pkg=$2
  local goos=$3 goarch=$4
  local out="$STAGING/bin/${name}-${goos}-${goarch}"
  [[ "$goos" == "windows" ]] && out="${out}.exe"
  env CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch \
    go build -trimpath -buildvcs=false -ldflags "$LDFLAGS" -o "$out" "$pkg"
}

platforms=(
  "darwin/amd64"
  "darwin/arm64"
  "linux/amd64"
  "linux/arm64"
  "linux/386"
  "windows/amd64"
  "windows/386"
)

echo "🏷  版本: v${APP_VERSION}  ·  Build Time: ${BUILD_TIME}"
echo "🚀 开始编译..."
echo "------------------------------------------"
for p in "${platforms[@]}"; do
  IFS=/ read -r goos goarch <<< "$p"
  build_main "$goos" "$goarch"
done

# 当前主机架构的 benchmark / smoke（便于本地评测）
HOST_OS=$(go env GOOS)
HOST_ARCH=$(go env GOARCH)
if [[ "$HOST_OS" == "darwin" ]]; then
  bash scripts/build-computer-helper.sh "$STAGING/computer-use-helper"
fi
build_aux benchmark ./cmd/benchmark/main.go "$HOST_OS" "$HOST_ARCH"
build_aux smoke ./cmd/smoke/main.go "$HOST_OS" "$HOST_ARCH"
build_aux toolsmoke ./cmd/toolsmoke/main.go "$HOST_OS" "$HOST_ARCH"

# 只替换构建脚本拥有的已知产物；build/ 下的配置副本、报告、ZIP 和用户文件不删除。
# 不能使用 deepsentry-*-* 通配符，它会误删发布包
# deepsentry-v<version>-all-platforms.zip。
for p in "${platforms[@]}"; do
  IFS=/ read -r goos goarch <<< "$p"
  artifact="${APP_NAME}-${goos}-${goarch}"
  [[ "$goos" == "windows" ]] && artifact="${artifact}.exe"
  rm -f "$OUTPUT_DIR/$artifact"
done
rm -f "$OUTPUT_DIR/deepsentry" "$OUTPUT_DIR/deepsentry.exe"
find "$OUTPUT_DIR/bin" -maxdepth 1 -type f \( -name 'deepsentry' -o -name 'deepsentry.exe' -o -name 'benchmark-*' -o -name 'smoke-*' -o -name 'toolsmoke-*' \) -delete
cp "$STAGING"/deepsentry-* "$OUTPUT_DIR/"
cp "$STAGING"/bin/* "$OUTPUT_DIR/bin/"
if [[ -f "$STAGING/computer-use-helper" ]]; then
  replace_file "$STAGING/computer-use-helper" "$OUTPUT_DIR/computer-use-helper"
  replace_file "$STAGING/computer-use-helper" "$OUTPUT_DIR/bin/computer-use-helper"
  replace_file "$STAGING/computer-use-helper" "$ROOT/computer-use-helper"
fi

HOST_BINARY="$STAGING/${APP_NAME}-${HOST_OS}-${HOST_ARCH}"
HOST_ALIAS="$OUTPUT_DIR/bin/deepsentry"
ROOT_ALIAS="$ROOT/deepsentry"
if [[ "$HOST_OS" == "windows" ]]; then
  HOST_BINARY="${HOST_BINARY}.exe"
  HOST_ALIAS="${HOST_ALIAS}.exe"
  ROOT_ALIAS="${ROOT_ALIAS}.exe"
fi
replace_file "$HOST_BINARY" "$HOST_ALIAS"
replace_file "$HOST_BINARY" "$OUTPUT_DIR/$(basename "$HOST_ALIAS")"
replace_file "$HOST_BINARY" "$ROOT_ALIAS"

# Fail the build if any default entry point was left on an older binary.
cmp "$HOST_BINARY" "$HOST_ALIAS"
cmp "$HOST_BINARY" "$OUTPUT_DIR/$(basename "$HOST_ALIAS")"
cmp "$HOST_BINARY" "$ROOT_ALIAS"
if [[ -f "$STAGING/computer-use-helper" ]]; then
  for helper in "$OUTPUT_DIR/computer-use-helper" "$OUTPUT_DIR/bin/computer-use-helper" "$ROOT/computer-use-helper"; do
    cmp "$STAGING/computer-use-helper" "$helper"
  done
fi

# 配置与环境文件可能含密钥。既不删除也不打包，只收紧现有文件权限。
find "$OUTPUT_DIR" -maxdepth 1 -type f \( -iname 'config*.yaml' -o -name '.env' \) -exec chmod 600 {} +

# 公开校验清单与 Release/ZIP 的主程序及本次构建的桌面 helper 一致。
# 不列出本机别名和 bin/ 下的内部 benchmark/smoke，否则用户下载 Release
# 后执行 `shasum -c SHA256SUMS` 会因缺少非发布文件而误报失败。
release_artifacts=()
for p in "${platforms[@]}"; do
  IFS=/ read -r goos goarch <<< "$p"
  artifact="${APP_NAME}-${goos}-${goarch}"
  [[ "$goos" == "windows" ]] && artifact="${artifact}.exe"
  release_artifacts+=("$artifact")
done
if [[ -f "$STAGING/computer-use-helper" ]]; then
  release_artifacts+=("computer-use-helper")
fi
cp README.md "$OUTPUT_DIR/README.md"
cp CHANGELOG.md "$OUTPUT_DIR/CHANGELOG.md"
cp VERSION "$OUTPUT_DIR/VERSION"
cp docs/Computer-Use.md "$OUTPUT_DIR/Computer-Use.md"
cp config.example.yaml "$OUTPUT_DIR/config.example.yaml"
cp hawkeye-mcp-server.mjs "$OUTPUT_DIR/hawkeye-mcp-server.mjs"
mkdir -p "$OUTPUT_DIR/docs"
# Public guides are explicit: local research notes and evidence are never copied.
for guide in "Computer-Use.md" "操作手册.md" "HawkEye-MCP-深度适配.md" "FofaMap-MCP-适配.md" "聊天机器人接入.md" "终端接入与每日巡检.md" "DeepSeek-适配.md" "DeepSeek-Search.md" "文档能力-2.0.6.md" "Remote-Connections.md" "Verification-2.0.6.md" "Operator-2.0.7.md" "Verification-2.0.7.md" "Cases-2.0.7.md"; do
  cp "docs/$guide" "$OUTPUT_DIR/docs/$guide"
  release_artifacts+=("docs/$guide")
done
# Public demonstrations contain only synthetic inputs and aggregate results.
mkdir -p "$OUTPUT_DIR/docs/examples/2.0.7"
for example in results.json report-excerpt.txt; do
  cp "docs/examples/2.0.7/$example" "$OUTPUT_DIR/docs/examples/2.0.7/$example"
  release_artifacts+=("docs/examples/2.0.7/$example")
done
# Binary distributions retain the pinned crypto dependency's BSD notice.
mkdir -p "$OUTPUT_DIR/docs/ssh-crypto"
for notice in LICENSE DEEPSENTRY.md DEEPSENTRY-PATCH.json; do
  cp "third_party/xcrypto/$notice" "$OUTPUT_DIR/docs/ssh-crypto/$notice"
  release_artifacts+=("docs/ssh-crypto/$notice")
done
mkdir -p "$OUTPUT_DIR/assets"
cp assets/DeepSentry-v2.0.7-poster.png "$OUTPUT_DIR/assets/DeepSentry-v2.0.7-poster.png"
cp LICENSE "$OUTPUT_DIR/LICENSE"
cp SECURITY.md "$OUTPUT_DIR/SECURITY.md"
release_artifacts+=("README.md" "CHANGELOG.md" "VERSION" "LICENSE" "SECURITY.md" "Computer-Use.md" "config.example.yaml" "hawkeye-mcp-server.mjs" "assets/DeepSentry-v2.0.7-poster.png")
# Bundled playbooks must travel with standalone binaries. Keep them in a
# build-owned directory so project/user Skill roots are never overwritten.
bundled_dir="$OUTPUT_DIR/bundled-skills"
if [[ -e "$bundled_dir" && ! -f "$bundled_dir/.deepsentry-bundled" ]]; then
  echo "拒绝覆盖非构建产物: $bundled_dir" >&2
  exit 1
fi
rm -rf "$bundled_dir"
mkdir -p "$bundled_dir"
cp -R skills/. "$bundled_dir/"
find "$bundled_dir" -type f \( -name '.DS_Store' -o -name '._*' \) -delete
touch "$bundled_dir/.deepsentry-bundled"
while IFS= read -r -d '' skill_file; do
  release_artifacts+=("${skill_file#"$OUTPUT_DIR"/}")
done < <(find "$bundled_dir" -type f -print0 | sort -z)
(
  cd "$OUTPUT_DIR"
  printf './%s\0' "${release_artifacts[@]}" | sort -z | xargs -0 shasum -a 256
) > "$OUTPUT_DIR/SHA256SUMS"

# Include deployment requirements and matching hashes in the archive itself.
release_zip="$OUTPUT_DIR/${APP_NAME}-v${APP_VERSION}-all-platforms.zip"
# The macOS system zip omits UTF-8 filename flags. Use the Go standard library
# so Chinese guides keep their names in Windows/Python and other extractors.
go run ./cmd/releasepack --root "$OUTPUT_DIR" --out "$(basename "$release_zip")"
(
  cd "$OUTPUT_DIR"
  shasum -a 256 "$(basename "$release_zip")"
) > "$release_zip.sha256"

echo "------------------------------------------"
echo "✅ 编译完成"
echo "💡 运行: cd build && ./deepsentry -c config.yaml"
echo "   或:   ./build/bin/deepsentry -c build/config.yaml"
ls -lh "$OUTPUT_DIR"
ls -lh "$OUTPUT_DIR/bin" 2>/dev/null || true
