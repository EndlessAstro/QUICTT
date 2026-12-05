package com.endlessastro.quictt.vk

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.add
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put

/**
 * JSON bridge between Android settings and the Go core `core/turnvk` provider.
 *
 * The settings blob only ever contains either VK call links/hashes or the
 * placeholder [STORED_TOKEN]; the real token lives in [VkTokenStore].
 *
 * Multiple call links are supported: each pool stream is spread across them and
 * a dead or captcha-protected call is skipped in favour of the next one.
 */
object VkSpecCodec {
    const val STORED_TOKEN = "stored"
    const val MAX_LINKS = 16

    /** Pseudo call hash that selects the anonymous VK Teams guest flow. */
    const val TEAMS = "vkteams"

    private const val KEY_CALL_LINK = "vk_call_link"
    private const val KEY_CALL_LINKS = "vk_call_links"
    private const val KEY_ACCESS_TOKEN = "vk_access_token"

    private val json = Json { ignoreUnknownKeys = true }
    private val separator = Regex("[\\r\\n,;]+")

    data class VkSpec(
        /** Call links/hashes joined by newlines; empty in token mode. */
        val callLink: String = "",
        val accessToken: String = ""
    ) {
        val usesStoredToken: Boolean
            get() = accessToken == STORED_TOKEN

        val callLinks: List<String>
            get() = splitLinks(callLink)

        /** True when the spec asks for the anonymous VK Teams guest flow. */
        val isTeams: Boolean
            get() = callLinks.any { it.equals(TEAMS, ignoreCase = true) }
    }

    /** Splits a raw field into trimmed, non-empty, deduplicated links. */
    fun splitLinks(raw: String): List<String> {
        val seen = LinkedHashSet<String>()
        raw.split(separator)
            .map { it.trim() }
            .filter { it.isNotEmpty() }
            .forEach { seen.add(it) }
        return seen.toList()
    }

    fun parse(raw: String): VkSpec? {
        val trimmed = raw.trim()
        if (!trimmed.startsWith("{")) return null
        val root = runCatching { json.parseToJsonElement(trimmed).jsonObject }.getOrNull() ?: return null
        val links = LinkedHashSet<String>()
        runCatching {
            root[KEY_CALL_LINK]?.jsonPrimitive?.contentOrNull
        }.getOrNull()?.let { links.addAll(splitLinks(it)) }
        (root[KEY_CALL_LINKS] as? JsonArray)?.forEach { element ->
            (element as? JsonPrimitive)?.contentOrNull?.let { links.addAll(splitLinks(it)) }
        }
        val token = runCatching {
            root[KEY_ACCESS_TOKEN]?.jsonPrimitive?.contentOrNull?.trim().orEmpty()
        }.getOrDefault("")
        if (links.isEmpty() && token.isEmpty()) return null
        return VkSpec(callLink = links.joinToString("\n"), accessToken = token)
    }

    fun linkJson(callLink: String): String {
        val links = splitLinks(callLink).take(MAX_LINKS)
        return buildJsonObject {
            if (links.size == 1) {
                put(KEY_CALL_LINK, links.first())
            } else {
                put(KEY_CALL_LINKS, buildJsonArray { links.forEach { add(it) } })
            }
        }.toString()
    }

    fun tokenJson(accessToken: String): String = buildJsonObject {
        put(KEY_ACCESS_TOKEN, accessToken.trim())
    }.toString()

    /** Settings blob for the anonymous VK Teams flow (no account, no hashes). */
    fun teamsJson(): String = linkJson(TEAMS)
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
