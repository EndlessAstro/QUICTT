package com.endlessastro.quictt.policy

enum class WifiPauseDecision {
    ACTIVE,
    PAUSED_ON_TRUSTED_WIFI
}

/**
 * Evaluates whether the tunnel should automatically pause when connected to trusted
 * home/LAN Wi-Fi SSIDs to prevent hairpin routing back to a local router server.
 */
class WifiAutoPausePolicy(
    trustedSsids: Set<String> = emptySet(),
    val enabled: Boolean = false
) {
    private val normalizedTrusted: Set<String> = trustedSsids
        .map { cleanSsid(it) }
        .filter { it.isNotEmpty() }
        .toSet()

    fun evaluate(isWifiConnected: Boolean, currentSsid: String?): WifiPauseDecision {
        if (!enabled || !isWifiConnected) {
            return WifiPauseDecision.ACTIVE
        }
        val cleaned = cleanSsid(currentSsid)
        if (cleaned.isEmpty() || cleaned == "<unknown ssid>") {
            return WifiPauseDecision.ACTIVE
        }
        return if (cleaned in normalizedTrusted) {
            WifiPauseDecision.PAUSED_ON_TRUSTED_WIFI
        } else {
            WifiPauseDecision.ACTIVE
        }
    }

    companion object {
        fun cleanSsid(raw: String?): String {
            if (raw == null) return ""
            return raw.trim().removeSurrounding("\"").trim()
        }

        fun parseSsidList(csv: String): Set<String> {
            return csv.split(',', ';', '\n')
                .map { cleanSsid(it) }
                .filter { it.isNotEmpty() }
                .toSet()
        }
    }
}
