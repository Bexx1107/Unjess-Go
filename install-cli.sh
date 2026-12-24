#!/usr/bin/env bash
# Unjess CLI Universal Installer (Linux, macOS, Windows)
set -euo pipefail

REPO="Bexx1107/Unjess-Go"
FALLBACK_VERSION="3.4.1"
FALLBACK_HASH_AMD64="37260c8a141356652431a51a653b85a10ba77ab5c6d3aeede1a58e9ccb10ff8d"
FALLBACK_HASH_ARM64="ab2b2be58672c88f109c00ad296538d2bc2c7483c209733d6f508c2c697087fb"

CYAN='\033[0;36m'
GREEN='\033[0;32m'
GRAY='\033[0;90m'
RED='\033[0;31m'
NC='\033[0m'

# If running under Windows Git Bash / MSYS
if [[ "${OSTYPE:-}" == "msys" || "${OSTYPE:-}" == "cygwin" || "${OSTYPE:-}" == "win32" ]] && command -v powershell.exe >/dev/null 2>&1; then
    echo "Windows environment detected. Launching PowerShell CLI installer..."
    powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "irm https://unjess.si/install-cli.ps1 | iex"
    exit 0
fi

# Detect architecture
ARCH="$(uname -m)"
case "$ARCH" in
    x86_64|amd64)
        BIN_NAME="unjess-linux-amd64"
        MANIFEST_URL_KEY="cli_linux_amd64_url"
        MANIFEST_HASH_KEY="cli_linux_amd64_sha256"
        FALLBACK_HASH="$FALLBACK_HASH_AMD64"
        ;;
    aarch64|arm64)
        BIN_NAME="unjess-linux-arm64"
        MANIFEST_URL_KEY="cli_linux_arm64_url"
        MANIFEST_HASH_KEY="cli_linux_arm64_sha256"
        FALLBACK_HASH="$FALLBACK_HASH_ARM64"
        ;;
    *)
        echo -e "${RED}Unsupported architecture: $ARCH${NC}"
        echo "Supported architectures: x86_64 (amd64), aarch64 (arm64)"
        exit 1
        ;;
esac

fetch_url() {
    local url="$1"
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL --max-time 10 -H "User-Agent: unjess-installer" "$url"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO- --timeout=10 --user-agent="unjess-installer" "$url"
    else
        return 1
    fi
}

download_file() {
    local url="$1"
    local out="$2"
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL -H "User-Agent: unjess-installer" "$url" -o "$out"
    elif command -v wget >/dev/null 2>&1; then
        wget -qO "$out" --user-agent="unjess-installer" "$url"
    else
        echo -e "${RED}Error: curl or wget is required to install Unjess CLI.${NC}"
        exit 1
    fi
}

is_sha256() {
    [[ "$1" =~ ^[0-9a-f]{64}$ ]]
}

compute_sha256() {
    local file="$1"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$file" | awk '{print tolower($1)}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "$file" | awk '{print tolower($1)}'
    elif command -v openssl >/dev/null 2>&1; then
        openssl dgst -sha256 "$file" | awk '{print tolower($NF)}'
    elif command -v python3 >/dev/null 2>&1; then
        python3 -c "import hashlib,sys;print(hashlib.sha256(open(sys.argv[1],'rb').read()).hexdigest())" "$file"
    else
        return 1
    fi
}

RESOLVED_VERSION=""
DOWNLOAD_URL=""
EXPECTED_HASH=""
METADATA_SOURCE=""

# 1. Authoritative lookup: GitHub Releases API latest (native sha256 digest)
if command -v python3 >/dev/null 2>&1; then
    if API_JSON="$(fetch_url "https://api.github.com/repos/${REPO}/releases/latest" 2>/dev/null || true)" && [[ -n "$API_JSON" ]]; then
        PARSED="$(printf '%s' "$API_JSON" | python3 -c '
import json, sys
try:
    d = json.load(sys.stdin)
    target = sys.argv[1]
    tag = str(d.get("tag_name", "")).lstrip("vV")
    for a in d.get("assets", []):
        if a.get("name") == target:
            dig = str(a.get("digest", "")).strip().lower()
            if dig.startswith("sha256:"):
                dig = dig[7:]
            url = str(a.get("browser_download_url", "")).strip()
            if tag and url and len(dig) == 64:
                print(f"{tag}\n{url}\n{dig}")
            break
except Exception:
    pass
' "$BIN_NAME" 2>/dev/null || true)"
        if [[ -n "$PARSED" ]]; then
            RESOLVED_VERSION="$(printf '%s\n' "$PARSED" | sed -n '1p')"
            DOWNLOAD_URL="$(printf '%s\n' "$PARSED" | sed -n '2p')"
            EXPECTED_HASH="$(printf '%s\n' "$PARSED" | sed -n '3p')"
            METADATA_SOURCE="GitHub Releases API"
        fi
    fi

    # 2. Secondary lookup: unjess.si version.json manifest
    if [[ -z "$EXPECTED_HASH" ]]; then
        if MANIFEST_JSON="$(fetch_url "https://unjess.si/releases/version.json" 2>/dev/null || true)" && [[ -n "$MANIFEST_JSON" ]]; then
            PARSED="$(printf '%s' "$MANIFEST_JSON" | python3 -c '
