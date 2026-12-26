package org.pangeavpn.core

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
import androidx.core.app.NotificationCompat
import androidx.core.app.ServiceCompat
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.pangeavpn.core.model.ConnState
import org.pangeavpn.core.model.TunnelConfig
import org.pangeavpn.core.util.runCatchingCancellable

private const val CHANNEL_ID = "vpn"
private const val NOTIFICATION_ID = 1

private const val BLACKHOLE_ADDRESS_V6 = "fd00::1"
private const val BLACKHOLE_PREFIX_V6 = 128

private const val REBUILD_SETTLE_MS = 1_500L
private const val REBUILD_RETRY_MS = 3_000L
private const val REBUILD_RETRY_MAX_MS = 60_000L
private const val REBUILD_ATTEMPTS = 3
private const val APPLY_SETTLE_MS = 400L

// The interface that holds traffic has no tunnel behind it. Both addresses are
// documentation ones, outside the LAN ranges, so DNS stays inside it.
private const val HOLD_ADDRESS = "192.0.2.2"
private const val HOLD_DNS = "192.0.2.1"

class PangeaVpnService : VpnService() {

    private val scope = CoroutineScope(Dispatchers.Main + SupervisorJob())
    private var activeFd: ParcelFileDescriptor? = null
    private var activeServerId: String? = null
    /** The one job bringing a tunnel up: a connect, a switch or a reconnect. */
    private var connectJob: Job? = null
    private var applyJob: Job? = null
    @Volatile private var foregroundActive = false

    override fun onCreate() {
        super.onCreate()
        TunnelBridge.init(this)
        TunnelBridge.protector = { fd -> protect(fd.toInt()) }
        watchNetwork()

        scope.launch {
            // The notification only names the state, and the status also carries
            // byte counters: re-posting on those would redraw it every poll.
            combine(TunnelBridge.status.map { it.state }, TunnelBridge.holding, ::Pair)
                .distinctUntilChanged()
                .collect { (state, _) ->
                    if (foregroundActive) {
                        notificationManager().notify(NOTIFICATION_ID, buildNotification(state))
                    }
                }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_CONNECT -> {
                val serverId = intent.getStringExtra(EXTRA_SERVER_ID)
                if (serverId.isNullOrEmpty()) return START_NOT_STICKY
                beginForeground()
                startTunnel(serverId)
            }
            ACTION_DISCONNECT -> stopTunnel()
            ACTION_APPLY_SETTINGS -> applyLive()
            SERVICE_INTERFACE, null -> startFromSystem()
        }
        // Sticky while a tunnel is wanted, so a killed service comes back.
        return if (activeServerId != null) START_STICKY else START_NOT_STICKY
    }

    private fun beginForeground() {
        ensureChannel()
        foregroundActive = true
        startForeground(NOTIFICATION_ID, buildNotification(TunnelBridge.status.value.state))
    }

    private fun startTunnel(serverId: String) {
        activeServerId = serverId
        applyJob?.cancel()
        connectJob?.cancel()
        connectJob = scope.launch {
            // An interface already up means the user is relying on it: a failed
            // switch keeps traffic held and retries instead of letting it out.
            val relied = activeFd != null
            val connect = runCatchingCancellable { establish(serverId) }
            if (connect.isSuccess) {
                connected(serverId)
            } else if (relied) {
                reconnect(serverId)
            } else {
                giveUp(connect.exceptionOrNull()?.message ?: "connection failed")
            }
        }
    }

    private suspend fun establish(serverId: String) {
        val config = TunnelBridge.prepare(serverId)
        val pfd = openInterface(config)
        // The new interface is up before the old tunnel lets go of the old one,
        // so there is no moment without one. A no-op when nothing runs.
        withContext(NonCancellable) { TunnelBridge.stopForSwitch() }
        TunnelBridge.start(pfd)
    }

    private fun connected(serverId: String) {
        LastServerStore(this).set(serverId)
        TunnelBridge.setHolding(false)
    }

    private suspend fun giveUp(reason: String) {
        currentCoroutineContext().ensureActive()
        activeServerId = null
        withContext(NonCancellable) { runCatchingCancellable { TunnelBridge.stop() } }
        currentCoroutineContext().ensureActive()
        TunnelBridge.setError(reason)
        closeInterface()
        endForeground()
        stopSelf()
    }

    /** Holds traffic and tries until a tunnel is up; only the user ends it sooner. */
    private suspend fun reconnect(serverId: String) {
        var wait = REBUILD_RETRY_MS
        var attempt = 1
        holdTraffic()
        while (true) {
            withContext(NonCancellable) { runCatchingCancellable { TunnelBridge.stopForSwitch() } }
            if (attempt < REBUILD_ATTEMPTS) TunnelBridge.setConnecting()
            if (runCatchingCancellable { establish(serverId) }.isSuccess) {
                connected(serverId)
                return
            }
            // A failed attempt may have left an interface that takes in this
            // app too, which would cut it off from the hub until the next one.
            holdTraffic()
            if (attempt >= REBUILD_ATTEMPTS) TunnelBridge.setError(getString(R.string.vpn_blocking))
            attempt++
            delay(wait)
            wait = (wait * 2).coerceAtMost(REBUILD_RETRY_MAX_MS)
        }
    }

