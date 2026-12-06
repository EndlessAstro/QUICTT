package com.endlessastro.quictt.policy

enum class TurnSourceKind {
    EMPTY,
    DIRECT_URIS,
    INLINE_JSON,
    HTTP_ENDPOINT,
    CONTENT_PROVIDER,
    UNKNOWN
}

data class ParsedTurnSource(
    val kind: TurnSourceKind,
    val normalized: String,
    val summary: String
)

/**
 * Pure-Kotlin auto-detector and normalizer for unified TURN source inputs:
 * - RFC 5766 / 7065 URIs (`turn://...`, `turns://...`, `turn:host:port?transport=...`)
 * - Shorthand `host:port:user:pass` -> `turn://user:pass@host:port`
 * - Inline WebRTC `iceServers` or flat `urls` JSON (`{...}` / `[...]`)
 * - HTTP/HTTPS JSON endpoint (`http://...`, `https://...`)
 * - External Android ContentProvider (`content://<authority>/credentials`)
 */
object TurnSourceParser {

    fun parse(raw: String): ParsedTurnSource {
        val trimmed = raw.trim()
        // "{}" is the VK Teams marker emitted by VkSpecCodec.teamsJson(): it
        // carries no TURN payload, so treat it exactly like an empty field
        // instead of reporting "ready WebRTC JSON".
        if (trimmed.isEmpty() || trimmed == "{}" || trimmed == "[]") {
            return ParsedTurnSource(
                kind = TurnSourceKind.EMPTY,
                normalized = "",
                summary = "Укажите turn://..., https://... (JSON), готовый iceServers JSON или content://..."
            )
        }

        if (trimmed.startsWith("{") || trimmed.startsWith("[")) {
            return ParsedTurnSource(
                kind = TurnSourceKind.INLINE_JSON,
                normalized = trimmed,
                summary = "Готовый WebRTC JSON (iceServers / urls)"
            )
        }

        val lower = trimmed.lowercase()
        if (lower.startsWith("http://") || lower.startsWith("https://")) {
            return ParsedTurnSource(
                kind = TurnSourceKind.HTTP_ENDPOINT,
                normalized = trimmed,
                summary = "HTTP/HTTPS JSON-провайдер (iceServers)"
            )
        }

        if (lower.startsWith("content://")) {
            val rest = trimmed.substring("content://".length).trimStart('/')
            val authority = rest.substringBefore('/').substringBefore('?').trim()
            if (authority.isEmpty()) {
                return ParsedTurnSource(
                    kind = TurnSourceKind.UNKNOWN,
                    normalized = "",
                    summary = "Укажите authority после content:// (например, content://org.example.provider/credentials)"
                )
            }
            return ParsedTurnSource(
                kind = TurnSourceKind.CONTENT_PROVIDER,
                normalized = authority,
                summary = "Плагин ContentProvider ($authority)"
            )
        }

        val entries = trimmed.split('\n', '\r', ';', ',')
            .map { it.trim() }
            .filter { it.isNotEmpty() }

        val validUris = mutableListOf<String>()
        var allRecognized = entries.isNotEmpty()
        for (entry in entries) {
            val normalizedUri = normalizeSingleTurnEntry(entry)
            if (normalizedUri != null) {
                validUris.add(normalizedUri)
            } else {
                allRecognized = false
                break
            }
        }

        if (allRecognized && validUris.isNotEmpty()) {
            return ParsedTurnSource(
                kind = TurnSourceKind.DIRECT_URIS,
                normalized = validUris.joinToString("\n"),
                summary = "Прямой TURN (RFC 5766) · ${validUris.size} адрес(ов)"
            )
        }

        return ParsedTurnSource(
            kind = TurnSourceKind.UNKNOWN,
            normalized = "",
            summary = "Нераспознанный формат: вставьте turn://..., https://... (JSON), готовый iceServers JSON или content://..."
        )
    }

    private fun normalizeSingleTurnEntry(entry: String): String? {
        val lower = entry.lowercase()
        if (lower.startsWith("turn://") ||
            lower.startsWith("turns://") ||
            lower.startsWith("turn:") ||
            lower.startsWith("turns:")
        ) {
            return entry
        }

        val parts = entry.split(':', limit = 4)
        if (parts.size == 4) {
            val host = parts[0].trim()
            val port = parts[1].trim().toIntOrNull()
            val user = parts[2].trim()
            val pass = parts[3].trim()
            if (host.isNotEmpty() && port != null && port in 1..65535 && user.isNotEmpty() && pass.isNotEmpty()) {
                return "turn://$user:$pass@$host:$port"
            }
        }
        return null
    }
}
