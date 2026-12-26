package org.pangeavpn.core.model

import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder

enum class ConnState { DISCONNECTED, CONNECTING, CONNECTED, DISCONNECTING, ERROR }

private object ConnStateSerializer : KSerializer<ConnState> {
    override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor("ConnState", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ConnState) = encoder.encodeString(value.name)

    override fun deserialize(decoder: Decoder): ConnState =
        runCatching { ConnState.valueOf(decoder.decodeString()) }.getOrDefault(ConnState.ERROR)
}

@Serializable
data class TunnelStatus(
    @Serializable(with = ConnStateSerializer::class) val state: ConnState = ConnState.DISCONNECTED,
    val detail: String = "",
    val bytesIn: Long = 0,
    val bytesOut: Long = 0,
    val serverId: String = "",
    val serverName: String = "",
    // Which cascade rung carried the live tunnel; empty when disconnected.
    val activeTransport: String = "",
)

@Serializable
data class Server(
    val id: String,
    val name: String,
    val region: String,
    val country: String,
    val load: Int?,
    /** Where the server stands, in degrees; the core leaves both out when it does not know. */
    val lat: Double? = null,
    val lon: Double? = null,
)

@Serializable
data class Subscription(
    val status: String,
    val renews: Boolean,
    val expiresAt: String?,
)

@Serializable
data class Device(
    val id: String,
    val friendlyName: String?,
    val createdAt: String,
    val status: String,
)

@Serializable
data class Session(
    val email: String = "",
    val name: String = "",
    val servers: List<Server> = emptyList(),
    /** True when the core served the list from its store because the hub was unreachable. */
    val cached: Boolean = false,
)

/** Mirrors hubMethods in daemon/mobile/hubmethods.go. */
@Serializable
data class HubMethods(
    val directIp: Boolean = true,
    val reality: Boolean = true,
    val shadowsocks: Boolean = true,
    val fronted: Boolean = true,
    val normal: Boolean = false,
    val rev: Int = 2,
)

/** Mirrors the Go config blob in daemon/mobile/config.go. */
@Serializable
data class AppSettings(
    val preferredTransport: String = "auto",
    val customDns: List<String> = emptyList(),
    val mtu: Int = 1380,
    val allowLan: Boolean = false,
    val autoConnect: Boolean = false,
    val lastServerId: String = "",
    val hubMethods: HubMethods = HubMethods(),
    val deadDrop: Boolean = true,
    // Offers an ML-KEM key at the next Prepare. It must be carried here even
    // when off, or every save would reset what Go stored.
    val postQuantum: Boolean = false,
    // Lets Automatic dial several transports at once; a pinned transport never
    // races. The default covers blobs written before the key existed.
    val transportRace: Boolean = true,
    // Tectonic copies light traffic onto a second lane each way.
    val gamingMode: Boolean = false,
)

/** Manual choices. NaiveProxy is reachable through "auto" but is not offered
 *  here: only arm64-v8a links it. Snowflake cannot be protect()ed at all. */
val TRANSPORT_CHOICES = listOf("auto", "cloak", "reality", "shadowsocks", "hysteria2", "tuic", "anytls", "cdnws", "cdn", "tectonic")

val HUB_METHOD_CHOICES = listOf("directIp", "reality", "shadowsocks", "fronted", "normal")

fun HubMethods.isEnabled(method: String): Boolean = when (method) {
    "directIp" -> directIp
    "reality" -> reality
    "shadowsocks" -> shadowsocks
    "fronted" -> fronted
    "normal" -> normal
    else -> false
}

@Serializable
data class TunnelConfig(
    val address: String,
    val prefixLength: Int,
    val dns: List<String>,
    val mtu: Int,
    val serverId: String,
    val serverName: String,
)
