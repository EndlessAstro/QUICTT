package com.endlessastro.quictt.vpn

import android.content.Context
import android.net.Uri
import android.os.Bundle
import com.endlessastro.quictt.core.mobile.TurnProvider
import com.endlessastro.quictt.data.AppRepository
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
 * Resolution order:
 * 1) Direct RFC 5766 / RFC 7065 URIs (turn:// or turn:host:port?transport=udp).
 * 2) User-configured HTTP/HTTPS JSON TURN / WebRTC iceServers endpoint.
 * 3) Optional external Android ContentProvider plugin authority (content://<authority>/credentials).
 */
class TurnProviderImpl(
    private val context: Context,
    private val repo: AppRepository
) : TurnProvider {

    private val json = Json { ignoreUnknownKeys = true }

    override fun fetchCredentials(): String {
        val settings = repo.settings.value

        val directUris = settings.turnUris.trim()
        if (directUris.isNotEmpty()) {
            return directUris
        }

        val httpUrl = settings.turnProviderUrl.trim()
        if (httpUrl.isNotEmpty()) {
            return fetchFromHttpEndpoint(httpUrl, settings.turnProviderToken.trim())
        }

        val authority = settings.externalTurnAuthority.trim()
        if (authority.isNotEmpty()) {
            val uri = Uri.parse("content://$authority/credentials")
            val extras = Bundle().apply {
                val dns = settings.resolvedBootstrapDnsIp()
                if (dns.isNotEmpty()) {
                    putString("bootstrap_dns", dns)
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

        error("TURN не настроен: укажите URI turn://, URL провайдера или ContentProvider в Настройках")
    }

    fun testFetchSummary(): Result<String> = runCatching {
        val raw = fetchCredentials()
        if (raw.trimStart().startsWith("{")) {
            val payload = json.decodeFromString<NormalizedTurnPayload>(raw)
            "OK: ${payload.urls.size} адрес(ов) (${payload.urls.firstOrNull() ?: "-"})"
        } else {
            val lines = raw.lines().map { it.trim() }.filter { it.isNotEmpty() }
            "OK: ${lines.size} TURN URI (${lines.firstOrNull() ?: "-"})"
        }
    }

    private fun fetchFromHttpEndpoint(urlStr: String, bearerToken: String): String {
        val conn = (URL(urlStr).openConnection() as HttpURLConnection).apply {
            requestMethod = "GET"
            connectTimeout = 6_000
            readTimeout = 6_000
            setRequestProperty("Accept", "application/json")
            if (bearerToken.isNotEmpty()) {
                setRequestProperty("Authorization", "Bearer $bearerToken")
            }
        }
        try {
            val code = conn.responseCode
            val stream = if (code in 200..299) conn.inputStream else conn.errorStream
            val body = stream?.bufferedReader()?.use { it.readText() } ?: ""
            if (code !in 200..299) {
                error("TURN endpoint HTTP $code: ${body.take(120)}")
            }
            return normalizeAnyJsonOrUri(body)
        } finally {
            conn.disconnect()
        }
    }

    private fun normalizeAnyJsonOrUri(raw: String): String {
        val trimmed = raw.trim()
        if (!trimmed.startsWith("{")) {
            return trimmed
        }
        val root = json.parseToJsonElement(trimmed).jsonObject
        // Standard WebRTC iceServers wrapper: {"iceServers":[{"urls":[...],"username":"...","credential":"..."}]}
        val iceServers = root["iceServers"] as? JsonArray
        if (iceServers != null) {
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
            val ttl = root["ttl"]?.jsonPrimitive?.intOrNull
                ?: root["ttl_sec"]?.jsonPrimitive?.intOrNull ?: 3600
            return json.encodeToString(NormalizedTurnPayload(urls, username, password, ttl))
        }

        // Flat JSON object {"urls":[...], "username":"...", "password":"..."}
        val flatUrls = (root["urls"] as? JsonArray)
            ?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }
            ?.filter { it.isNotBlank() }
            ?: emptyList()
        require(flatUrls.isNotEmpty()) { "JSON провайдера TURN не содержит массива urls" }
        val user = root["username"]?.jsonPrimitive?.contentOrNull ?: ""
        val pass = root["password"]?.jsonPrimitive?.contentOrNull
            ?: root["credential"]?.jsonPrimitive?.contentOrNull ?: ""
        val ttl = root["ttl_sec"]?.jsonPrimitive?.intOrNull ?: 3600
        return json.encodeToString(NormalizedTurnPayload(flatUrls, user, pass, ttl))
    }
}
