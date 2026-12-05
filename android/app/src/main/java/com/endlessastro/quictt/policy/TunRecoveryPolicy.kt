package com.endlessastro.quictt.policy

import kotlin.math.min

/**
 * Computes capped exponential backoff windows for VPN TUN session rebuilds and
 * individual transport worker restarts, preventing tight retry loops on dead links.
 */
class TunRecoveryPolicy(
    private val baseDelayMs: Long = 1_500L,
    private val maxDelayMs: Long = 45_000L,
    private val maxAttemptsBeforeCooldown: Int = 8
) {
    private var consecutiveFailures = 0

    fun nextDelayMs(): Long {
        val attempt = consecutiveFailures
        consecutiveFailures++
        val shift = min(attempt, 6)
        val raw = baseDelayMs shl shift
        return min(raw, maxDelayMs)
    }

    fun shouldEnterLongCooldown(): Boolean = consecutiveFailures >= maxAttemptsBeforeCooldown

    fun reset() {
        consecutiveFailures = 0
    }

    fun failureCount(): Int = consecutiveFailures
}

class WorkerRecoveryPolicy(
    private val maxRapidRestarts: Int = 5,
    private val windowMs: Long = 60_000L,
    private val backoffBaseMs: Long = 1_000L,
    private val backoffMaxMs: Long = 30_000L
) {
    private val restartTimestamps = ArrayDeque<Long>()

    fun recordRestartAndGetDelayMs(nowMs: Long): Long {
        while (restartTimestamps.isNotEmpty() && nowMs - restartTimestamps.first() > windowMs) {
            restartTimestamps.removeFirst()
        }
        restartTimestamps.addLast(nowMs)
        val count = restartTimestamps.size
        if (count <= 1) {
            return 0L
        }
        val excess = min(count - 2, 5)
        val delay = backoffBaseMs shl excess
        return min(delay, if (count > maxRapidRestarts) backoffMaxMs else backoffMaxMs / 2)
    }

    fun reset() {
        restartTimestamps.clear()
    }
}
