#!/usr/bin/env bash
# SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
# SPDX-License-Identifier: AGPL-3.0-only
# 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

# Linux user-level systemd installer / in-place upgrade / uninstall (no root or sudo required).
# Downloads the matching architecture archive from GitHub Releases and enforces checksums.txt
# (SHA-256), keeps LICENSE / NOTICE, and creates auths/, data/, data/qoder-umid/sdk plus the
# .config symlink.
set -euo pipefail

HOME="${HOME:?HOME is not set; cannot determine the per-user install directory}"
REPO="${WB2A_REPO:-phonglanvq01/workbuddy2api-panel}"
VERSION="latest"
INSTALL_DIR="${WB2A_INSTALL_DIR:-${XDG_DATA_HOME:-${HOME}/.local/share}/workbuddy2api}"
USER_UNIT_DIR="${XDG_CONFIG_HOME:-${HOME}/.config}/systemd/user"
SERVICE_NAME="workbuddy2api"
LISTEN_ADDR=""
PROXY_URL=""
NO_SYSTEMD=0
UNINSTALL=0
PURGE=0
DRY_RUN=0

TMPDIR_WORK=""
cleanup() {
  if [[ -n "$TMPDIR_WORK" && -d "$TMPDIR_WORK" ]]; then
    rm -rf "$TMPDIR_WORK"
  fi
}
trap cleanup EXIT

usage() {
  cat <<'EOF'
WorkBuddy2API Panel — Linux one-shot installer

Usage:
  bash scripts/install-linux.sh [options]

Installs as a user-level systemd service (systemctl --user); sudo is not needed.
The unit is written to ${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/<service>.service
and the default install directory is ${XDG_DATA_HOME:-$HOME/.local/share}/workbuddy2api.

Options:
  --version <ver>     Release to install (default: latest; accepts 1.14.0, v1.14.0, 1.14.0-rc.1)
  --dir <path>        Install directory (default ~/.local/share/workbuddy2api, must be absolute)
  --service <name>    User-level systemd service name (default workbuddy2api)
  --listen <addr>     Listen address, written as WB2A_LISTEN (e.g. 127.0.0.1:7863)
  --proxy <url>       Proxy for downloads and outbound traffic (e.g. http://127.0.0.1:7890,
                      socks5h://127.0.0.1:1080)
  --no-systemd        Only download, verify and unpack; do not write a unit or start the service
  --uninstall         Remove the service and binary (auths/ and data/ are kept by default)
  --purge             Use with --uninstall to also delete auths/ and data/ in the install dir
  --dry-run           Print the install/uninstall plan and the unit file; no network, no changes
  -h, --help          Show this help
EOF
}

die() {
  echo "Error: $*" >&2
  exit 1
}

require_value() {
  local opt="$1"
  local val="${2:-}"
  if [[ -z "$val" || "$val" == -* ]]; then
    die "option ${opt} requires a value"
  fi
}

reject_unsafe_chars() {
  local name="$1"
  local val="$2"
  if [[ "$val" =~ [[:space:][:cntrl:]] ]]; then
    die "option ${name} must not contain whitespace or control characters"
  fi
}

parse_args() {
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --version)
        require_value "$1" "${2:-}"
        VERSION="$2"
        shift 2
        ;;
      --version=*)
        VERSION="${1#*=}"
        require_value "--version" "$VERSION"
        shift
        ;;
      --dir)
        require_value "$1" "${2:-}"
        INSTALL_DIR="$2"
        shift 2
        ;;
      --dir=*)
        INSTALL_DIR="${1#*=}"
        require_value "--dir" "$INSTALL_DIR"
        shift
        ;;
      --service)
        require_value "$1" "${2:-}"
        SERVICE_NAME="$2"
        shift 2
        ;;
      --service=*)
        SERVICE_NAME="${1#*=}"
        require_value "--service" "$SERVICE_NAME"
        shift
        ;;
      --listen)
        require_value "$1" "${2:-}"
        LISTEN_ADDR="$2"
        shift 2
        ;;
      --listen=*)
        LISTEN_ADDR="${1#*=}"
        require_value "--listen" "$LISTEN_ADDR"
        shift
        ;;
      --proxy)
        require_value "$1" "${2:-}"
        PROXY_URL="$2"
        shift 2
        ;;
      --proxy=*)
        PROXY_URL="${1#*=}"
        require_value "--proxy" "$PROXY_URL"
        shift
        ;;
      --no-systemd)
        NO_SYSTEMD=1
        shift
        ;;
      --uninstall)
        UNINSTALL=1
        shift
        ;;
      --purge)
        PURGE=1
        shift
        ;;
      --dry-run)
        DRY_RUN=1
        shift
        ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        die "unknown option: $1 (run --help for usage)"
        ;;
    esac
  done
}

