#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "${SCRIPT_DIR}/.." && pwd)"
cd "${ROOT_DIR}"

if ! command -v go >/dev/null 2>&1; then
  echo "error: go toolchain not found in PATH" >&2
  exit 1
fi

VERSION="${VERSION:-0.1.0}"

ARCH="${GOARCH:-${1:-}}"
if [[ -z "${ARCH}" ]]; then
  case "$(uname -m)" in
    arm64|aarch64) ARCH="arm64" ;;
    x86_64|amd64)  ARCH="amd64" ;;
    *)
      echo "error: unsupported architecture $(uname -m); set GOARCH=arm64 or GOARCH=amd64" >&2
      exit 1
      ;;
  esac
fi

if [[ "${ARCH}" != "arm64" && "${ARCH}" != "amd64" ]]; then
  echo "error: unsupported GOARCH '${ARCH}' (expected arm64 or amd64)" >&2
  exit 1
fi

ICON_SRC="${ROOT_DIR}/assets/Reword.icns"
if [[ ! -f "${ICON_SRC}" ]]; then
  echo "error: missing app icon at ${ICON_SRC}" >&2
  exit 1
fi

APP_DIR="${ROOT_DIR}/dist/Reword.app"
CONTENTS_DIR="${APP_DIR}/Contents"
MACOS_DIR="${CONTENTS_DIR}/MacOS"
RESOURCES_DIR="${CONTENTS_DIR}/Resources"

rm -rf "${APP_DIR}"
mkdir -p "${MACOS_DIR}" "${RESOURCES_DIR}"

echo "Building Reword v${VERSION} (darwin/${ARCH})..."
CGO_ENABLED=0 GOOS=darwin GOARCH="${ARCH}" \
  go build \
  -trimpath \
  -tags "mygo_nowebview,mygo_noinspector" \
  -ldflags="-s -w -X github.com/egoist/mygo.production=1 -X main.appVersion=${VERSION}" \
  -o "${MACOS_DIR}/Reword" .

chmod +x "${MACOS_DIR}/Reword"
cp "${ICON_SRC}" "${RESOURCES_DIR}/Reword.icns"

# Localized InfoPlist.strings lets Finder, Launchpad, and the menu bar display "辞达"
# while keeping the bundle path (/Applications/Reword.app) and executable pure ASCII.
for LOCALE in zh_Hans en; do
  mkdir -p "${RESOURCES_DIR}/${LOCALE}.lproj"
  cat > "${RESOURCES_DIR}/${LOCALE}.lproj/InfoPlist.strings" <<'STRINGS'
"CFBundleDisplayName" = "辞达";
"CFBundleName" = "辞达";
STRINGS
done

cat > "${CONTENTS_DIR}/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key>
	<string>辞达</string>
	<key>CFBundleDisplayName</key>
	<string>辞达</string>
	<key>LSHasLocalizedDisplayName</key>
	<true/>
	<key>CFBundleIdentifier</key>
	<string>com.reword.app</string>
	<key>CFBundleExecutable</key>
	<string>Reword</string>
	<key>CFBundleIconFile</key>
	<string>Reword.icns</string>
	<key>CFBundleShortVersionString</key>
	<string>${VERSION}</string>
	<key>CFBundleVersion</key>
	<string>${VERSION}</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
	<key>LSUIElement</key>
	<true/>
	<key>NSMicrophoneUsageDescription</key>
	<string>辞达需要访问麦克风以进行语音输入与转写。</string>
	<key>NSHighResolutionCapable</key>
	<true/>
</dict>
</plist>
EOF

if command -v codesign >/dev/null 2>&1; then
  SIGN_ID="${SIGN_IDENTITY:-}"
  if [[ -z "${SIGN_ID}" ]] && command -v security >/dev/null 2>&1; then
    SIGN_ID="$(security find-identity -v -p codesigning 2>/dev/null \
      | sed -n 's/^[[:space:]]*[0-9]*)[[:space:]]*[A-F0-9]\{40\}[[:space:]]*"\(.*\)"/\1/p' \
      | head -n 1 || true)"
  fi
  if [[ -n "${SIGN_ID}" && "${SIGN_ID}" != "-" ]]; then
    echo "Signing ${APP_DIR} with identity '${SIGN_ID}'..."
    codesign --force --deep --sign "${SIGN_ID}" "${APP_DIR}"
  else
    echo "Ad-hoc signing ${APP_DIR}..."
    codesign --force --deep --sign - "${APP_DIR}"
  fi
else
  echo "note: codesign not found; skipping signing (run on macOS to sign)"
fi

if [[ "${INSTALL:-0}" == "1" ]]; then
  INSTALL_DIR="/Applications/Reword.app"
  LSREG="/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister"
  rm -rf "${INSTALL_DIR}"
  cp -R "${APP_DIR}" "${INSTALL_DIR}"
  if [[ -x "${LSREG}" ]]; then
    "${LSREG}" -u "${APP_DIR}" >/dev/null 2>&1 || true
    "${LSREG}" -f "${INSTALL_DIR}" >/dev/null 2>&1 || true
  fi
  rm -rf "${APP_DIR}"
  echo "Installed ${INSTALL_DIR} (darwin/${ARCH}, v${VERSION})"
  echo "Run: open ${INSTALL_DIR}"
else
  echo "Packaged ${APP_DIR} (darwin/${ARCH}, v${VERSION})"
  echo "Run: open dist/Reword.app"
fi
