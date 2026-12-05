package com.endlessastro.quictt.vk

import android.content.Context
import androidx.security.crypto.EncryptedSharedPreferences
import androidx.security.crypto.MasterKey

/**
 * Stores the user's own VK access token outside the regular settings blob so it
 * never lands in logs, QR codes or exported profiles. Uses EncryptedSharedPreferences
 * (Android Keystore) with a private-preferences fallback for devices where the
 * keystore is unavailable.
 */
class VkTokenStore(context: Context) {
    private val appContext = context.applicationContext

    private val prefs by lazy {
        runCatching {
            val masterKey = MasterKey.Builder(appContext)
                .setKeyScheme(MasterKey.KeyScheme.AES256_GCM)
                .build()
            EncryptedSharedPreferences.create(
                appContext,
                ENCRYPTED_FILE,
                masterKey,
                EncryptedSharedPreferences.PrefKeyEncryptionScheme.AES256_SIV,
                EncryptedSharedPreferences.PrefValueEncryptionScheme.AES256_GCM
            )
        }.getOrElse {
            appContext.getSharedPreferences(FALLBACK_FILE, Context.MODE_PRIVATE)
        }
    }

    fun save(token: String) {
        val trimmed = token.trim()
        if (trimmed.isNotEmpty()) {
            prefs.edit().putString(KEY_TOKEN, trimmed).apply()
        }
    }

    fun load(): String? = prefs.getString(KEY_TOKEN, null)?.trim()?.takeIf { it.isNotEmpty() }

    fun clear() {
        prefs.edit().remove(KEY_TOKEN).apply()
    }

    fun hasToken(): Boolean = load() != null

    companion object {
        private const val ENCRYPTED_FILE = "quictt_vk_secure"
        private const val FALLBACK_FILE = "quictt_vk_fallback"
        private const val KEY_TOKEN = "vk_access_token"
    }
}
