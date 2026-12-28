#!/usr/bin/env bash
# Builds PangeaVPN from this checkout and installs it: the GTK 4 app
# (apps/desktop-linux) in /opt/PangeaVPN, the daemon as a systemd service,
# and the desktop entry.
#
# The app is installed as a plain binary in the layout the .deb uses
# (scripts/package-linux.mjs): /opt/PangeaVPN/pangeavpn with its tray icons
# in resources/build beside it. Not as a package, because the .deb needs
# dpkg and this script also serves dnf and pacman systems, and not as an
# AppImage, which would add a download and a FUSE dependency for nothing.
# An Electron AppImage that an earlier version of this script put in the
# same directory is removed, and the entries that started it are repointed.
set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
NC='\033[0m'

info()  { printf "${GREEN}[+]${NC} %s\n" "$*"; }
warn()  { printf "${YELLOW}[!]${NC} %s\n" "$*"; }
fail()  { printf "${RED}[x]${NC} %s\n" "$*"; exit 1; }

REPO_ROOT="$(cd "$(dirname "$0")/.." && pwd)"

# The account PangeaVPN is being installed for. The privileged steps below
# call sudo themselves, so this works whether run directly or under sudo.
RUNTIME_USER="${SUDO_USER:-$(id -un)}"
if [ "$RUNTIME_USER" = "root" ]; then
  RUNTIME_USER=""
fi

# Builds must never run as root: they would leave root-owned daemon/bin/,
# dist/, and .cache/ behind, breaking later unprivileged builds with EACCES.
if [ "$(id -u)" -eq 0 ] && [ -n "$RUNTIME_USER" ]; then
  # -H so Go's and Node's caches and config resolve under the user's home, not /root's.
  run_as_user() { sudo -u "$RUNTIME_USER" -H --preserve-env=PATH -- "$@"; }
else
  run_as_user() { "$@"; }
fi

# Whether the *invoking session* already carries the group, recorded before
# anything below can change it (a session keeps the group list it started with).
SESSION_HAS_GROUP=0
if [ "$(id -u)" -ne 0 ] && id -nG 2>/dev/null | tr ' ' '\n' | grep -qx pangeavpn; then
  SESSION_HAS_GROUP=1
fi

INSTALL_DIR="/opt/PangeaVPN"
APP_BIN="$INSTALL_DIR/pangeavpn"
# The Electron build an earlier version of this script installed.
OLD_APPIMAGE="$INSTALL_DIR/PangeaVPN.AppImage"
DAEMON_BIN="/usr/local/bin/pangea-daemon"
DESKTOP_FILE="/usr/share/applications/pangeavpn.desktop"
ICON_DIR="/usr/share/icons/hicolor/256x256/apps"
SERVICE_FILE="/etc/systemd/system/pangea-daemon.service"
BOOT_LOCK_SERVICE_FILE="/etc/systemd/system/pangea-killswitch-boot.service"

# --- Detect package manager ---
if command -v apt-get &>/dev/null; then
  PM=apt
elif command -v dnf &>/dev/null; then
  PM=dnf
elif command -v pacman &>/dev/null; then
  PM=pacman
else
  PM=unknown
fi

install_pkg() {
  case "$PM" in
    apt)    sudo apt-get install -y "$@" ;;
    dnf)    sudo dnf install -y "$@" ;;
    pacman) sudo pacman -S --needed --noconfirm "$@" ;;
    *)      fail "Unknown package manager. Install manually: $*" ;;
  esac
}

# --- Check GTK and libadwaita ---
# The app's bindings (gotk4) are generated from GTK 4.22 and libadwaita 1.9
# and call their functions unconditionally, so older libraries fail in the
# middle of a long cgo build, or at load time. Checked with pkg-config, which
# knows the versions once the development packages are installed.
GTK_MIN="4.22"
ADW_MIN="1.9"
TOOLKIT_NEEDS="PangeaVPN needs GTK >= $GTK_MIN and libadwaita >= $ADW_MIN (Ubuntu 26.04, Fedora 44, or a distribution as new)."

