package com.endlessastro.quictt.vpn

import android.content.Context
import android.net.Uri
import android.os.Bundle
import com.endlessastro.quictt.core.mobile.TurnProvider
import com.endlessastro.quictt.data.AppRepository

/**
 * Clean RFC 5766 TURN credential provider bridge.
 * Supports:
 * 1) Standard turn:// / turns:// URIs configured directly by the user.
 * 2) Optional external Android ContentProvider plugin authority exposing
 *    content://<authority>/credentials without embedding proprietary scrapers in core.
 */
class TurnProviderImpl(
    private val context: Context,
    private val repo: AppRepository
) : TurnProvider {

    override fun fetchCredentials(): String {
        val settings = repo.settings.value
        val directUris = settings.turnUris.trim()
        if (directUris.isNotEmpty()) {
            return directUris
        }

        val authority = settings.externalTurnAuthority.trim()
        if (authority.isNotEmpty()) {
            val uri = Uri.parse("content://$authority/credentials")
            runCatching {
                val res: Bundle? = context.contentResolver.call(uri, "get_credentials", null, null)
                val json = res?.getString("credentials_json")
                if (!json.isNullOrBlank()) {
                    return json
                }
            }
            context.contentResolver.query(uri, null, null, null, null)?.use { cursor ->
                if (cursor.moveToFirst()) {
                    val jsonIdx = cursor.getColumnIndex("credentials_json")
                    if (jsonIdx >= 0) {
                        val jsonVal = cursor.getString(jsonIdx)
                        if (!jsonVal.isNullOrBlank()) {
                            return jsonVal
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
            error("External TURN provider '$authority' returned no credentials")
        }

        error("TURN mode requires turn:// URIs or an external TURN provider in Settings")
    }
}
