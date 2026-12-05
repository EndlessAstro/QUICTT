package com.endlessastro.quictt.vk

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

/**
 * JSON bridge between Android settings and the Go core `core/turnvk` provider.
 *
 * The settings blob only ever contains either a call link/hash or the placeholder
 * [STORED_TOKEN]; the real token lives in [VkTokenStore].
 */
object VkSpecCodec {
    const val STORED_TOKEN = "stored"
    private const val KEY_CALL_LINK = "vk_call_link"
    private const val KEY_ACCESS_TOKEN = "vk_access_token"

    private val json = Json { ignoreUnknownKeys = true }

    data class VkSpec(
        val callLink: String = "",
        val accessToken: String = ""
    ) {
        val usesStoredToken: Boolean
            get() = accessToken == STORED_TOKEN
    }

    fun parse(raw: String): VkSpec? {
        val trimmed = raw.trim()
        if (!trimmed.startsWith("{")) return null
        val root = runCatching { json.parseToJsonElement(trimmed).jsonObject }.getOrNull() ?: return null
        val link = runCatching {
            root[KEY_CALL_LINK]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
        }.getOrDefault("")
        val token = runCatching {
            root[KEY_ACCESS_TOKEN]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
        }.getOrDefault("")
        if (link.isEmpty() && token.isEmpty()) return null
        return VkSpec(callLink = link, accessToken = token)
    }

    fun linkJson(callLink: String): String = buildJsonObject {
        put(KEY_CALL_LINK, callLink.trim())
    }.toString()

    fun tokenJson(accessToken: String): String = buildJsonObject {
        put(KEY_ACCESS_TOKEN, accessToken.trim())
    }.toString()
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
