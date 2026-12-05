package com.endlessastro.quictt.policy

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.util.Base64

@Serializable
data class QuicttProfile(
    val v: Int = 1,
    val name: String = "QUICTT Server",
    val host: String,
    val port: Int = 56000,
    val token: String,
    @SerialName("obfs_key") val obfsKey: String,
    @SerialName("cert_pin") val certPin: String,
    val mode: String = "direct",
    val mtu: Int = 1280,
    val dns: List<String> = listOf("10.77.0.1"),
    @SerialName("turn_streams") val turnStreams: Int = 6,
    /** Optional VK Calls join links/hashes pre-provisioned by the server (hash mode only). */
    val vk: String = ""
)

/**
 * Pure Kotlin parser/encoder for quictt:// base64url profile links.
 */
object ProfileUriParser {
    private val vkHashPattern = Regex("^[A-Za-z0-9_-]{3,128}$")
    private val vkSeparator = Regex("[\\r\\n,;]+")
    private const val MAX_VK_LINKS = 16
    private val json = Json {
        ignoreUnknownKeys = true
        encodeDefaults = true
    }

    fun decode(rawUri: String): Result<QuicttProfile> = runCatching {
        val trimmed = rawUri.trim()
        require(trimmed.startsWith("quictt://")) { "URI must start with quictt://" }
        val encoded = trimmed.removePrefix("quictt://")
        val decodedBytes = try {
            Base64.getUrlDecoder().decode(encoded)
        } catch (_: IllegalArgumentException) {
            val padded = encoded + "=".repeat((4 - encoded.length % 4) % 4)
            Base64.getUrlDecoder().decode(padded)
        }
        val prof = json.decodeFromString<QuicttProfile>(decodedBytes.decodeToString())
        validate(prof)
        prof
    }

    fun encode(profile: QuicttProfile): String {
        validate(profile)
        val payload = json.encodeToString(profile).encodeToByteArray()
        val b64 = Base64.getUrlEncoder().withoutPadding().encodeToString(payload)
        return "quictt://$b64"
    }

    fun validate(profile: QuicttProfile) {
        require(profile.v == 1) { "Unsupported profile version ${profile.v}" }
        require(profile.host.isNotBlank()) { "Host is required" }
        require(profile.port in 1..65535) { "Port out of range: ${profile.port}" }
        require(profile.token.isNotBlank()) { "Token is required" }
        require(isHex64(profile.obfsKey)) { "obfs_key must be 64 hex chars" }
        require(isHex64(profile.certPin)) { "cert_pin must be 64 hex chars" }
        require(profile.mode in setOf("direct", "turn", "auto")) { "Invalid mode ${profile.mode}" }
        require(profile.mtu in 1180..1400) { "MTU out of range: ${profile.mtu}" }
        require(profile.turnStreams in 1..16) { "turn_streams out of range: ${profile.turnStreams}" }
        validateVk(profile.vk)
    }

    private fun validateVk(raw: String) {
        val value = raw.trim()
        if (value.isEmpty()) return
        val links = value.split(vkSeparator)
            .map { it.trim() }
            .filter { it.isNotEmpty() }
            .distinct()
        require(links.isNotEmpty()) { "vk must contain a call link/hash" }
        require(links.size <= MAX_VK_LINKS) { "too many vk links (max $MAX_VK_LINKS)" }
        links.forEach { link ->
            val lower = link.lowercase()
            require(!lower.contains("access_token") && !lower.contains("token=")) {
                "vk must be a call link/hash, not an access token"
            }
            if (lower.contains("http://") || lower.contains("https://")) {
                val marker = "/call/join/"
                val idx = lower.indexOf(marker)
                require(idx >= 0) { "vk link must contain /call/join/<hash>" }
                var hash = link.substring(idx + marker.length)
                val cut = hash.indexOfFirst { it == '?' || it == '#' }
                if (cut >= 0) hash = hash.substring(0, cut)
                hash = hash.trim('/')
                require(vkHashPattern.matches(hash)) { "vk link must contain a valid call hash" }
            } else {
                require(vkHashPattern.matches(link)) { "Invalid vk call hash" }
            }
        }
    }

    private fun isHex64(value: String): Boolean {
        val v = value.trim()
        return v.length == 64 && v.all { it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' }
    }
}
