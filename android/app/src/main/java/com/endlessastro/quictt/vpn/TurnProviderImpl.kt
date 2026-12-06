package com.endlessastro.quictt.vpn

import android.content.Context
import android.net.Uri
import android.os.Bundle
import com.endlessastro.quictt.core.mobile.TurnProvider
import com.endlessastro.quictt.data.AppRepository
import com.endlessastro.quictt.policy.TurnSourceKind
import com.endlessastro.quictt.policy.TurnSourceParser
import com.endlessastro.quictt.vk.VkSpecCodec
import com.endlessastro.quictt.vk.VkTokenStore
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import java.net.HttpURLConnection
import java.net.URL

@Serializable
private data class NormalizedTurnPayload(
    val urls: List<String>,
    val username: String = "",
    val password: String = "",
    val ttl_sec: Int = 3600
)

/**
 * Clean RFC 5766 / WebRTC ICE TURN credential provider bridge.
 * Automatically dispatches the unified `effectiveTurnSource()` string:
 * - DIRECT_URIS: `turn://...`, `turns://...`, `turn:...`, or `host:port:user:pass`
 * - INLINE_JSON: WebRTC `iceServers` JSON (`{...}` or `[...]`) or flat `urls` JSON
 * - HTTP_ENDPOINT: `http://` / `https://` JSON endpoint (tries GET, falls back to POST on HTTP 405)
 * - CONTENT_PROVIDER: `content://<authority>/credentials` external Android plugin
 */
