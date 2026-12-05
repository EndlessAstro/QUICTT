package com.endlessastro.quictt.data

import android.content.Context
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import com.endlessastro.quictt.policy.ProfileUriParser
import com.endlessastro.quictt.vk.VkSpecCodec
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.util.UUID

class AppRepository(context: Context) {
    private val appContext = context.applicationContext
    private val prefs = appContext.getSharedPreferences("quictt_prefs", Context.MODE_PRIVATE)
    private val json = Json {
        ignoreUnknownKeys = true
        encodeDefaults = true
    }

    private val _profiles = MutableStateFlow(loadProfiles())
    val profiles: StateFlow<List<SavedProfile>> = _profiles.asStateFlow()

    private val _settings = MutableStateFlow(loadSettings())
    val settings: StateFlow<AppSettings> = _settings.asStateFlow()

    private fun loadProfiles(): List<SavedProfile> {
        val raw = prefs.getString(KEY_PROFILES, null) ?: return emptyList()
        return runCatching { json.decodeFromString<List<SavedProfile>>(raw) }.getOrDefault(emptyList())
    }

    private fun loadSettings(): AppSettings {
        val raw = prefs.getString(KEY_SETTINGS, null) ?: return AppSettings()
        return runCatching { json.decodeFromString<AppSettings>(raw) }.getOrDefault(AppSettings())
    }

    fun importProfileUri(rawUri: String): Result<SavedProfile> {
        val trimmed = rawUri.trim()
        return ProfileUriParser.decode(trimmed).map { prof ->
            val current = _profiles.value.toMutableList()
            // 1 key = 1 profile: deduplicate by exact URI or matching server endpoint + token.
            val existingIdx = current.indexOfFirst { cur ->
                cur.uri == trimmed || cur.parsed().getOrNull()?.let { prev ->
                    prev.host == prof.host && prev.port == prof.port && prev.token == prof.token
                } == true
            }
            val record = if (existingIdx >= 0) {
                current[existingIdx].copy(
                    uri = trimmed,
                    name = prof.name.ifBlank { prof.host },
                    host = prof.host,
                    port = prof.port,
                    defaultMode = prof.mode,
                    mtu = prof.mtu,
                    turnStreams = prof.turnStreams
                ).also { current[existingIdx] = it }
            } else {
                SavedProfile(
                    id = UUID.randomUUID().toString(),
                    uri = trimmed,
                    name = prof.name.ifBlank { prof.host },
                    host = prof.host,
                    port = prof.port,
                    defaultMode = prof.mode,
                    mtu = prof.mtu,
                    turnStreams = prof.turnStreams
                ).also { current.add(0, it) }
            }
            saveProfiles(current)
            val vk = prof.vk.trim()
            updateSettings { cur ->
                var next = cur
                if (cur.selectedProfileId == null) {
                    next = next.copy(selectedProfileId = record.id)
                }
                // A profile provisioned by the router may carry VK call hashes.
                // The engine reads the TURN source from settings, so mirror the
                // profile's VK list there or scanning the QR would be a no-op.
                if (vk.isNotEmpty()) {
                    next = next.copy(turnSource = VkSpecCodec.linkJson(vk))
                }
                next
            }
            record
        }
    }

    fun selectProfile(profileId: String) {
        val vk = _profiles.value.firstOrNull { it.id == profileId }
            ?.parsed()?.getOrNull()?.vk?.trim().orEmpty()
        updateSettings { cur ->
            var next = cur.copy(selectedProfileId = profileId)
            val curIsVk = VkSpecCodec.parse(cur.turnSource) != null
            if (vk.isNotEmpty() && (cur.turnSource.isBlank() || curIsVk)) {
                next = next.copy(turnSource = VkSpecCodec.linkJson(vk))
            }
            next
        }
    }

    fun deleteProfile(profileId: String) {
        val next = _profiles.value.filterNot { it.id == profileId }
        saveProfiles(next)
        if (_settings.value.selectedProfileId == profileId) {
            updateSettings { it.copy(selectedProfileId = next.firstOrNull()?.id) }
        }
    }

    fun selectedProfile(): SavedProfile? {
        val sel = _settings.value.selectedProfileId
        return _profiles.value.firstOrNull { it.id == sel } ?: _profiles.value.firstOrNull()
    }

    fun updateSettings(transform: (AppSettings) -> AppSettings) {
        val next = transform(_settings.value)
        _settings.value = next
        prefs.edit().putString(KEY_SETTINGS, json.encodeToString(next)).apply()
    }

    private fun saveProfiles(list: List<SavedProfile>) {
        _profiles.value = list
        prefs.edit().putString(KEY_PROFILES, json.encodeToString(list)).apply()
    }

    fun loadInstalledApps(): List<InstalledAppItem> {
        val pm = appContext.packageManager
        val selfPkg = appContext.packageName
        return pm.getInstalledApplications(PackageManager.GET_META_DATA)
            .asSequence()
            .filter { it.packageName != selfPkg }
            .map { info ->
                InstalledAppItem(
                    packageName = info.packageName,
                    label = pm.getApplicationLabel(info).toString(),
                    isSystem = (info.flags and ApplicationInfo.FLAG_SYSTEM) != 0
                )
            }
            .sortedWith(compareBy<InstalledAppItem> { it.isSystem }.thenBy { it.label.lowercase() })
            .toList()
    }

    companion object {
        private const val KEY_PROFILES = "profiles_json"
        private const val KEY_SETTINGS = "settings_json"
    }
}