import json, sys
try:
    raw = sys.stdin.buffer.read().lstrip(b"\xef\xbb\xbf").decode("utf-8")
    d = json.loads(raw)
    url_key, hash_key = sys.argv[1], sys.argv[2]
    ver = str(d.get("version", "")).lstrip("vV")
    url = str(d.get(url_key, "")).strip()
    dig = str(d.get(hash_key, "")).strip().lower()
    if dig.startswith("sha256:"):
        dig = dig[7:]
    if ver and url and len(dig) == 64:
        print(f"{ver}\n{url}\n{dig}")
except Exception:
    pass
' "$MANIFEST_URL_KEY" "$MANIFEST_HASH_KEY" 2>/dev/null || true)"
            if [[ -n "$PARSED" ]]; then
                RESOLVED_VERSION="$(printf '%s\n' "$PARSED" | sed -n '1p')"
                DOWNLOAD_URL="$(printf '%s\n' "$PARSED" | sed -n '2p')"
                EXPECTED_HASH="$(printf '%s\n' "$PARSED" | sed -n '3p')"
                METADATA_SOURCE="unjess.si manifest"
            fi
        fi
    fi
fi

# 3. Fallback: pinned release & verified SHA-256 embedded in this script
if [[ -z "$EXPECTED_HASH" ]] || ! is_sha256 "$EXPECTED_HASH"; then
    RESOLVED_VERSION="$FALLBACK_VERSION"
    DOWNLOAD_URL="https://github.com/${REPO}/releases/download/v${FALLBACK_VERSION}/${BIN_NAME}"
    EXPECTED_HASH="$(printf '%s' "$FALLBACK_HASH" | tr '[:upper:]' '[:lower:]')"
    METADATA_SOURCE="pinned fallback"
fi

if ! is_sha256 "$EXPECTED_HASH"; then
    echo -e "${RED}Security error: missing or invalid expected SHA-256 digest.${NC}"
    exit 1
fi

echo -e "${CYAN}==================================================${NC}"
echo -e "  UNJESS CLI -- Universal Agentic Coding Harness v${RESOLVED_VERSION}"
echo -e "${CYAN}==================================================${NC}"
echo ""

TARGET_DIR="$HOME/.unjess/bin"
TARGET_EXE="$TARGET_DIR/unjess"
ALIAS_EXE="$TARGET_DIR/njss"
TEMP_FILE="$(mktemp -t unjess-cli.XXXXXX)"
trap 'rm -f "$TEMP_FILE"' EXIT

echo -e "${GRAY}Downloading ${BIN_NAME} (${ARCH}, digest source: ${METADATA_SOURCE})...${NC}"
download_file "$DOWNLOAD_URL" "$TEMP_FILE"

echo -e "${GRAY}Verifying SHA-256 integrity...${NC}"
if ! ACTUAL_HASH="$(compute_sha256 "$TEMP_FILE")"; then
    echo -e "${RED}Security error: no SHA-256 tool found (install sha256sum, shasum, openssl, or python3).${NC}"
    exit 1
fi

if [[ "$ACTUAL_HASH" != "$EXPECTED_HASH" ]]; then
    echo -e "${RED}Security verification failed! Hash mismatch.${NC}"
    echo -e "${RED}  Expected: ${EXPECTED_HASH}${NC}"
    echo -e "${RED}  Actual  : ${ACTUAL_HASH}${NC}"
    exit 1
fi

echo -e "${GREEN}SHA-256 verified successfully.${NC}"

mkdir -p "$TARGET_DIR"
mv "$TEMP_FILE" "$TARGET_EXE"
chmod +x "$TARGET_EXE"

# Create symlink/alias njss
ln -sf "$TARGET_EXE" "$ALIAS_EXE"

# Check PATH in profile files
PATH_LINE='export PATH="$HOME/.unjess/bin:$PATH"'

for RC_FILE in "$HOME/.bashrc" "$HOME/.zshrc" "$HOME/.profile"; do
    if [[ -f "$RC_FILE" ]]; then
        if ! grep -qs '/.unjess/bin' "$RC_FILE"; then
            echo "" >> "$RC_FILE"
            echo "# Unjess CLI" >> "$RC_FILE"
            echo "$PATH_LINE" >> "$RC_FILE"
        fi
    fi
done

echo ""
echo -e "${GREEN}[OK] Unjess CLI v${RESOLVED_VERSION} installed successfully!${NC}"
echo -e "  Location : ${GRAY}$TARGET_EXE${NC}"
echo -e "  Commands : ${CYAN}'unjess'${NC} or ${CYAN}'njss'${NC}"
echo ""

if [[ ":$PATH:" != *":$TARGET_DIR:"* ]]; then
    echo -e "${GRAY}Note: Run 'source ~/.bashrc' or restart your terminal to reload PATH.${NC}"
    echo -e "Or run now directly: ${CYAN}~/.unjess/bin/unjess${NC}"
else
    echo -e "Run ${CYAN}'unjess'${NC} to launch the agentic coding environment."
fi
