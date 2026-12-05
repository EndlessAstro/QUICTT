package com.endlessastro.quictt.policy

enum class PhysicalTransport {
    NONE,
    WIFI,
    CELLULAR,
    ETHERNET,
    OTHER
}

data class NetworkSnapshot(
    val available: Boolean,
    val transport: PhysicalTransport,
    val ssid: String? = null
)

data class NetworkTransition(
    val snapshot: NetworkSnapshot,
    val shouldNotifyEngine: Boolean,
    val pauseDecision: WifiPauseDecision
)

/**
 * Tracks active non-VPN physical networks using stable callback generation/IDs and
 * suppresses duplicate notifications while classifying Wi-Fi vs Cellular handoffs.
 */
class PhysicalNetworkTracker(
    private var autoPausePolicy: WifiAutoPausePolicy = WifiAutoPausePolicy()
) {
    private val activeNetworks = linkedMapOf<Long, Pair<PhysicalTransport, String?>>()
    private var lastSnapshot = NetworkSnapshot(available = false, transport = PhysicalTransport.NONE)

    fun updateAutoPausePolicy(policy: WifiAutoPausePolicy) {
        autoPausePolicy = policy
    }

    fun onAvailable(netId: Long, transport: PhysicalTransport, ssid: String? = null): NetworkTransition {
        activeNetworks[netId] = transport to ssid
        return recompute()
    }

    fun onCapabilitiesChanged(netId: Long, transport: PhysicalTransport, ssid: String? = null): NetworkTransition {
        activeNetworks[netId] = transport to ssid
        return recompute()
    }

    fun onLost(netId: Long): NetworkTransition {
        activeNetworks.remove(netId)
        return recompute()
    }

    fun current(): NetworkSnapshot = lastSnapshot

    private fun recompute(): NetworkTransition {
        val next = selectPrimaryLocked()
        val changed = next != lastSnapshot
        lastSnapshot = next
        val pause = autoPausePolicy.evaluate(
            isWifiConnected = next.available && next.transport == PhysicalTransport.WIFI,
            currentSsid = next.ssid
        )
        return NetworkTransition(
            snapshot = next,
            shouldNotifyEngine = changed,
            pauseDecision = pause
        )
    }

    private fun selectPrimaryLocked(): NetworkSnapshot {
        if (activeNetworks.isEmpty()) {
            return NetworkSnapshot(available = false, transport = PhysicalTransport.NONE)
        }
        val preferredOrder = listOf(
            PhysicalTransport.ETHERNET,
            PhysicalTransport.WIFI,
            PhysicalTransport.CELLULAR,
            PhysicalTransport.OTHER
        )
        for (target in preferredOrder) {
            val found = activeNetworks.values.lastOrNull { it.first == target }
            if (found != null) {
                return NetworkSnapshot(
                    available = true,
                    transport = found.first,
                    ssid = found.second
                )
            }
        }
        return NetworkSnapshot(available = false, transport = PhysicalTransport.NONE)
    }
}