    /** Android started the service itself: Always-on VPN, or a restart after the
     *  process was killed. Traffic is held first, as the network may not be up. */
    private fun startFromSystem() {
        beginForeground()
        if (activeServerId != null) return
        val serverId = LastServerStore(this).get()
        // No consent means no interface can be built, so there is nothing to try.
        if (serverId.isEmpty() || VpnService.prepare(this) != null) {
            endForeground()
            stopSelf()
            return
        }
        activeServerId = serverId
        connectJob?.cancel()
        connectJob = scope.launch { reconnect(serverId) }
    }

    /** Builds the interface for config; a second call replaces the running one in place. */
    private suspend fun openInterface(config: TunnelConfig): ParcelFileDescriptor {
        val builder = interfaceBuilder(TunnelBridge.getSettings().allowLan)
            .addAddress(config.address, config.prefixLength)
        config.dns.forEach { builder.addDnsServer(it) }
        builder.setMtu(config.mtu)
        return replaceInterface(builder)
    }

    /** Puts up an interface nothing reads, so traffic is dropped rather than sent
     *  around the VPN. This app is left out of it to keep reaching the hub,
     *  whose names the system resolver looks up on an unprotected socket. */
    private suspend fun holdTraffic() {
        runCatchingCancellable {
            val builder = interfaceBuilder(TunnelBridge.getSettings().allowLan)
                .addAddress(HOLD_ADDRESS, 32)
                .addDnsServer(HOLD_DNS)
            builder.addDisallowedApplication(packageName)
            replaceInterface(builder)
        }.onSuccess { TunnelBridge.setHolding(true) }
    }

