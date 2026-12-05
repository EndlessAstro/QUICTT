package com.endlessastro.quictt.data

import com.endlessastro.quictt.policy.ProfileUriParser
import com.endlessastro.quictt.policy.QuicttProfile
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

@Serializable
data class SavedProfile(
    val id: String,
    val uri: String,
    val name: String,
    val host: String,
    val port: Int,
    val defaultMode: String = "direct",
    val mtu: Int = 1280,
    val turnStreams: Int = 6,
    val addedAtMs: Long = System.currentTimeMillis()
) {
    fun parsed(): Result<QuicttProfile> = ProfileUriParser.decode(uri)
}

@Serializable
data class AppSettings(
    val selectedProfileId: String? = null,
    val selectedMode: String = "direct",
    val autopilotEnabled: Boolean = false,
    val turnSource: String = "",
    val turnUris: String = "",
    val turnProviderUrl: String = "",
    val turnProviderToken: String = "",
    val externalTurnAuthority: String = "",
    val turnTransport: String = "udp",
    val rtpPayloadType: Int = 111,
    val turnStreams: Int = 6,
    val bootstrapDnsPreset: String = "system",
    val dnsPreset: String = "auto",
    val splitTunnelEnabled: Boolean = false,
    val excludedPackages: Set<String> = emptySet(),
    val wifiAutoPauseEnabled: Boolean = false,
    val trustedSsids: String = ""
) {
    fun effectiveEngineMode(): String = if (autopilotEnabled) "auto" else selectedMode

    fun effectiveTurnSource(): String {
        val unified = turnSource.trim()
        if (unified.isNotEmpty()) return unified
        val legacyUris = turnUris.trim()
        if (legacyUris.isNotEmpty()) return legacyUris
        val legacyUrl = turnProviderUrl.trim()
        if (legacyUrl.isNotEmpty()) return legacyUrl
        val legacyAuthority = externalTurnAuthority.trim()
        if (legacyAuthority.isNotEmpty()) return "content://$legacyAuthority/credentials"
        return ""
    }

    fun hasTurnConfigured(): Boolean = effectiveTurnSource().isNotBlank()

    fun resolvedBootstrapDnsIp(): String = when (bootstrapDnsPreset) {
        "yandex" -> "77.88.8.8"
        "cloudflare" -> "1.1.1.1"
        "google" -> "8.8.8.8"
        else -> ""
    }

    fun resolvedDnsList(serverDefaults: List<String>): List<String> = when (dnsPreset) {
        "cloudflare" -> listOf("1.1.1.1", "1.0.0.1")
        "yandex" -> listOf("77.88.8.8", "77.88.8.1")
        "google" -> listOf("8.8.8.8", "8.8.4.4")
        "adguard" -> listOf("94.140.14.14", "94.140.15.15")
        else -> serverDefaults
    }
}

@Serializable
data class AuthSummary(
    @SerialName("assigned_ip") val assignedIp: String = "",
    @SerialName("subnet_mask") val subnetMask: String = "255.255.255.0",
    @SerialName("prefix_len") val prefixLen: Int = 24,
    @SerialName("dns_servers") val dnsServers: List<String> = emptyList(),
    @SerialName("mtu") val mtu: Int = 1280,
    @SerialName("server_version") val serverVersion: String = "",
    @SerialName("keepalive_sec") val keepaliveSec: Int = 10
)

@Serializable
data class EngineStats(
    @SerialName("state") val state: String = "stopped",
    @SerialName("configured_mode") val configuredMode: String = "direct",
    @SerialName("active_transport") val activeTransport: String = "direct",
    @SerialName("assigned_ip") val assignedIp: String = "",
    @SerialName("tx_bytes") val txBytes: Long = 0,
    @SerialName("rx_bytes") val rxBytes: Long = 0,
    @SerialName("stream_count") val streamCount: Int = 0,
    @SerialName("healthy_streams") val healthyStreams: Int = 0,
    @SerialName("connected_since_unix") val connectedSinceUnix: Long = 0
)

@Serializable
data class StreamDiag(
    @SerialName("id") val id: Int,
    @SerialName("state") val state: String,
    @SerialName("rtt_ms") val rttMs: Double,
    @SerialName("consecutive_misses") val consecutiveMisses: Int,
    @SerialName("score") val score: Double
)

data class InstalledAppItem(
    val packageName: String,
    val label: String,
    val isSystem: Boolean
)