class TurnProviderImpl(
    private val context: Context,
    private val repo: AppRepository
) : TurnProvider {

    private val json = Json { ignoreUnknownKeys = true }

    override fun fetchCredentials(): String {
        val settings = repo.settings.value
        val rawSource = settings.effectiveTurnSource()
        VkSpecCodec.parse(rawSource)?.let { spec ->
            return buildVkSpec(spec)
        }
        val parsed = TurnSourceParser.parse(rawSource)
        if (parsed.kind == TurnSourceKind.EMPTY) {
            // Nothing configured in Settings: fall back to whatever the profile
            // carries. A "vkteams" marker mints a call; a profile without any VK
            // value (for example one created before v0.3.9) still gets VK Teams,
            // which is the only mode VK allows for anonymous traffic.
            val vk = selectedProfileVk(settings.selectedProfileId)
            if (vk != null) {
                return vkProfileSpec(vk)
            }
            return VkSpecCodec.teamsJson()
        }
        return when (parsed.kind) {
            TurnSourceKind.EMPTY -> error("TURN не настроен: вставьте ссылку или JSON в разделе «Настройки»")
            TurnSourceKind.DIRECT_URIS -> parsed.normalized
            TurnSourceKind.INLINE_JSON -> normalizeAnyJsonOrUri(parsed.normalized)
            TurnSourceKind.HTTP_ENDPOINT -> fetchFromHttpEndpoint(parsed.normalized, settings.turnProviderToken.trim())
            TurnSourceKind.CONTENT_PROVIDER -> fetchFromContentProvider(parsed.normalized, settings.resolvedBootstrapDnsIp())
            TurnSourceKind.UNKNOWN -> error(parsed.summary)
        }
    }

    private fun selectedProfileVk(profileId: String?): String? = repo.profiles.value
        .firstOrNull { it.id == profileId }
        ?.parsed()
        ?.getOrNull()
        ?.vk
        ?.trim()
        ?.takeIf { it.isNotEmpty() }

    /**
     * Resolves the VK value carried by a scanned profile into the JSON object
     * understood by `core/turnvk`. Only the VK Teams marker is accepted: VK
     * disabled anonymous call joins, so a stale profile is rejected loudly
     * instead of silently failing at connect time.
     */
    private fun vkProfileSpec(vk: String): String {
        if (vk.equals(VkSpecCodec.TEAMS, ignoreCase = true)) {
            return VkSpecCodec.teamsJson()
        }
            throw IllegalStateException(
                "В профиле старая ссылка на звонок VK, а VK отключил анонимные звонки. " +
                    "Войдите в VK (вкладка «Настройки») или отсканируйте профиль заново с режимом VK Teams."
            )
    }

    /**
     * Resolves a VK spec into the JSON object understood by `core/turnvk`.
     * The settings blob carries only the [VkSpecCodec.STORED_TOKEN] placeholder;
     * the real token is read from the encrypted store at connect time.
     */
    private fun buildVkSpec(spec: VkSpecCodec.VkSpec): String {
        val token = if (spec.accessToken.isNotEmpty() && !spec.usesStoredToken) {
            spec.accessToken
        } else {
            VkTokenStore(context).load()
        }
        require(!token.isNullOrBlank()) {
            "VK: токен не найден — войдите в VK на вкладке «Настройки» или вставьте токен вручную"
        }
        return VkSpecCodec.tokenJson(token)
    }

    fun testFetchSummary(): Result<String> = runCatching {
        val raw = fetchCredentials()
        VkSpecCodec.parse(raw)?.let {
            return@runCatching "OK: VK по токену — звонок и TURN-учётки будут созданы при подключении"
        }
        if (raw.trim() == VkSpecCodec.teamsJson()) {
            return@runCatching "OK: VK Teams (анонимный гость) — звонок и TURN-учётки будут созданы при подключении"
        }
        if (raw.trimStart().startsWith("{")) {
            val payload = json.decodeFromString<NormalizedTurnPayload>(raw)
            "OK: ${payload.urls.size} адрес(ов) (${payload.urls.firstOrNull() ?: "-"})"
        } else {
            val lines = raw.lines().map { it.trim() }.filter { it.isNotEmpty() }
            "OK: ${lines.size} TURN URI (${lines.firstOrNull() ?: "-"})"
        }
    }

    private fun fetchFromContentProvider(authority: String, bootstrapDns: String): String {
        val uri = Uri.parse("content://$authority/credentials")
        val extras = Bundle().apply {
            if (bootstrapDns.isNotEmpty()) {
                putString("bootstrap_dns", bootstrapDns)
            }
        }
        runCatching {
            val res: Bundle? = context.contentResolver.call(uri, "get_credentials", null, extras)
            val credsJson = res?.getString("credentials_json")
            if (!credsJson.isNullOrBlank()) {
                return normalizeAnyJsonOrUri(credsJson)
            }
        }
        context.contentResolver.query(uri, null, null, null, null)?.use { cursor ->
            if (cursor.moveToFirst()) {
                val jsonIdx = cursor.getColumnIndex("credentials_json")
                if (jsonIdx >= 0) {
                    val jsonVal = cursor.getString(jsonIdx)
                    if (!jsonVal.isNullOrBlank()) {
                        return normalizeAnyJsonOrUri(jsonVal)
                    }
                }
                val uriIdx = cursor.getColumnIndex("turn_uri")
                if (uriIdx >= 0) {
                    val uriVal = cursor.getString(uriIdx)
                    if (!uriVal.isNullOrBlank()) {
                        return uriVal
                    }
                }
            }
        }
        error("Внешний провайдер '$authority' не вернул TURN-учётки")
    }

    private fun fetchFromHttpEndpoint(urlStr: String, bearerToken: String): String {
        val (code, body) = executeHttpRequest(urlStr, "GET", bearerToken)
        if (code == 405) {
            val (postCode, postBody) = executeHttpRequest(urlStr, "POST", bearerToken, """{"ttl":3600}""")
            if (postCode !in 200..299) {
                error("TURN endpoint HTTP $postCode (POST): ${postBody.take(120)}")
            }
            return normalizeAnyJsonOrUri(postBody)
        }
        if (code !in 200..299) {
            error("TURN endpoint HTTP $code: ${body.take(120)}")
        }
        return normalizeAnyJsonOrUri(body)
    }

    private fun executeHttpRequest(
        urlStr: String,
        method: String,
        bearerToken: String,
        jsonBody: String? = null
    ): Pair<Int, String> {
        val conn = (URL(urlStr).openConnection() as HttpURLConnection).apply {
            requestMethod = method
            connectTimeout = 6_000
            readTimeout = 6_000
            setRequestProperty("Accept", "application/json")
            if (bearerToken.isNotEmpty()) {
                setRequestProperty("Authorization", "Bearer $bearerToken")
            }
            if (jsonBody != null) {
                doOutput = true
                setRequestProperty("Content-Type", "application/json")
            }
        }
        try {
            if (jsonBody != null) {
                conn.outputStream.use { it.write(jsonBody.toByteArray(Charsets.UTF_8)) }
            }
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val body = stream?.bufferedReader()?.use { it.readText() } ?: ""
            return code to body
        } finally {
            conn.disconnect()
        }
    }

    private fun normalizeAnyJsonOrUri(raw: String): String {
        val trimmed = raw.trim()
        if (!trimmed.startsWith("{") && !trimmed.startsWith("[")) {
            return trimmed
        }
        if (trimmed.startsWith("[")) {
            val arr = json.parseToJsonElement(trimmed) as? JsonArray
                ?: error("Некорректный JSON-массив iceServers")
            return extractFromIceServersArray(arr, ttl = 3600)
        }
        val root = runCatching { json.parseToJsonElement(trimmed).jsonObject }.getOrElse {
            // Not a JSON object (for example a bare https:// URL or a plain
            // turn:// list pasted into the field). Hand it back untouched so
            // the TURN layer can parse it instead of dying on a JSON error.
            return trimmed
        }
        if (root.isEmpty()) {
            // "{}" is what VkSpecCodec.teamsJson() emits for the VK Teams
            // marker: an empty object behaves exactly like an empty field.
            return VkSpecCodec.teamsJson()
        }
        val iceServers = root["iceServers"] as? JsonArray
        if (iceServers != null) {
            val ttl = root["ttl"]?.jsonPrimitive?.intOrNull
                ?: root["ttl_sec"]?.jsonPrimitive?.intOrNull ?: 3600
            return extractFromIceServersArray(iceServers, ttl)
        }

        // Flat JSON object {"urls":[...], "username":"...", "password":"..."}.
        // urls may be an array or a single string, as many TURN APIs return.
        val flatUrls = when (val uEl = root["urls"]) {
            is JsonArray -> uEl.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
            is JsonPrimitive -> listOfNotNull(uEl.contentOrNull)
            else -> emptyList()
        }.map { it.trim() }.filter { it.isNotEmpty() }
        require(flatUrls.isNotEmpty()) {
            "В JSON нет адресов TURN (ключ \"urls\"). Пустое поле — это нормально: " +
                "тогда используется режим «VK Teams (авто)»."
        }
        val user = root["username"]?.jsonPrimitive?.contentOrNull ?: ""
        val pass = root["password"]?.jsonPrimitive?.contentOrNull
            ?: root["credential"]?.jsonPrimitive?.contentOrNull ?: ""
        val ttl = root["ttl_sec"]?.jsonPrimitive?.intOrNull ?: 3600
        return json.encodeToString(NormalizedTurnPayload(flatUrls, user, pass, ttl))
    }

    private fun extractFromIceServersArray(iceServers: JsonArray, ttl: Int): String {
        val urls = mutableListOf<String>()
        var username = ""
        var password = ""
        for (el in iceServers) {
            val obj = el as? JsonObject ?: continue
            val uEl = obj["urls"]
            val serverUrls = when (uEl) {
                is JsonArray -> uEl.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
                is JsonPrimitive -> listOfNotNull(uEl.contentOrNull)
                else -> emptyList()
            }.filter { it.startsWith("turn:", ignoreCase = true) || it.startsWith("turns:", ignoreCase = true) }

            if (serverUrls.isEmpty()) continue
            urls.addAll(serverUrls)
            if (username.isEmpty()) {
                username = obj["username"]?.jsonPrimitive?.contentOrNull ?: ""
            }
            if (password.isEmpty()) {
                password = obj["credential"]?.jsonPrimitive?.contentOrNull
                    ?: obj["password"]?.jsonPrimitive?.contentOrNull ?: ""
            }
        }
        require(urls.isNotEmpty()) { "В ответе iceServers не найдено адресов turn:/turns:" }
        return json.encodeToString(NormalizedTurnPayload(urls, username, password, ttl))
    }
}
