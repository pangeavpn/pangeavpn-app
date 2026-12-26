package org.pangeavpn.core

import android.content.Context
import android.os.ParcelFileDescriptor
import java.util.concurrent.atomic.AtomicBoolean
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import org.pangeavpn.core.model.AppSettings
import org.pangeavpn.core.model.ConnState
import org.pangeavpn.core.model.Device
import org.pangeavpn.core.model.Server
import org.pangeavpn.core.model.Session
import org.pangeavpn.core.model.Subscription
import org.pangeavpn.core.model.TunnelConfig
import org.pangeavpn.core.model.TunnelStatus
import org.pangeavpn.core.util.runCatchingCancellable
import org.pangeavpn.mobile.Mobile
import org.pangeavpn.mobile.SocketProtector
import org.pangeavpn.mobile.StatusSink

private const val POLL_INTERVAL_MS = 2_000L

/** Kotlin-side wrapper over the gomobile `Mobile` API. Single instance for the process. */
object TunnelBridge : StatusSink {
    private val json = Json { ignoreUnknownKeys = true }
    private val initialized = AtomicBoolean(false)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    private val _status = MutableStateFlow(TunnelStatus())
    /** Every state change as the core pushes it. The byte counters in it only
     *  move while [liveStatus] is being collected. */
    val status: StateFlow<TunnelStatus> = _status.asStateFlow()

    private val _holding = MutableStateFlow(false)
    /** True while the service keeps traffic off the network with no tunnel to
     *  carry it, which the user can only end by disconnecting. */
    val holding: StateFlow<Boolean> = _holding.asStateFlow()

    fun setHolding(holding: Boolean) {
        _holding.value = holding
    }

    private val watchers = MutableStateFlow(0)

    /** [status] with moving counters. Collecting it keeps the core polled, so
     *  collect only while the numbers are on show. */
    val liveStatus: Flow<TunnelStatus> = status.counted(watchers)

    /** Set by the running [PangeaVpnService] so control-plane dials bypass the TUN. */
    @Volatile var protector: (Long) -> Boolean = { true }

    private val socketProtector = SocketProtector { fd -> protector(fd) }

    fun init(context: Context) {
        if (!initialized.compareAndSet(false, true)) return
        val app = context.applicationContext
        val store = SecretStorePrefs(app)
        Mobile.init(store, socketProtector, this, ConnectivityNetworkKey(app), app.filesDir.absolutePath)
        startPolling()
    }

    /** "auto" walks the cascade; a transport name pins that one. */
    suspend fun setPreferredTransport(kind: String): Unit = withContext(Dispatchers.IO) {
        Mobile.setPreferredTransport(kind)
    }

    suspend fun preferredTransport(): String = withContext(Dispatchers.IO) {
        Mobile.preferredTransport()
    }

    suspend fun getSettings(): AppSettings = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.getConfig())
    }

    /** Returns what was actually stored, which differs when a value was rejected. */
    suspend fun setSettings(settings: AppSettings): AppSettings = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.setConfig(json.encodeToString(settings)))
    }

    /** Throws when the switch would disable the last way to reach the hub. */
    suspend fun setHubMethod(method: String, enabled: Boolean): AppSettings =
        withContext(Dispatchers.IO) {
            json.decodeFromString(Mobile.setHubMethod(method, enabled))
        }

    /** The poll only feeds the counters: state changes are pushed. With the
     *  screen off nothing reads them, so the process is not woken to fetch them. */
    private fun startPolling() {
        scope.launch {
            val wanted = combine(watchers, status) { count, current ->
                count > 0 && current.state == ConnState.CONNECTED
            }
            pollWhile(wanted, POLL_INTERVAL_MS) { runCatchingCancellable { refreshState() } }
        }
    }

    override fun onStatus(statusJson: String) {
        runCatching { json.decodeFromString<TunnelStatus>(statusJson) }
            .onSuccess { _status.value = it }
    }

    /** Records a client-side failure that never reached the Go status pipeline. */
    fun setError(detail: String) {
        _status.value = _status.value.copy(state = ConnState.ERROR, detail = detail)
    }

    fun setConnecting() {
        _status.value = TunnelStatus(state = ConnState.CONNECTING)
    }

    /** For a stop with no tunnel to stop, where the core pushes nothing. */
    fun setDisconnected() {
        _status.value = TunnelStatus()
    }

    suspend fun login(token: String): Session = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.login(token))
    }

    suspend fun restoreSession(): Session = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.restoreSession())
    }

    suspend fun logout(): Unit = withContext(Dispatchers.IO) {
        Mobile.logout()
    }

    /**
     * Frees this install's device slot on the hub; false when the hub did not confirm
     * within [timeoutMs]. The call carries on past the deadline in the bridge's own
     * scope, and the core records the slot first so a later launch or sign-in retries it.
     */
    suspend fun deregister(timeoutMs: Long): Boolean {
        val call = scope.async { runCatching { Mobile.deregister() } }
        return withTimeoutOrNull(timeoutMs) { call.await() }?.isSuccess == true
    }

    /** Frees a slot an earlier sign-out could not; a no-op when none is pending. */
    suspend fun retryPendingDeregister(): Unit = withContext(Dispatchers.IO) {
        Mobile.retryPendingDeregister()
    }

    suspend fun listServers(): List<Server> = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.listServers())
    }

    suspend fun getSubscription(): Subscription? = withContext(Dispatchers.IO) {
        val raw = Mobile.getSubscription()
        if (raw == "null") null else json.decodeFromString(raw)
    }

    suspend fun listDevices(): List<Device> = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.listDevices())
    }

    suspend fun removeDevice(id: String): Unit = withContext(Dispatchers.IO) {
        Mobile.removeDevice(id)
    }

    suspend fun prepare(serverId: String): TunnelConfig = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.prepare(serverId))
    }

    /** Go owns the duplicate it is given; [tun] stays the caller's. Duplicated
     *  here, with no suspension before the call, so a cancelled caller leaks none. */
    suspend fun start(tun: ParcelFileDescriptor): Unit = withContext(Dispatchers.IO) {
        Mobile.start(tun.dup().detachFd().toLong())
    }

    /** The running tunnel's interface under the settings saved now; throws when none runs. */
    suspend fun liveConfig(): TunnelConfig = withContext(Dispatchers.IO) {
        json.decodeFromString(Mobile.liveConfig())
    }

    /** Moves the running tunnel onto a new interface; [tun] stays the caller's. */
    suspend fun swapTun(tun: ParcelFileDescriptor): Unit = withContext(Dispatchers.IO) {
        Mobile.swapTUN(tun.dup().detachFd().toLong())
    }

    suspend fun stop(): Unit = withContext(Dispatchers.IO) {
        Mobile.stop()
    }

    /** Stops the tunnel for an immediate [start], without reporting disconnected. */
    suspend fun stopForSwitch(): Unit = withContext(Dispatchers.IO) {
        Mobile.stopForSwitch()
    }

    /** A status pushed while the read was in flight is newer than the read, and
     *  wins: the last poll before polling rests must not undo a disconnect. */
    suspend fun refreshState() {
        withContext(Dispatchers.IO) {
            val before = _status.value
            val polled: TunnelStatus = json.decodeFromString(Mobile.state())
            _status.compareAndSet(before, polled)
        }
    }
}
