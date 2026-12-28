#!/bin/sh
# /etc/gl-switch.d/pangeavpn.sh: the side switch of a GL.iNet router turns PangeaVPN on and off.
#
#   uci set switch-button.@main[0].func=pangeavpn
#   uci set switch-button.@main[0].pangea_on=off    # the firmware's name for the position that means on
#
# The firmware runs this at each move and once at boot. It goes by where the switch is now, not by what
# it was called with: of several quick moves only the last one counts.
. /lib/functions/gl_util.sh

log() { logger -t pangea-switch "$*"; }

wants_vpn() {
	local on
	on=$(uci -q get switch-button.@main[0].pangea_on)
	[ "${SWITCH_STATE:-$(get_switch_button_status)}" = "${on:-on}" ]
}

is_on() { pangea-router status 2>/dev/null | grep -q '^Stay on: *yes'; }

# At boot the switch is looked at before the service listens.
i=0
while [ ! -S /var/run/pangea-router.sock ] && [ $i -lt 60 ]; do sleep 1; i=$((i+1)); done

if wants_vpn; then
	is_on && exit 0
	log "on"
	pangea-router connect 2>&1 | logger -t pangea-switch
	# Moved back while connecting: that call found nothing to take down yet.
	wants_vpn || pangea-router disconnect 2>&1 | logger -t pangea-switch
else
	is_on || exit 0
	log "off"
	pangea-router disconnect 2>&1 | logger -t pangea-switch
fi
