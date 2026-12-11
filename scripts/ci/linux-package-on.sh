#!/usr/bin/env bash
# Installs a Linux package where its users are, and checks that installing
# it is the whole install.
#
#   linux-package-on.sh fedora|opensuse|arch <package file>
#
# The distribution runs in a container with systemd as its init, so the
# package's scripts meet what they meet on a real machine: units to enable,
# a daemon to start, a user who ran the install through sudo. The checks are
# the ones build-desktop-linux-native.yml makes of the .deb on Ubuntu: an
# install the script made is taken over, the service is enabled, running and
# answering, the installer is in the group, the app (built on Ubuntu) starts
# on this distribution's GTK, and after a remove nothing is left running.
#
# Needs docker, on a machine with cgroup v2 (a GitHub runner). What it
# cannot show is SELinux: the container has none.
set -euo pipefail

distro="$1"
package="$(realpath "$2")"
box="pangea-$distro"

case "$distro" in
  fedora)
    image=fedora:44
    prepare='dnf -y install systemd sudo procps-ng xorg-x11-server-Xvfb xorg-x11-xauth'
    install="dnf -y install /pkg/$(basename "$package")"
    reinstall="dnf -y reinstall /pkg/$(basename "$package")"
    remove='dnf -y remove pangeavpn'
    ;;
  opensuse)
    image=opensuse/tumbleweed
    prepare='zypper -n install systemd sudo curl procps xorg-x11-server-Xvfb xvfb-run xauth shadow'
    install="zypper -n install --allow-unsigned-rpm /pkg/$(basename "$package")"
    reinstall="zypper -n install --force --allow-unsigned-rpm /pkg/$(basename "$package")"
    remove='zypper -n remove pangeavpn'
    ;;
  arch)
    image=archlinux:latest
    prepare='pacman -Syu --noconfirm --needed sudo curl procps-ng xorg-server-xvfb xorg-xauth'
    install="pacman -U --noconfirm /pkg/$(basename "$package")"
    reinstall="$install"
    remove='pacman -R --noconfirm pangeavpn-bin'
    ;;
  *) echo "usage: linux-package-on.sh fedora|opensuse|arch <package file>" >&2; exit 2 ;;
esac

echo "::group::$image with systemd"
docker rm -f "$box" "$box-prepare" > /dev/null 2>&1 || true
docker run --name "$box-prepare" "$image" sh -c "$prepare"
docker commit "$box-prepare" "$box-image" > /dev/null
docker rm "$box-prepare" > /dev/null
docker run -d --name "$box" --privileged --cgroupns=host \
  -v /sys/fs/cgroup:/sys/fs/cgroup:rw --tmpfs /run --tmpfs /run/lock --tmpfs /tmp \
  -v "$(dirname "$package")":/pkg:ro "$box-image" /usr/lib/systemd/systemd > /dev/null
trap 'docker rm -f "$box" > /dev/null 2>&1 || true' EXIT
in_box() { docker exec "$box" "$@"; }
for i in $(seq 1 60); do
  state="$(in_box systemctl is-system-running 2>/dev/null || true)"
  case "$state" in running|degraded) break ;; esac
  sleep 1
done
echo "systemd is $state"
in_box sh -c '. /etc/os-release && echo "$PRETTY_NAME"'
in_box useradd -m tester
in_box sh -c 'mkdir -p /etc/sudoers.d && echo "tester ALL=(ALL) NOPASSWD: ALL" > /etc/sudoers.d/tester'
# The person at the machine: tester, through sudo.
as_user() { docker exec -u tester "$box" sudo sh -euxc "$1"; }
echo "::endgroup::"

fail() {
  echo "::error::$distro: $1"
  echo "::group::The daemon's log"
  in_box journalctl -u pangea-daemon -u pangea-killswitch-boot --no-pager -n 80 || true
  echo "::endgroup::"
  exit 1
}

echo "::group::What install-linux.sh would have left"
in_box sh -euc '
  printf "#!/bin/sh\nexec sleep infinity\n" > /usr/local/bin/pangea-daemon
  chmod 755 /usr/local/bin/pangea-daemon
  printf "[Unit]\nDescription=PangeaVPN Daemon\n[Service]\nExecStart=/usr/local/bin/pangea-daemon\n[Install]\nWantedBy=multi-user.target\n" > /etc/systemd/system/pangea-daemon.service
  systemctl daemon-reload
  systemctl enable --now pangea-daemon
  systemctl is-active pangea-daemon
'
echo "::endgroup::"

echo "::group::Install it"
as_user "$install" || fail "the package did not install"
echo "::endgroup::"

answers() {
  in_box sh -c 'for i in $(seq 1 30); do curl -fsS --max-time 3 http://127.0.0.1:8787/ping && exit 0; sleep 1; done; exit 1'
}

echo "::group::What it set up"
in_box sh -euxc '
  test "$(readlink -f /usr/bin/pangeavpn)" = /opt/PangeaVPN/pangeavpn
  test ! -e /etc/systemd/system/pangea-daemon.service
  test ! -e /usr/local/bin/pangea-daemon
  systemctl cat pangea-daemon | grep -x "ExecStart=/opt/PangeaVPN/resources/daemon/daemon"
  systemctl is-enabled pangea-daemon
  systemctl is-enabled pangea-killswitch-boot
  systemctl is-active pangea-daemon
  test "$(readlink -f "/proc/$(systemctl show -p MainPID --value pangea-daemon)/exe")" = /opt/PangeaVPN/resources/daemon/daemon
  id -nG tester | tr " " "\n" | grep -qx pangeavpn
  test -f /usr/share/applications/pangeavpn.desktop
' || fail "the package did not set the service up"
answers || fail "the daemon does not answer"
echo "::endgroup::"

echo "::group::The app, built on Ubuntu, on this distribution's libraries"
in_box sh -c 'ldd /opt/PangeaVPN/pangeavpn' | tee /tmp/pangea-ldd.txt | grep -E "gtk|adwaita|libc\.so" || true
if grep -E "not found" /tmp/pangea-ldd.txt; then fail "the app's libraries do not resolve"; fi
# Starts, draws the sign-in preview and is stopped: 124 is the timeout.
code=0
docker exec -u tester -e GDK_BACKEND=x11 -e GSK_RENDERER=cairo -e GTK_A11Y=none "$box" \
  xvfb-run -a -s "-screen 0 1280x800x24 -dpi 96" timeout -s INT 8 /opt/PangeaVPN/pangeavpn --ui-preview=auth=0 || code=$?
echo "exit $code"
[ "$code" = 124 ] || [ "$code" = 0 ] || fail "the app did not stay up (exit $code)"
echo "::endgroup::"

echo "::group::Installed again over itself, the daemon is back"
as_user "$reinstall" || fail "the package did not install over itself"
in_box systemctl is-active pangea-daemon || fail "the daemon is not running after a reinstall"
answers || fail "the daemon does not answer after a reinstall"
echo "::endgroup::"

echo "::group::Removed, nothing runs"
as_user "$remove" || fail "the package did not remove"
in_box sh -uxc '
  if systemctl is-active pangea-daemon; then exit 1; fi
  if systemctl is-enabled pangea-daemon; then exit 1; fi
  test ! -e /usr/lib/systemd/system/pangea-daemon.service || exit 1
  test ! -e /opt/PangeaVPN/pangeavpn || exit 1
  test ! -e /usr/bin/pangeavpn || exit 1
  if curl -fsS --max-time 3 http://127.0.0.1:8787/ping; then exit 1; fi
  exit 0
' || fail "something of the package is left after the remove"
echo "::endgroup::"
echo "$distro: the package installs, runs and removes"
