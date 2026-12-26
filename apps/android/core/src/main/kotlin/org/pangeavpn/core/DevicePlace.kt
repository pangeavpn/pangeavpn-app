package org.pangeavpn.core

import java.util.Calendar
import java.util.TimeZone
import kotlin.math.PI
import kotlin.math.asin
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.min
import kotlin.math.sin
import kotlin.math.sqrt
import kotlin.random.Random
import org.pangeavpn.core.model.Server

/** How much farther than the closest server another may be and still count as near. */
private const val NEAR_KM = 2000.0

private const val HOUR_MS = 3_600_000

/** Where the device's own clock says it is, in degrees: on [lon], anywhere from [south] to [north]. */
data class DevicePlace(val south: Double, val north: Double, val lon: Double) {
    /** How far the other place is from the closest one the device may be in. */
    fun distanceKm(otherLat: Double, otherLon: Double): Double {
        val rad = PI / 180
        // Where the great circle from there meets the meridian squarely.
        val square = atan2(sin(otherLat * rad), cos(otherLat * rad) * cos((otherLon - lon) * rad)) / rad
        val lat = square.coerceIn(south, north)
        val sinLat = sin((otherLat - lat) * rad / 2)
        val sinLon = sin((otherLon - lon) * rad / 2)
        val h = sinLat * sinLat + cos(lat * rad) * cos(otherLat * rad) * sinLon * sinLon
        return 2 * 6371 * asin(min(1.0, sqrt(h)))
    }
}

/**
 * As in the core's geo package: 15 degrees of longitude an hour from UTC, and
 * south of the equator when summer is in January. Without summer time, UTC-5 to
 * UTC+2 is South America, the Caribbean and Africa, on both sides of the
 * equator. Null for a zone that is unknown or never leaves UTC. Asks nobody and
 * is sent nowhere.
 */
fun devicePlace(zone: TimeZone = TimeZone.getDefault(), nowMs: Long = System.currentTimeMillis()): DevicePlace? {
    val calendar = Calendar.getInstance(zone).apply { timeInMillis = nowMs }
    val year = calendar.get(Calendar.YEAR)
    fun offset(month: Int): Int {
        calendar.clear()
        calendar.set(year, month, 1, 12, 0)
        return zone.getOffset(calendar.timeInMillis)
    }
    val january = offset(Calendar.JANUARY)
    val july = offset(Calendar.JULY)
    val standard = min(january, july)
    if ((january == 0 && july == 0) || standard < -12 * HOUR_MS || standard > 14 * HOUR_MS) return null
    val lon = standard.toDouble() / HOUR_MS * 15
    return when {
        january > july -> DevicePlace(south = -30.0, north = -30.0, lon = lon)
        january == july && standard in -5 * HOUR_MS..2 * HOUR_MS -> DevicePlace(south = -35.0, north = 20.0, lon = lon)
        else -> DevicePlace(south = 40.0, north = 40.0, lon = lon)
    }
}

/** The servers near [place]: every one when it or none of the servers can be placed. */
fun nearestServers(servers: List<Server>, place: DevicePlace?): List<Server> {
    if (place == null) return servers
    val away = servers.map { server ->
        val lat = server.lat
        val lon = server.lon
        if (lat == null || lon == null) Double.POSITIVE_INFINITY else place.distanceKm(lat, lon)
    }
    val closest = away.minOrNull() ?: return servers
    if (closest.isInfinite()) return servers
    return servers.filterIndexed { index, _ -> away[index] <= closest + NEAR_KM }
}

/**
 * The server a Connect goes to with none picked: one near [place], or the first
 * region's when that says nothing. [afterFailure] draws from everywhere, as the
 * few servers near may all be blocked.
 */
fun serverForConnect(
    servers: List<Server>,
    afterFailure: Boolean,
    place: DevicePlace? = devicePlace(),
    random: Random = Random.Default,
): Server? {
    if (place == null) return groupRegions(servers).firstOrNull()?.let(::pickNode)
    return pickRandomServer(servers, random, near = place.takeUnless { afterFailure })
}
