package org.pangeavpn.core

import java.util.TimeZone
import kotlin.random.Random
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertNull
import org.pangeavpn.core.model.Server

private fun placed(id: String, load: Int, lat: Double? = null, lon: Double? = null) =
    Server(id = id, name = id, region = "eu", country = "", load = load, lat = lat, lon = lon)

class DevicePlaceTest {
    private val world = listOf(
        placed("lon-1", 20, 51.5, -0.1),
        placed("lon-2", 90, 51.5, -0.1),
        placed("nyc-1", 10, 40.7, -74.0),
        placed("ams-1", 40, 52.4, 4.9),
        placed("sin-1", 5, 1.4, 103.8),
        placed("syd-1", 5, -33.9, 151.2),
        placed("gru-1", 5, -23.5, -46.6),
        placed("lost-1", 5),
    )

    private fun everyPick(near: DevicePlace?): Set<String?> =
        (0 until 300).map { seed -> pickRandomServer(world, Random(seed), near)?.id }.toSet()

    @Test
    fun `the pick stays among the light servers near the device`() {
        val near = mapOf(
            "Europe/Berlin" to setOf("lon-1", "ams-1"),
            "Europe/Moscow" to setOf("lon-1", "ams-1"),
            "Asia/Tehran" to setOf("lon-1", "ams-1"),
            "America/Chicago" to setOf("nyc-1"),
            "America/Sao_Paulo" to setOf("gru-1"),
            "America/Argentina/Buenos_Aires" to setOf("gru-1"),
            "America/Santiago" to setOf("gru-1"),
            "America/Bogota" to setOf("nyc-1", "gru-1"),
            "Africa/Lagos" to setOf("lon-1", "ams-1"),
            "Asia/Shanghai" to setOf("sin-1"),
            "Australia/Sydney" to setOf("syd-1"),
        )
        for ((zone, expected) in near) {
            assertEquals<Set<String?>>(expected, everyPick(devicePlace(TimeZone.getTimeZone(zone))), zone)
        }
    }

    @Test
    fun `an unknown time zone leaves every light server eligible`() {
        assertNull(devicePlace(TimeZone.getTimeZone("UTC")))
        assertEquals<Set<String?>>(setOf("lon-1", "nyc-1", "ams-1", "sin-1", "syd-1", "gru-1", "lost-1"), everyPick(null))
    }

    private fun everyConnect(afterFailure: Boolean, place: DevicePlace?): Set<String?> =
        (0 until 300).map { seed -> serverForConnect(world, afterFailure, place, Random(seed))?.id }.toSet()

    @Test
    fun `a connect after a failed one looks beyond the servers near by`() {
        val chicago = devicePlace(TimeZone.getTimeZone("America/Chicago"))
        assertEquals<Set<String?>>(setOf("nyc-1"), everyConnect(afterFailure = false, place = chicago))
        assertEquals(everyPick(null), everyConnect(afterFailure = true, place = chicago))
    }

    @Test
    fun `a connect from an unknown place goes to the first region`() {
        for (afterFailure in listOf(false, true)) {
            assertEquals<Set<String?>>(setOf("lon-1"), everyConnect(afterFailure, place = null))
        }
        assertNull(serverForConnect(emptyList(), afterFailure = false, place = null))
        assertNull(serverForConnect(emptyList(), afterFailure = false, place = DevicePlace(40.0, 40.0, 15.0)))
    }

    @Test
    fun `servers without a place are all eligible`() {
        val servers = listOf(placed("a", 10), placed("b", 20))
        assertEquals(servers, nearestServers(servers, DevicePlace(40.0, 40.0, 15.0)))
        assertEquals(emptyList(), nearestServers(emptyList(), DevicePlace(40.0, 40.0, 15.0)))
    }
}
