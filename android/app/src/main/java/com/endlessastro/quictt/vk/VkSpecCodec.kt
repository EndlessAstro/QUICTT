package com.endlessastro.quictt.vk

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

/**
 * JSON bridge between Android settings and the Go core `core/turnvk` provider.
 *
 * VK disabled anonymous calls by link ("error 960"), so a spec can only be:
 * - VK Teams (default): the client mints its own call, no account, no token;
 * - token mode: the placeholder [STORED_TOKEN], the real token lives in
 *   [VkTokenStore].
 *
 * Call-link/hash specs are rejected: the Go core answers with
 * `turnvk.ErrAnonymousCallsRemoved`.
 */
object VkSpecCodec {
    const val STORED_TOKEN = "stored"

    /** Marker that selects the anonymous VK Teams guest flow inside the Go core. */
    const val TEAMS = "vkteams"

    private const val KEY_ACCESS_TOKEN = "vk_access_token"

    private val json = Json { ignoreUnknownKeys = true }

    data class VkSpec(
        val accessToken: String = ""
    ) {
        val usesStoredToken: Boolean
            get() = accessToken == STORED_TOKEN
    }

    fun parse(raw: String): VkSpec? {
        val trimmed = raw.trim()
        if (!trimmed.startsWith("{")) return null
        val root = runCatching { json.parseToJsonElement(trimmed).jsonObject }.getOrNull() ?: return null
        val token = runCatching {
            root[KEY_ACCESS_TOKEN]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
        }.getOrDefault("")
        if (token.isEmpty()) return null
        return VkSpec(accessToken = token)
    }

    fun tokenJson(accessToken: String): String = buildJsonObject {
        put(KEY_ACCESS_TOKEN, accessToken.trim())
    }.toString()

    /**
     * Settings blob for the anonymous VK Teams flow.
     *
     * The core treats an empty VK field as "VK Teams, mint my own call", so the
     * spec is intentionally empty: no link, no hash and no token can leak into
     * the profile, QR code or logs.
     */
    fun teamsJson(): String = "{}"
}

/** Extracts `access_token` from a VK OAuth redirect (query or fragment). */
object VkTokenParser {
    private const val MARKER = "access_token="

    fun parse(url: String): String? {
        val idx = url.indexOf(MARKER)
        if (idx < 0) return null
        val token = url.substring(idx + MARKER.length)
            .substringBefore('&')
            .substringBefore('#')
            .trim()
        if (token.length < 16) return null
        if (token.any { it.isWhitespace() }) return null
        return token
    }
}