# check_toolkit early: stop if a library that is already installed is too old.
# check_toolkit:       also stop if anything the build needs is missing.
check_toolkit() {
  local mode="${1:-}" gtk="" adw="" mod
  if ! command -v pkg-config &>/dev/null; then
    [ "$mode" = "early" ] && return 0
    fail "pkg-config not found. Install it with the GTK 4 and libadwaita development packages. $TOOLKIT_NEEDS"
  fi
  gtk="$(pkg-config --modversion gtk4 2>/dev/null || true)"
  adw="$(pkg-config --modversion libadwaita-1 2>/dev/null || true)"
  if [ -n "$gtk" ] && ! pkg-config --atleast-version="$GTK_MIN" gtk4; then
    fail "$TOOLKIT_NEEDS This system has GTK $gtk."
  fi
  if [ -n "$adw" ] && ! pkg-config --atleast-version="$ADW_MIN" libadwaita-1; then
    fail "$TOOLKIT_NEEDS This system has libadwaita $adw."
  fi
  [ "$mode" = "early" ] && return 0
  if [ -z "$gtk" ] || [ -z "$adw" ]; then
    fail "The GTK 4 and libadwaita development files were not found by pkg-config (gtk4, libadwaita-1). $TOOLKIT_NEEDS"
  fi
  for mod in gtk4-x11 x11 gobject-introspection-1.0; do
    if ! pkg-config --exists "$mod"; then
      fail "pkg-config cannot find $mod, which the app's build needs. Install its development package."
    fi
  done
  info "Found GTK $gtk and libadwaita $adw"
}

check_toolkit early

# --- Check Node.js ---
# Node only runs the daemon's build script; no npm packages are installed.
info "Checking Node.js..."
if command -v node &>/dev/null; then
  info "Found Node.js $(node -v)"
else
  fail "Node.js not found. Install Node.js 18+ from https://nodejs.org or your package manager."
fi

# --- Check Go ---
info "Checking Go..."
GO_WANTED="$(awk '$1 == "go" { print $2; exit }' "$REPO_ROOT/apps/desktop-linux/go.mod")"
if command -v go &>/dev/null; then
  info "Found $(go version | awk '{print $3}')"
elif [ -x /usr/local/go/bin/go ]; then
  export PATH="$PATH:/usr/local/go/bin"
  info "Found Go at /usr/local/go/bin/go"
else
  fail "Go not found. Install Go $GO_WANTED or later from https://go.dev/dl/"
fi

# --- Install system dependencies ---
# What the daemon uses at run time (ip, wg), then what the app is built with:
# a C compiler, pkg-config, and the GTK 4, libadwaita and GObject
# introspection development files, which bring the run-time libraries.
info "Installing system dependencies..."
case "$PM" in
  apt)    install_pkg iproute2 wireguard-tools gcc libc6-dev pkg-config libgtk-4-dev libadwaita-1-dev libgirepository1.0-dev ;;
  dnf)    install_pkg iproute wireguard-tools gcc pkgconf-pkg-config gtk4-devel libadwaita-devel gobject-introspection-devel libX11-devel ;;
  pacman) install_pkg iproute2 wireguard-tools gcc pkgconf gtk4 libadwaita gobject-introspection libx11 ;;
  *)      warn "Unknown package manager — make sure iproute2, wireguard-tools, a C compiler, pkg-config, and the GTK 4, libadwaita and GObject introspection development files are installed." ;;
esac

check_toolkit

# --- Build ---
cd "$REPO_ROOT"

# Earlier versions built as root, leaving root-owned trees that would make
# the now-unprivileged build below fail on EACCES. Hand the checkout back first.
if [ -n "$RUNTIME_USER" ] && [ -n "$(find "$REPO_ROOT" -user root -print -quit 2>/dev/null)" ]; then
  info "Repairing root-owned files left in the checkout by an earlier install..."
  sudo chown -R "$RUNTIME_USER:" "$REPO_ROOT"
fi

# The release version, stamped into the app as its own.
VERSION="$(node -p "require('./apps/desktop/package.json').version")"
if [ -z "$VERSION" ] || [ "$VERSION" = "undefined" ]; then
  fail "Could not read the version from apps/desktop/package.json."
fi

info "Building the daemon..."
run_as_user node scripts/build-daemon.mjs