    private fun interfaceBuilder(allowLan: Boolean): Builder {
        val builder = Builder().setSession("PangeaVPN")
        tunnelRoutes(allowLan).forEach { builder.addRoute(it.address, it.prefixLength) }
        builder.blackholeIpv6(allowLan)
        builder.setBlocking(false)
        // A VPN counts as metered unless it says otherwise, which makes every
        // app treat Wi-Fi as mobile data. False means "as the network beneath".
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) builder.setMetered(false)
        applySplitTunnel(builder)
        return builder
    }

    /** Keeps our own descriptor: Go is only ever given a duplicate, so the
     *  interface stays up after the core lets go of it. */
    private fun replaceInterface(builder: Builder): ParcelFileDescriptor {
        val pfd = builder.establish() ?: error("VPN permission not granted")
        activeFd?.close()
        activeFd = pfd
        return pfd
    }

    private fun closeInterface() {
        activeFd?.close()
        activeFd = null
        TunnelBridge.setHolding(false)
    }

    /** Hands the running tunnel a rebuilt interface; the peer and transport stay up.
     *  Settling first folds a burst of toggles into one apply, and a failure reconnects. */
    private fun applyLive() {
        if (activeServerId == null || connectJob?.isActive == true) return
        applyJob?.cancel()
        applyJob = scope.launch {
            delay(APPLY_SETTLE_MS)
            if (activeServerId == null || connectJob?.isActive == true) return@launch
            val applied = runCatchingCancellable {
                TunnelBridge.swapTun(openInterface(TunnelBridge.liveConfig()))
            }
            if (applied.isFailure) rebuild()
        }
    }

    /** The underlay moved, so the transport's socket is dead even though the
     *  UI still reads connected. Rebuild over the network that replaced it. */
    private fun watchNetwork() {
        scope.launch {
            NetworkMonitor(this@PangeaVpnService).changes().collect {
                if (activeServerId != null) rebuild()
            }
        }
    }

    private fun rebuild() {
        applyJob?.cancel()
        connectJob?.cancel()
        connectJob = scope.launch {
            // Settling first: a handover reports several times before it lands.
            delay(REBUILD_SETTLE_MS)
            reconnect(activeServerId ?: return@launch)
        }
    }

    /** Address and routes go in together or not at all: routes alone send IPv6
     *  around the tunnel, and a device with IPv6 off rejects the address. */
    private fun Builder.blackholeIpv6(allowLan: Boolean) {
        val added = runCatching { addAddress(BLACKHOLE_ADDRESS_V6, BLACKHOLE_PREFIX_V6) }
        if (added.isFailure) return
        tunnelRoutesV6(allowLan).forEach { route -> addRoute(route.address, route.prefixLength) }
    }

    /** A package that has since been uninstalled throws, and would otherwise
     *  block every connect until the user found the stale entry. */
    private fun applySplitTunnel(builder: Builder) {
        val excluded = SplitTunnelStore(this).excluded()
        if (excluded.isEmpty()) return
        val stillInstalled = mutableSetOf<String>()
        for (packageName in excluded) {
            runCatching { builder.addDisallowedApplication(packageName) }
                .onSuccess { stillInstalled.add(packageName) }
        }
        if (stillInstalled.size != excluded.size) {
            SplitTunnelStore(this).setExcluded(stillInstalled)
        }
    }

    /** stopSelf only after the core has released the tunnel: onDestroy cancels
     *  this scope, so stopping first could cancel the stop mid-flight. */
    private fun stopTunnel() {
        activeServerId = null
        applyJob?.cancel()
        connectJob?.cancel()
        scope.launch {
            withContext(NonCancellable) { runCatchingCancellable { TunnelBridge.stop() } }
            // A connect may have arrived while the core was letting go.
            if (activeServerId != null) return@launch
            closeInterface()
            TunnelBridge.setDisconnected()
            endForeground()
            stopSelf()
        }
    }

    private fun endForeground() {
        foregroundActive = false
        ServiceCompat.stopForeground(this, ServiceCompat.STOP_FOREGROUND_REMOVE)
    }

    override fun onRevoke() {
        stopTunnel()
        super.onRevoke()
    }

    override fun onDestroy() {
        TunnelBridge.protector = { true }
        closeInterface()
        scope.cancel()
        super.onDestroy()
    }

    private fun notificationManager() = getSystemService(NotificationManager::class.java)

    private fun ensureChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val name = getString(R.string.notification_channel_name)
            val channel = NotificationChannel(CHANNEL_ID, name, NotificationManager.IMPORTANCE_LOW)
            notificationManager().createNotificationChannel(channel)
        }
    }

    /** Resolved from the package rather than a class literal, so the phone and
     *  TV apps each open their own launcher activity from one service. */
    private fun openAppIntent(): PendingIntent? {
        val launch = packageManager.getLaunchIntentForPackage(packageName) ?: return null
        // Pinned to our own package so the PendingIntent can never resolve
        // anywhere else, whatever the launcher intent came back as.
        launch.setPackage(packageName)
        launch.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        return PendingIntent.getActivity(
            this,
            0,
            launch,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
    }

    private fun buildNotification(state: ConnState): Notification {
        val title = when (state) {
            ConnState.CONNECTED -> getString(R.string.notification_connected)
            ConnState.CONNECTING -> getString(R.string.notification_connecting)
            ConnState.DISCONNECTING -> getString(R.string.notification_disconnecting)
            ConnState.ERROR -> getString(R.string.notification_error)
            ConnState.DISCONNECTED -> getString(R.string.notification_disconnected)
        }
        val disconnectIntent = PendingIntent.getService(
            this,
            0,
            Intent(this, PangeaVpnService::class.java).setAction(ACTION_DISCONNECT),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val blocked = TunnelBridge.holding.value && state != ConnState.CONNECTED
        // The notification shows on the lock screen too; Android 12 and later
        // ask for an unlock before running an action marked this way.
        val disconnect = NotificationCompat.Action.Builder(
            0,
            getString(R.string.notification_disconnect),
            disconnectIntent,
        ).setAuthenticationRequired(true).build()
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setContentTitle(title)
            .setContentText(if (blocked) getString(R.string.vpn_blocking) else null)
            .setSmallIcon(R.drawable.ic_stat_pangea)
            .setContentIntent(openAppIntent())
            .setOngoing(true)
            .setPriority(NotificationCompat.PRIORITY_LOW)
            .addAction(disconnect)
            .build()
    }

    companion object {
        const val ACTION_CONNECT = "org.pangeavpn.core.action.CONNECT"
        const val ACTION_DISCONNECT = "org.pangeavpn.core.action.DISCONNECT"
        const val ACTION_APPLY_SETTINGS = "org.pangeavpn.core.action.APPLY_SETTINGS"
        const val EXTRA_SERVER_ID = "org.pangeavpn.core.extra.SERVER_ID"

        fun connect(context: Context, serverId: String) {
            val intent = Intent(context, PangeaVpnService::class.java)
                .setAction(ACTION_CONNECT)
                .putExtra(EXTRA_SERVER_ID, serverId)
            ContextCompat.startForegroundService(context, intent)
        }

        /** A plain start: the service is already in the foreground whenever a tunnel is up. */
        fun applySettings(context: Context) {
            if (TunnelBridge.status.value.state != ConnState.CONNECTED) return
            val intent = Intent(context, PangeaVpnService::class.java).setAction(ACTION_APPLY_SETTINGS)
            runCatching { context.startService(intent) }
        }

        fun disconnect(context: Context) {
            val intent = Intent(context, PangeaVpnService::class.java).setAction(ACTION_DISCONNECT)
            ContextCompat.startForegroundService(context, intent)
        }
    }
}
