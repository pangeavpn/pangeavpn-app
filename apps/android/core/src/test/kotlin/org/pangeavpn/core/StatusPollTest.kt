package org.pangeavpn.core

import kotlin.test.Test
import kotlin.test.assertEquals
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.advanceTimeBy
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest

private const val INTERVAL_MS = 2_000L

@OptIn(ExperimentalCoroutinesApi::class)
class StatusPollTest {

    @Test
    fun `nothing is polled while nobody wants it`() = runTest {
        val wanted = MutableStateFlow(false)
        var polls = 0
        val job = launch { pollWhile(wanted, INTERVAL_MS) { polls++ } }

        advanceTimeBy(10 * INTERVAL_MS)
        runCurrent()

        assertEquals(0, polls)
        job.cancel()
    }

    @Test
    fun `polling starts at once and then keeps the interval`() = runTest {
        val wanted = MutableStateFlow(false)
        var polls = 0
        val job = launch { pollWhile(wanted, INTERVAL_MS) { polls++ } }
        runCurrent()

        wanted.value = true
        runCurrent()
        assertEquals(1, polls)

        advanceTimeBy(2 * INTERVAL_MS)
        runCurrent()
        assertEquals(3, polls)
        job.cancel()
    }

    @Test
    fun `polling stops when it is no longer wanted and resumes at once`() = runTest {
        val wanted = MutableStateFlow(true)
        var polls = 0
        val job = launch { pollWhile(wanted, INTERVAL_MS) { polls++ } }
        runCurrent()
        assertEquals(1, polls)

        wanted.value = false
        advanceTimeBy(10 * INTERVAL_MS)
        runCurrent()
        assertEquals(1, polls)

        wanted.value = true
        runCurrent()
        assertEquals(2, polls)
        job.cancel()
    }

    @Test
    fun `a repeated value does not restart the interval`() = runTest {
        val watchers = MutableStateFlow(1)
        val connected = MutableStateFlow(true)
        var polls = 0
        val wanted = combine(watchers, connected) { count, up -> count > 0 && up }
        val job = launch { pollWhile(wanted, INTERVAL_MS) { polls++ } }
        runCurrent()
        assertEquals(1, polls)

        // A second watcher changes the count but not the answer.
        watchers.value = 2
        advanceTimeBy(INTERVAL_MS / 2)
        runCurrent()
        assertEquals(1, polls)
        job.cancel()
    }

    @Test
    fun `collectors are counted while they collect and released when they stop`() = runTest {
        val watchers = MutableStateFlow(0)
        val source = MutableStateFlow("status")
        val watched = source.counted(watchers)

        val first = launch { watched.collect() }
        val second = launch { watched.collect() }
        runCurrent()
        assertEquals(2, watchers.value)

        first.cancel()
        runCurrent()
        assertEquals(1, watchers.value)

        second.cancel()
        runCurrent()
        assertEquals(0, watchers.value)
    }
}