# The same build as .github/workflows/build-desktop-linux-native.yml, with the
# module and build caches the daemon's build script keeps in .cache/.
info "Building PangeaVPN $VERSION (the GTK bindings take several minutes to compile the first time)..."
APP_SRC="$REPO_ROOT/dist/linux/pangeavpn"
run_as_user mkdir -p "$REPO_ROOT/dist/linux" "$REPO_ROOT/.cache/go-mod" "$REPO_ROOT/.cache/go-build"
(
  cd "$REPO_ROOT/apps/desktop-linux"
  run_as_user env GOMODCACHE="$REPO_ROOT/.cache/go-mod" GOCACHE="$REPO_ROOT/.cache/go-build" \
    go build -trimpath -buildvcs=false -ldflags "-X main.version=$VERSION" -o "$APP_SRC" .
)
if [ ! -x "$APP_SRC" ]; then
  fail "App binary not found at $APP_SRC — build may have failed."
fi

# --- Install app ---
info "Installing PangeaVPN to $INSTALL_DIR..."
sudo mkdir -p "$INSTALL_DIR/resources/build"

if command -v dpkg-query &>/dev/null && dpkg-query -W -f='${Status}' pangeavpn 2>/dev/null | grep -q "install ok installed"; then
  warn "The pangeavpn package is installed too. This replaces its app binary in $INSTALL_DIR with the one built here; a later upgrade of the package puts its own back."
fi

# --- Quit a running app so we can safely replace the binary ---
# Either the app this script installs or the Electron AppImage it used to,
# which ran from a squashfs mount under /tmp.
APP_MATCH="$APP_BIN|$OLD_APPIMAGE|mount_.*/pangeavpn"
if pgrep -f "$APP_MATCH" >/dev/null 2>&1; then
  warn "PangeaVPN is currently running — closing it to install the update. If you're connected, the VPN will disconnect."
  pkill -TERM -f "$APP_MATCH" 2>/dev/null || true
  sleep 2
  pkill -KILL -f "$APP_MATCH" 2>/dev/null || true
fi

# Install atomically: write alongside the target, then rename into place —
# rename(2) succeeds even if a process reopens the old inode right after pkill.
APP_BIN_TMP="$INSTALL_DIR/.pangeavpn.new"
sudo install -m 755 "$APP_SRC" "$APP_BIN_TMP"
sudo mv -f "$APP_BIN_TMP" "$APP_BIN"

# The tray and notification icons, where the app looks for them: resources/build
# beside its executable (RESOURCE_ICONS in scripts/package-linux.mjs).
for icon in PangeaVPN_linux.png PangeaVPN_connected_linux.png PangeaVPN.png PangeaVPN_connected.png; do
  sudo install -m 644 "$REPO_ROOT/apps/desktop/build/$icon" "$INSTALL_DIR/resources/build/$icon"
done

# --- Replace an Electron install made by an earlier version of this script ---
if [ -e "$OLD_APPIMAGE" ] || [ -e "$INSTALL_DIR/.PangeaVPN.AppImage.new" ]; then
  info "Removing the Electron AppImage this replaces..."
  sudo rm -f "$OLD_APPIMAGE" "$INSTALL_DIR/.PangeaVPN.AppImage.new"
fi

# "Launch at login" is an XDG autostart entry the app writes with its own
# path, which for the AppImage was the file just removed. The app rewrites
# the entry each time it starts (mainproc's applyLoginItem), but a login
# would not start it until then, so the installing user's entry is repointed
# here. It is edited as that user, so it stays theirs.
if [ -n "$RUNTIME_USER" ]; then
  # shellcheck disable=SC2016
  run_as_user sh -c '
    entry="${XDG_CONFIG_HOME:-$HOME/.config}/autostart/pangeavpn.desktop"
    if [ -f "$entry" ] && grep -q "^Exec=\"\{0,1\}$1" "$entry"; then
      sed -i "s|^Exec=\"\{0,1\}$1\"\{0,1\}|Exec=$2|" "$entry"
      echo "    repointed $entry"
    fi
  ' sh "$OLD_APPIMAGE" "$APP_BIN" || warn "Could not update the launch-at-login entry; turn the setting off and on in PangeaVPN to rewrite it."
fi

# --- Install daemon ---
info "Installing daemon..."

# Stop existing service before replacing the binary
if systemctl is-active --quiet pangea-daemon 2>/dev/null; then
  info "Stopping existing daemon..."
  sudo systemctl stop pangea-daemon
fi

# The root daemon writes its token file group-readable by "pangeavpn" so the
# desktop app (running as the ordinary user) can read it without world access.
if ! getent group pangeavpn &>/dev/null; then
  info "Creating pangeavpn group..."
  sudo groupadd --system pangeavpn