validate_args() {
  if [[ "$PURGE" -eq 1 && "$UNINSTALL" -ne 1 ]]; then
    die "--purge must be used together with --uninstall"
  fi

  reject_unsafe_chars "--version" "$VERSION"
  if [[ "$VERSION" != "latest" && ! "$VERSION" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
    die "invalid --version: $VERSION (expected latest or a semantic version such as 1.14.0)"
  fi

  reject_unsafe_chars "--dir" "$INSTALL_DIR"
  if [[ "$INSTALL_DIR" != /* ]]; then
    die "--dir must be an absolute path: $INSTALL_DIR"
  fi
  while [[ "$INSTALL_DIR" == *//* ]]; do
    INSTALL_DIR="${INSTALL_DIR//\/\//\/}"
  done
  while [[ "$INSTALL_DIR" == */ ]]; do
    INSTALL_DIR="${INSTALL_DIR%/}"
  done
  if [[ -z "$INSTALL_DIR" ]]; then
    die "--dir cannot be the root directory /"
  fi
  if [[ "/${INSTALL_DIR}/" == */../* || "/${INSTALL_DIR}/" == */./* ]]; then
    die "--dir must not contain . or .. path segments: $INSTALL_DIR"
  fi

  reject_unsafe_chars "--service" "$SERVICE_NAME"
  SERVICE_NAME="${SERVICE_NAME%.service}"
  if [[ -z "$SERVICE_NAME" || ! "$SERVICE_NAME" =~ ^[A-Za-z0-9._@-]+$ ]]; then
    die "invalid --service name: $SERVICE_NAME"
  fi

  if [[ -n "$LISTEN_ADDR" ]]; then
    reject_unsafe_chars "--listen" "$LISTEN_ADDR"
  fi
  if [[ -n "$PROXY_URL" ]]; then
    reject_unsafe_chars "--proxy" "$PROXY_URL"
  fi
}

detect_arch() {
  local raw="${WB2A_ARCH:-$(uname -m)}"
  case "$raw" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) die "unsupported Linux architecture: ${raw} (prebuilt packages are provided for linux/amd64 and linux/arm64)" ;;
  esac
}

resolve_release() {
  if [[ "$VERSION" == "latest" ]]; then
    RELEASE_TAG="latest"
    ARCHIVE_NAME="wb2api-panel-linux-${ARCH}.tar.gz"
  else
    local clean="${VERSION#v}"
    RELEASE_TAG="v${clean}"
    ARCHIVE_NAME="wb2api-panel-v${clean}-linux-${ARCH}.tar.gz"
  fi
  BASE_URL="https://github.com/${REPO}/releases/download/${RELEASE_TAG}"
  ARCHIVE_URL="${BASE_URL}/${ARCHIVE_NAME}"
  CHECKSUMS_URL="${BASE_URL}/checksums.txt"
}

escape_systemd() {
  local val="$1"
  printf '%s' "${val//%/%%}"
}

render_service() {
  local dir_sd listen_sd proxy_sd
  dir_sd="$(escape_systemd "$INSTALL_DIR")"
  listen_sd="$(escape_systemd "$LISTEN_ADDR")"
  proxy_sd="$(escape_systemd "$PROXY_URL")"
  cat <<'UNITEOF'
# SPDX-FileCopyrightText: 2026 yreidev 与贡献者（见 NOTICE）
# SPDX-License-Identifier: AGPL-3.0-only
# 复制或改写本文件须保留以上声明，并按 NOTICE 的署名条款注明出处：https://github.com/yreidev/workbuddy2api-panel

[Unit]
Description=WorkBuddy2API Panel gateway (user-level systemd)
Documentation=https://github.com/phonglanvq01/workbuddy2api-panel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
UNITEOF
  printf 'WorkingDirectory=%s\n' "$dir_sd"
  printf 'Environment=HOME=%s\n' "$dir_sd"
  printf 'Environment=TZ=Asia/Shanghai\n'
  if [[ -n "$LISTEN_ADDR" ]]; then
    printf 'Environment=WB2A_LISTEN=%s\n' "$listen_sd"
  fi
  if [[ -n "$PROXY_URL" ]]; then
    printf 'Environment=HTTPS_PROXY=%s\n' "$proxy_sd"
    printf 'Environment=HTTP_PROXY=%s\n' "$proxy_sd"
    printf 'Environment=ALL_PROXY=%s\n' "$proxy_sd"
  fi
  printf 'ExecStart=%s/wb2api -config %s/data/config.json\n' "$dir_sd" "$dir_sd"
  cat <<'UNITEOF'
Restart=on-failure
RestartSec=5s
TimeoutStopSec=30s
KillMode=mixed
LimitNOFILE=65535

NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=default.target
UNITEOF
}

require_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "missing required command: $1"
}

compute_sha256() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$file" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$file" | awk '{print $1}'
  else
    die "neither sha256sum nor shasum is available; cannot verify the archive"
  fi
}

download_to() {
  local url="$1"
  local dest="$2"
  local curl_args=(-fsSL --retry 2 --connect-timeout 20 -o "$dest")
  if [[ -n "$PROXY_URL" ]]; then
    curl_args+=(-x "$PROXY_URL")
  fi
  curl "${curl_args[@]}" "$url"
}

unit_path() {
  printf '%s/%s.service' "$USER_UNIT_DIR" "$SERVICE_NAME"
}

print_dry_run_uninstall() {
  cat <<EOF
[dry-run] planned uninstall:
  Install directory: ${INSTALL_DIR}
  systemd: $([[ "$NO_SYSTEMD" -eq 1 ]] && echo "skipped (--no-systemd)" || echo "stop, disable and remove $(unit_path)")
  Files to remove: wb2api, LICENSE, NOTICE, README.md, config.example.json, internal/providers/**/NOTICE
  Data: $([[ "$PURGE" -eq 1 ]] && echo "purge ${INSTALL_DIR} entirely (including auths/ and data/)" || echo "keep ${INSTALL_DIR}/auths and ${INSTALL_DIR}/data")
EOF
}

do_uninstall() {
  if [[ "$DRY_RUN" -eq 1 ]]; then
    print_dry_run_uninstall
    return
  fi
  if [[ "$NO_SYSTEMD" -eq 0 ]] && command -v systemctl >/dev/null 2>&1; then
    local up
    up="$(unit_path)"
    systemctl --user stop "${SERVICE_NAME}.service" 2>/dev/null || true
    systemctl --user disable "${SERVICE_NAME}.service" 2>/dev/null || true
    if [[ -f "$up" ]]; then
      rm -f "$up"
      systemctl --user daemon-reload 2>/dev/null || true
    fi
  fi

  if [[ "$PURGE" -eq 1 ]]; then
    if [[ -d "$INSTALL_DIR" ]]; then
      rm -rf "$INSTALL_DIR"
    fi
    echo "Purge complete: removed ${INSTALL_DIR} (including auths/ and data/)."
    return
  fi

  rm -f \
    "${INSTALL_DIR}/wb2api" \
    "${INSTALL_DIR}/LICENSE" \
    "${INSTALL_DIR}/NOTICE" \
    "${INSTALL_DIR}/README.md" \
    "${INSTALL_DIR}/config.example.json" \
    "${INSTALL_DIR}/internal/providers/NOTICE" \
    "${INSTALL_DIR}/internal/providers/cosy/NOTICE"
  rmdir "${INSTALL_DIR}/internal/providers/cosy" 2>/dev/null || true
  rmdir "${INSTALL_DIR}/internal/providers" 2>/dev/null || true
  rmdir "${INSTALL_DIR}/internal" 2>/dev/null || true

  echo "Uninstalled the binary and service; kept the data directories:"
  echo "  - ${INSTALL_DIR}/auths"
  echo "  - ${INSTALL_DIR}/data"
  echo "To wipe all data, run again with --purge."
}

print_dry_run_install() {
  cat <<EOF
[dry-run] planned install/upgrade:
  Repository: ${REPO}
  Architecture: linux/${ARCH}
  Release tag: ${RELEASE_TAG}
  Archive: ${ARCHIVE_URL}
  Checksums: ${CHECKSUMS_URL} (SHA-256 enforced)
  Install directory: ${INSTALL_DIR}
  Layout: ${INSTALL_DIR}/auths (0700), ${INSTALL_DIR}/data (0700), ${INSTALL_DIR}/data/qoder-umid/sdk (0700)
  SDK symlink: ${INSTALL_DIR}/.config -> ${INSTALL_DIR}/data/qoder-umid/sdk
  Shipped files: wb2api, LICENSE, NOTICE, README.md, config.example.json, internal/providers/**/NOTICE
  Run as: current user (systemd --user, no sudo)
  systemd: $([[ "$NO_SYSTEMD" -eq 1 ]] && echo "skipped (--no-systemd)" || echo "write $(unit_path) and run systemctl --user enable --now")
  Inspect the admin key (plaintext is never printed): grep api_key ${INSTALL_DIR}/data/config.json
EOF
  if [[ "$NO_SYSTEMD" -eq 0 ]]; then
    echo ""
    echo "--- unit file planned at $(unit_path) ---"
    render_service
  fi
}

do_install() {
  if [[ "$DRY_RUN" -eq 1 ]]; then
    print_dry_run_install
    return
  fi

  require_cmd curl
  require_cmd tar
  if [[ "$NO_SYSTEMD" -eq 0 ]]; then
    require_cmd systemctl
  fi

  TMPDIR_WORK="$(mktemp -d)"
  local archive_file="${TMPDIR_WORK}/${ARCHIVE_NAME}"
  local checksums_file="${TMPDIR_WORK}/checksums.txt"

  echo "Downloading ${ARCHIVE_URL} ..."
  download_to "$ARCHIVE_URL" "$archive_file"
  echo "Downloading checksums ${CHECKSUMS_URL} ..."
  download_to "$CHECKSUMS_URL" "$checksums_file"

  local expected actual
  expected="$(awk -v f="$ARCHIVE_NAME" '$2 == f || $2 == ("*" f) { print tolower($1); exit }' "$checksums_file")"
  if [[ -z "$expected" ]]; then
    die "no SHA-256 entry for ${ARCHIVE_NAME} in checksums.txt; aborting"
  fi
  actual="$(compute_sha256 "$archive_file" | tr 'A-F' 'a-f')"
  if [[ "$actual" != "$expected" ]]; then
    die "SHA-256 mismatch: expected ${expected}, got ${actual}"
  fi
  echo "SHA-256 verified: ${actual}"

  local unpack_dir="${TMPDIR_WORK}/unpack"
  mkdir -p "$unpack_dir"
  tar -xzf "$archive_file" -C "$unpack_dir"
  [[ -f "${unpack_dir}/wb2api" ]] || die "archive does not contain the wb2api binary"
  [[ -f "${unpack_dir}/LICENSE" && -f "${unpack_dir}/NOTICE" ]] || die "archive does not contain LICENSE or NOTICE"

  if [[ "$NO_SYSTEMD" -eq 0 ]]; then
    if systemctl --user is-active --quiet "${SERVICE_NAME}.service" 2>/dev/null; then
      echo "Existing service is running; stopping it for a safe in-place upgrade ..."
      systemctl --user stop "${SERVICE_NAME}.service"
    fi
  fi

  mkdir -p "${INSTALL_DIR}" "${INSTALL_DIR}/auths" "${INSTALL_DIR}/data" "${INSTALL_DIR}/data/qoder-umid/sdk"
  chmod 0755 "${INSTALL_DIR}"
  chmod 0700 "${INSTALL_DIR}/auths" "${INSTALL_DIR}/data" "${INSTALL_DIR}/data/qoder-umid/sdk"

  # The official Qoder UMID SDK reads $HOME/.config/.locale_cfg; keep it as a symlink into
  # data/ so it is backed up and persisted with the rest of the data.
  if [[ -e "${INSTALL_DIR}/.config" && ! -L "${INSTALL_DIR}/.config" ]]; then
    echo "Warning: ${INSTALL_DIR}/.config exists and is not a symlink; leaving it untouched." >&2
  else
    ln -sfn "${INSTALL_DIR}/data/qoder-umid/sdk" "${INSTALL_DIR}/.config"
  fi

  install -m 0755 "${unpack_dir}/wb2api" "${INSTALL_DIR}/wb2api.new"
  mv -f "${INSTALL_DIR}/wb2api.new" "${INSTALL_DIR}/wb2api"

  for f in LICENSE NOTICE README.md config.example.json internal/providers/NOTICE internal/providers/cosy/NOTICE; do
    if [[ -f "${unpack_dir}/${f}" ]]; then
      mkdir -p "$(dirname "${INSTALL_DIR}/${f}")"
      install -m 0644 "${unpack_dir}/${f}" "${INSTALL_DIR}/${f}"
    fi
  done

  if [[ "$NO_SYSTEMD" -eq 0 ]]; then
    local up
    up="$(unit_path)"
    mkdir -p "$(dirname "$up")"
    render_service > "$up"
    chmod 0644 "$up"
    systemctl --user daemon-reload
    if ! systemctl --user enable --now "${SERVICE_NAME}.service"; then
      echo "Error: could not start the service via systemctl --user. Make sure this session has user-level systemd (for example XDG_RUNTIME_DIR=/run/user/$(id -u))." >&2
      exit 1
    fi
  fi

  local listen_hint="${LISTEN_ADDR:-127.0.0.1:7863}"
  if [[ "$listen_hint" == :* ]]; then
    listen_hint="127.0.0.1${listen_hint}"
  fi

  echo ""
  echo "Install complete (version: ${RELEASE_TAG}, architecture: linux/${ARCH}, directory: ${INSTALL_DIR})."
  if [[ "$NO_SYSTEMD" -eq 0 ]]; then
    echo "  Service status: systemctl --user status ${SERVICE_NAME}"
    echo "  Follow logs:    journalctl --user -u ${SERVICE_NAME} -f"
    echo "  Admin key (stored as SHA-256 hash): grep api_key ${INSTALL_DIR}/data/config.json"
    echo "  Keep running while logged out (optional, may need admin approval): loginctl enable-linger $(id -un)"
  else
    echo "  Manual start: HOME=${INSTALL_DIR} ${INSTALL_DIR}/wb2api -config ${INSTALL_DIR}/data/config.json"
    echo "  Admin key after first start (stored as SHA-256 hash): grep api_key ${INSTALL_DIR}/data/config.json"
  fi
  echo "  Admin panel: http://${listen_hint}/panel/"
  echo "  Note: Qoder automatic device initialization needs glibc and libstdc++ on the host (proxychains4 as well when refreshing through a proxy); native ARM64 hardware is not yet verified, so import an official device identity if it is incompatible."
}

main() {
  parse_args "$@"
  validate_args
  if [[ "$UNINSTALL" -eq 1 ]]; then
    do_uninstall
  else
    detect_arch
    resolve_release
    do_install
  fi
}

main "$@"
