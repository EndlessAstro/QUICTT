package com.endlessastro.quictt.ui

import android.app.Application
import android.content.Intent
import androidx.core.content.ContextCompat
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.endlessastro.quictt.data.AppRepository
import com.endlessastro.quictt.data.AppSettings
import com.endlessastro.quictt.data.InstalledAppItem
import com.endlessastro.quictt.data.SavedProfile
import com.endlessastro.quictt.vpn.QuicttVpnService
import com.endlessastro.quictt.vpn.TurnProviderImpl
import com.endlessastro.quictt.vpn.VpnRuntimeBus
import com.endlessastro.quictt.vpn.VpnRuntimeSnapshot
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress

class MainViewModel(application: Application) : AndroidViewModel(application) {
    private val repo = AppRepository(application)

    val profiles: StateFlow<List<SavedProfile>> = repo.profiles
    val settings: StateFlow<AppSettings> = repo.settings
    val runtime: StateFlow<VpnRuntimeSnapshot> = VpnRuntimeBus.snapshot
    val logs: StateFlow<List<String>> = VpnRuntimeBus.logs

    private val _installedApps = MutableStateFlow<List<InstalledAppItem>>(emptyList())
    val installedApps: StateFlow<List<InstalledAppItem>> = _installedApps.asStateFlow()

    private val _toastMessage = MutableStateFlow<String?>(null)
    val toastMessage: StateFlow<String?> = _toastMessage.asStateFlow()

    private val _turnTestStatus = MutableStateFlow<String?>(null)
    val turnTestStatus: StateFlow<String?> = _turnTestStatus.asStateFlow()

    private val _dnsTestStatus = MutableStateFlow<String?>(null)
    val dnsTestStatus: StateFlow<String?> = _dnsTestStatus.asStateFlow()

    init {
        refreshInstalledApps()
    }

    fun refreshInstalledApps() {
        viewModelScope.launch(Dispatchers.IO) {
            _installedApps.value = repo.loadInstalledApps()
        }
    }

    fun clearToast() {
        _toastMessage.value = null
    }

    fun showToast(msg: String) {
        _toastMessage.value = msg
    }

    fun importUri(uri: String) {
        repo.importProfileUri(uri)
            .onSuccess { prof ->
                _toastMessage.value = "Профиль «${prof.name}» добавлен"
            }
            .onFailure { err ->
                _toastMessage.value = "Ошибка ссылки: ${err.message}"
            }
    }

    fun selectProfile(id: String) {
        repo.selectProfile(id)
    }

    fun deleteProfile(id: String) {
        repo.deleteProfile(id)
        _toastMessage.value = "Профиль удалён"
    }

    fun setBaseMode(mode: String) {
        repo.updateSettings { it.copy(selectedMode = mode) }
        if (!settings.value.autopilotEnabled && isRunning()) {
            sendModeIntent(mode)
        }
    }

    fun setAutopilot(enabled: Boolean) {
        repo.updateSettings { it.copy(autopilotEnabled = enabled) }
        if (isRunning()) {
            sendModeIntent(if (enabled) "auto" else settings.value.selectedMode)
        }
    }

    fun togglePackageExclusion(packageName: String) {
        repo.updateSettings { cur ->
            val next = cur.excludedPackages.toMutableSet()
            if (packageName in next) next.remove(packageName) else next.add(packageName)
            cur.copy(excludedPackages = next)
        }
    }

    fun setSplitTunnelEnabled(enabled: Boolean) {
        repo.updateSettings { it.copy(splitTunnelEnabled = enabled) }
    }

    fun saveAdvancedSettings(
        turnUris: String,
        turnProviderUrl: String,
        turnProviderToken: String,
        externalAuthority: String,
        turnTransport: String,
        rtpPayloadType: Int,
        turnStreams: Int,
        bootstrapDnsPreset: String,
        dnsPreset: String,
        wifiAutoPause: Boolean,
        trustedSsids: String
    ) {
        repo.updateSettings {
            it.copy(
                turnUris = turnUris.trim(),
                turnProviderUrl = turnProviderUrl.trim(),
                turnProviderToken = turnProviderToken.trim(),
                externalTurnAuthority = externalAuthority.trim(),
                turnTransport = turnTransport,
                rtpPayloadType = rtpPayloadType,
                turnStreams = turnStreams.coerceIn(1, 12),
                bootstrapDnsPreset = bootstrapDnsPreset,
                dnsPreset = dnsPreset,
                wifiAutoPauseEnabled = wifiAutoPause,
                trustedSsids = trustedSsids.trim()
            )
        }
        _turnTestStatus.value = null
        _toastMessage.value = "Настройки сохранены"
    }