fi

# Tracks whether this run is what granted the group. If they already had it,
# their session already carries it and no re-login is needed.
GROUP_ADDED_NOW=0
if [ -n "$RUNTIME_USER" ]; then
  if id -nG "$RUNTIME_USER" 2>/dev/null | tr ' ' '\n' | grep -qx pangeavpn; then
    info "$RUNTIME_USER is already in the pangeavpn group."
  else
    info "Adding $RUNTIME_USER to the pangeavpn group..."
    sudo usermod -aG pangeavpn "$RUNTIME_USER"
    GROUP_ADDED_NOW=1
  fi
else
  warn "Could not detect the installing user — add them to the pangeavpn group manually, e.g.: sudo usermod -aG pangeavpn <your-username>, then log out and back in."
fi

DAEMON_SRC="$REPO_ROOT/daemon/bin/daemon"
if [ ! -f "$DAEMON_SRC" ]; then
  fail "Daemon binary not found at $DAEMON_SRC — build may have failed."
fi
sudo mkdir -p /etc/pangeavpn
DAEMON_BIN_TMP="$(dirname "$DAEMON_BIN")/.$(basename "$DAEMON_BIN").new"
sudo install -m 755 "$DAEMON_SRC" "$DAEMON_BIN_TMP"
sudo mv -f "$DAEMON_BIN_TMP" "$DAEMON_BIN"

# --- Install systemd services ---
info "Setting up systemd services..."
# A lock the last session left must be back before any interface is configured;
# the daemon itself starts too late for that, so a oneshot re-applies it first.
# After any firewall service: those may start by emptying the kernel's rules.
sudo tee "$BOOT_LOCK_SERVICE_FILE" > /dev/null <<EOF
[Unit]
Description=PangeaVPN kill switch (boot re-arm)
DefaultDependencies=no
After=local-fs.target nftables.service netfilter-persistent.service iptables.service ip6tables.service ufw.service firewalld.service
Wants=network-pre.target
Before=network-pre.target shutdown.target
Conflicts=shutdown.target

[Service]
Type=oneshot
ExecStart=$DAEMON_BIN --arm-boot-lock
Environment=HOME=/root
Environment=PANGEA_APP_SUPPORT_DIR=/etc/pangeavpn

[Install]
WantedBy=multi-user.target
EOF

sudo tee "$SERVICE_FILE" > /dev/null <<EOF
[Unit]
Description=PangeaVPN Daemon
After=network-online.target pangea-killswitch-boot.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=$DAEMON_BIN
Environment=HOME=/root
Environment=PANGEA_APP_SUPPORT_DIR=/etc/pangeavpn
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable pangea-killswitch-boot
sudo systemctl enable pangea-daemon
sudo systemctl restart pangea-daemon
info "Daemon service installed and started."

# --- Install icon + desktop entry ---
info "Installing desktop entry..."
ICON_SRC="$REPO_ROOT/apps/desktop/build/PangeaVPN_linux.png"
sudo mkdir -p "$ICON_DIR"
if [ -f "$ICON_SRC" ]; then
  sudo cp "$ICON_SRC" "$ICON_DIR/pangeavpn.png"
fi

# The entry the .deb installs (desktopEntry in scripts/package-linux.mjs).
# StartupWMClass is the GTK app's WM_CLASS, its program name.
sudo tee "$DESKTOP_FILE" > /dev/null <<EOF
[Desktop Entry]
Name=PangeaVPN
Exec=$APP_BIN %U
Terminal=false
Type=Application
Icon=pangeavpn
StartupWMClass=pangeavpn
Comment=Secure VPN client
Categories=Network;
EOF

sudo chmod 644 "$DESKTOP_FILE"

info "PangeaVPN installed successfully!"
info "Launch from your application menu or run: $APP_BIN"
if [ "$GROUP_ADDED_NOW" -eq 1 ] || { [ "$(id -u)" -ne 0 ] && [ "$SESSION_HAS_GROUP" -eq 0 ]; }; then
  echo
  warn "=============================================================="
  warn " ONE MORE STEP: log out and back in (or reboot) before"
  warn " launching PangeaVPN."
  warn ""
  warn " $RUNTIME_USER is in the 'pangeavpn' group, but this login"
  warn " session still carries the group list it was created with,"
  warn " so the app cannot read the daemon's token yet."
  warn "=============================================================="
fi
