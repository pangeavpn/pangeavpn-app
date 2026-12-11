#!/usr/bin/env bash
# Builds the Arch package from a release .deb, the way a user of the AUR
# builds it: makepkg, as an ordinary user, over the PKGBUILD and install
# script that scripts/package-linux.mjs --pkgbuild wrote.
#
#   arch-package.sh <dir with PKGBUILD and pangeavpn.install> <amd64 .deb> <out dir>
#
# Needs docker. Leaves pangeavpn-bin-<version>-1-x86_64.pkg.tar.zst in <out dir>.
set -euo pipefail

aur="$(realpath "$1")"
deb="$(realpath "$2")"
mkdir -p "$3"
out="$(realpath "$3")"

docker run --rm -v "$aur":/aur:ro -v "$(dirname "$deb")":/debs:ro -v "$out":/out \
  -e DEB="$(basename "$deb")" archlinux:latest bash -euc '
    pacman -Syu --noconfirm --needed base-devel > /dev/null
    useradd -m builder
    install -d -o builder /build
    cp /aur/PKGBUILD /aur/pangeavpn.install "/debs/$DEB" /build/
    chown -R builder /build
    cd /build
    # The .deb beside the PKGBUILD is the source it names; its hash is checked.
    sudo -u builder makepkg -f --nodeps
    pacman -Qip ./*.pkg.tar.zst
    pacman -Qlp ./*.pkg.tar.zst
    cp ./*.pkg.tar.zst /out/
  '
ls -la "$out"