    fun testDnsPreset(preset: String) {
        val targetIp = when (preset) {
            "cloudflare" -> "1.1.1.1"
            "yandex" -> "77.88.8.8"
            "google" -> "8.8.8.8"
            "adguard" -> "94.140.14.14"
            else -> "1.1.1.1"
        }
        _dnsTestStatus.value = "Проверка UDP :53 -> $targetIp..."
        viewModelScope.launch(Dispatchers.IO) {
            val res = runCatching {
                val query = byteArrayOf(
                    0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
                    0x07, 'e'.code.toByte(), 'x'.code.toByte(), 'a'.code.toByte(), 'm'.code.toByte(), 'p'.code.toByte(), 'l'.code.toByte(), 'e'.code.toByte(),
                    0x03, 'o'.code.toByte(), 'r'.code.toByte(), 'g'.code.toByte(), 0x00,
                    0x00, 0x01, 0x00, 0x01
                )
                val t0 = System.currentTimeMillis()
                DatagramSocket().use { sock ->
                    sock.soTimeout = 3000
                    val addr = InetAddress.getByName(targetIp)
                    sock.send(DatagramPacket(query, query.size, addr, 53))
                    val buf = ByteArray(512)
                    val resp = DatagramPacket(buf, buf.size)
                    sock.receive(resp)
                    val dt = (System.currentTimeMillis() - t0).coerceAtLeast(1L)
                    "OK: $targetIp ответил за ${dt}мс (${resp.length}B)"
                }
            }
            _dnsTestStatus.value = res.getOrElse { "Ошибка DNS ($targetIp): ${it.message}" }
        }
    }

    fun testTurnProvider(
        turnUris: String,
        turnProviderUrl: String,
        turnProviderToken: String,
        externalAuthority: String
    ) {
        repo.updateSettings {
            it.copy(
                turnUris = turnUris.trim(),
                turnProviderUrl = turnProviderUrl.trim(),
                turnProviderToken = turnProviderToken.trim(),
                externalTurnAuthority = externalAuthority.trim()
            )
        }
        _turnTestStatus.value = "Проверка..."
        viewModelScope.launch(Dispatchers.IO) {
            val ctx = getApplication<Application>()
            val res = TurnProviderImpl(ctx, repo).testFetchSummary()
            _turnTestStatus.value = res.fold(
                onSuccess = { it },
                onFailure = { "Ошибка: ${it.message ?: "сбой получения"}" }
            )
        }
    }

    fun connect() {
        val ctx = getApplication<Application>()
        val prof = repo.selectedProfile()
        if (prof == null) {
            _toastMessage.value = "Сначала добавьте профиль quictt:// во вкладке «Профили»"
            return
        }
        val curSettings = repo.settings.value
        if (curSettings.effectiveEngineMode() == "turn" && !curSettings.hasTurnConfigured()) {
            _toastMessage.value = "Для режима TURN настройте сервер или провайдер во вкладке «Настройки»"
            return
        }
        val intent = Intent(ctx, QuicttVpnService::class.java).apply {
            action = QuicttVpnService.ACTION_CONNECT
            putExtra(QuicttVpnService.EXTRA_URI, prof.uri)
            putExtra(QuicttVpnService.EXTRA_MODE, curSettings.effectiveEngineMode())
        }
        ContextCompat.startForegroundService(ctx, intent)
    }

    fun disconnect() {
        val ctx = getApplication<Application>()
        ctx.startService(Intent(ctx, QuicttVpnService::class.java).setAction(QuicttVpnService.ACTION_DISCONNECT))
    }

    fun probeDirect() {
        val ctx = getApplication<Application>()
        ctx.startService(Intent(ctx, QuicttVpnService::class.java).setAction(QuicttVpnService.ACTION_PROBE_DIRECT))
    }

    fun clearLogs() {
        VpnRuntimeBus.clearLogs()
    }

    private fun isRunning(): Boolean {
        val st = runtime.value.stats.state
        return st == "connected" || st == "connecting" || st == "reconnecting"
    }

    private fun sendModeIntent(mode: String) {
        val ctx = getApplication<Application>()
        val intent = Intent(ctx, QuicttVpnService::class.java).apply {
            action = QuicttVpnService.ACTION_SET_MODE
            putExtra(QuicttVpnService.EXTRA_MODE, mode)
        }
        ctx.startService(intent)
    }
}
