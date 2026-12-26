package org.pangeavpn.core

import android.content.Context

private const val PREFS = "connection"
private const val KEY_LAST_SERVER = "lastServerId"

/** The server of the last tunnel that came up, for the starts that name none:
 *  Always-on VPN and the Quick Settings tile. */
class LastServerStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS, Context.MODE_PRIVATE)

    fun get(): String = prefs.getString(KEY_LAST_SERVER, "").orEmpty()

    fun set(serverId: String) {
        prefs.edit().putString(KEY_LAST_SERVER, serverId).apply()
    }
}
