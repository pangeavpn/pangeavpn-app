package org.pangeavpn.core

import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.emitAll
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.update

/** Counts this flow's collectors in [watchers], so a producer can rest while nobody is looking. */
internal fun <T> Flow<T>.counted(watchers: MutableStateFlow<Int>): Flow<T> = flow {
    watchers.update { it + 1 }
    try {
        emitAll(this@counted)
    } finally {
        watchers.update { it - 1 }
    }
}

/** Runs [poll] every [intervalMs] while [wanted] holds, starting at once so a
 *  returning watcher is not shown stale numbers, and not at all otherwise. */
internal suspend fun pollWhile(wanted: Flow<Boolean>, intervalMs: Long, poll: suspend () -> Unit) {
    wanted.distinctUntilChanged().collectLatest { on ->
        if (!on) return@collectLatest
        while (true) {
            poll()
            delay(intervalMs)
        }
    }
}
