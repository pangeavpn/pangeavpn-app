# Shared by linux-parity.sh and windows-parity.sh (sourced).

# map_for <name>: the scripts/parity/maps file pairing the native names
# with renderer selectors, by the preview's name.
map_for() {
  case "$1" in
    menu*) echo menu ;;
    settings-transport*) echo settings-transport ;;
    settings-provisioning*) echo settings-provisioning ;;
    settings-split*) echo settings-split ;;
    settings*) echo settings-main ;;
    picker-multihop*) echo picker-multihop ;;
    picker*) echo picker ;;
    multihop*) echo multihop ;;
    update*) echo update ;;
    devices*) echo devices ;;
    diagnostics-result*) echo diagnostics-result ;;
    diagnostics*) echo diagnostics ;;
    recovery*) echo recovery ;;
    device-limit*) echo device-limit ;;
    expired*) echo expired ;;
    logs*) echo logs ;;
    browser-signin*|signin-browser*) echo browser-signin ;;
    toast*) echo toast ;;
    inspect*) echo inspect ;;
    tailscale-dns*) echo tailscale-dns ;;
    loading*) echo loading ;;
    signin*|login*) echo login ;;
    *) echo main ;;
  esac
}
