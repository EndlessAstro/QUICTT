package com.endlessastro.quictt.vpn

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.graphics.drawable.Icon
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.VpnService
import android.net.wifi.WifiInfo
import android.os.Build
import android.os.ParcelFileDescriptor
import android.os.PowerManager
import com.endlessastro.quictt.R
import com.endlessastro.quictt.core.mobile.Controller
import com.endlessastro.quictt.core.mobile.EventListener
import com.endlessastro.quictt.core.mobile.Mobile
import com.endlessastro.quictt.core.mobile.SocketProtector
import com.endlessastro.quictt.data.AppRepository
import com.endlessastro.quictt.data.AuthSummary
import com.endlessastro.quictt.data.EngineStats
import com.endlessastro.quictt.data.StreamDiag
import com.endlessastro.quictt.policy.PhysicalNetworkTracker
import com.endlessastro.quictt.policy.PhysicalTransport
import com.endlessastro.quictt.policy.TunRecoveryPolicy
import com.endlessastro.quictt.policy.WifiAutoPausePolicy
import com.endlessastro.quictt.policy.WifiPauseDecision
import com.endlessastro.quictt.ui.MainActivity
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.serialization.json.Json
import java.net.Inet4Address

class QuicttVpnService : VpnService() {

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val json = Json { ignoreUnknownKeys = true }
    private lateinit var repo: AppRepository
    private lateinit var tracker: PhysicalNetworkTracker
    private val tunRecovery = TunRecoveryPolicy()

    private var controller: Controller? = null
    private var tunPfd: ParcelFileDescriptor? = null
    private var statsJob: Job? = null
    private var connectJob: Job? = null
    private var networkCallbackRegistered = false
    private var screenReceiverRegistered = false
    private var lastConnectedUri: String? = null
    private var lastConnectedMode: String = "direct"

    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            val cm = getSystemService(ConnectivityManager::class.java) ?: return
            handleNetworkEvent(network, cm.getNetworkCapabilities(network), lost = false)
        }

        override fun onCapabilitiesChanged(network: Network, caps: NetworkCapabilities) {
            handleNetworkEvent(network, caps, lost = false)
        }

        override fun onLost(network: Network) {
            handleNetworkEvent(network, null, lost = true)
        }
    }

    private val screenReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            val off = intent?.action == Intent.ACTION_SCREEN_OFF
            controller?.setScreenOff(off)
            VpnRuntimeBus.appendLog(if (off) "[OS] screen off -> sleep liveness" else "[OS] screen on -> active liveness")
        }
    }

    override fun onCreate() {
        super.onCreate()
        repo = AppRepository(this)
        val settings = repo.settings.value
        tracker = PhysicalNetworkTracker(
            WifiAutoPausePolicy(
                trustedSsids = WifiAutoPausePolicy.parseSsidList(settings.trustedSsids),
                enabled = settings.wifiAutoPauseEnabled
            )
        )
        createNotificationChannel()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        when (intent?.action) {
            ACTION_DISCONNECT -> {
                disconnectAndStop()
                return START_NOT_STICKY
            }
            ACTION_SET_MODE -> {
                val mode = intent.getStringExtra(EXTRA_MODE) ?: return START_STICKY
                applyLiveMode(mode)
                return START_STICKY
            }
            ACTION_PROBE_DIRECT -> {
                runManualProbe()
                return START_STICKY
            }
            ACTION_CONNECT, null -> {
                val uri = intent?.getStringExtra(EXTRA_URI) ?: repo.selectedProfile()?.uri
                val mode = intent?.getStringExtra(EXTRA_MODE) ?: repo.settings.value.effectiveEngineMode()
                if (uri.isNullOrBlank()) {
                    VpnRuntimeBus.update { it.copy(lastError = "Профиль не выбран") }
                    stopSelf()
                    return START_NOT_STICKY
                }
                lastConnectedUri = uri
                lastConnectedMode = mode
                startForegroundCompat("Подключение туннеля QUICTT...")
                registerMonitors()
                connectTunnel(uri, mode)
                return START_STICKY
            }
            else -> return START_STICKY
        }
    }

    private fun connectTunnel(uri: String, mode: String) {
        connectJob?.cancel()
        connectJob = scope.launch {
            VpnRuntimeBus.update { it.copy(lastError = null, stats = it.stats.copy(state = "connecting")) }
            VpnRuntimeBus.appendLog("[VPN] connecting mode=$mode")

            try {
                tearDownSessionOnly()

                val ctrl = Mobile.newController(
                    object : EventListener {
                        override fun onStateChanged(state: String) {
                            VpnRuntimeBus.update { snap -> snap.copy(stats = snap.stats.copy(state = state)) }
                            updateNotification("QUICTT: $state")
                        }

                        override fun onLog(line: String) {
                            VpnRuntimeBus.appendLog(line)
                        }
                    },
                    object : SocketProtector {
                        override fun protect(fd: Int): Boolean = this@QuicttVpnService.protect(fd)
                    },
                    TurnProviderImpl(applicationContext, repo)
                )
                controller = ctrl

                val settings = repo.settings.value
                ctrl.configureRuntime(
                    settings.turnTransport,
                    settings.rtpPayloadType,
                    settings.turnStreams
                )
                ctrl.setBootstrapDNS(settings.resolvedBootstrapDnsIp())

                val pm = getSystemService(PowerManager::class.java)
                if (pm != null) {
                    ctrl.setScreenOff(!pm.isInteractive)
                }

                val authRaw = ctrl.connect(uri, mode)
                val auth = json.decodeFromString<AuthSummary>(authRaw)

                val pfd = buildTunInterface(auth)
                    ?: throw IllegalStateException("Не удалось создать TUN-интерфейс (нет прав VPN)")
                tunPfd = pfd
                ctrl.attachTun(pfd.fd, auth.mtu)

                tunRecovery.reset()
                VpnRuntimeBus.appendLog("[VPN] TUN established IP=${auth.assignedIp}/${auth.prefixLen} MTU=${auth.mtu}")
                updateNotification("Подключено · ${auth.assignedIp} (${mode.uppercase()})")
                startStatsLoop(ctrl)
            } catch (t: Throwable) {
                val msg = t.message ?: "Ошибка подключения"
                VpnRuntimeBus.appendLog("[ERR] $msg")
                VpnRuntimeBus.update {
                    it.copy(
                        lastError = msg,
                        stats = it.stats.copy(state = "error")
                    )
                }
                tearDownSessionOnly()
                updateNotification("Ошибка: $msg")
            }
        }
    }

    private fun buildTunInterface(auth: AuthSummary): ParcelFileDescriptor? {
        val builder = Builder()
            .setSession("QUICTT VPN")
            .setMtu(auth.mtu.coerceIn(1180, 1400))
            .addAddress(auth.assignedIp, auth.prefixLen.coerceIn(8, 32))
            .addRoute("0.0.0.0", 0)

        val settings = repo.settings.value
        val candidateDns = settings.resolvedDnsList(auth.dnsServers)
        var addedDns = 0
        for (dns in candidateDns) {
            val addr = runCatching { Inet4Address.getByName(dns) }.getOrNull()
            if (addr != null) {
                builder.addDnsServer(dns)
                addedDns++
            }
        }
        if (addedDns == 0) {
            builder.addDnsServer("1.1.1.1")
        }

        // Always exclude our own app so QUIC/TURN/DNS sockets never loop into TUN.
        runCatching { builder.addDisallowedApplication(packageName) }

        if (settings.splitTunnelEnabled && settings.excludedPackages.isNotEmpty()) {
            for (pkg in settings.excludedPackages) {
                if (pkg != packageName) {
                    runCatching { builder.addDisallowedApplication(pkg) }
                }
            }
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            builder.setMetered(false)
        }
        return builder.establish()
    }

    private fun applyLiveMode(mode: String) {
        scope.launch {
            val ctrl = controller ?: return@launch
            lastConnectedMode = mode
            runCatching {
                ctrl.setMode(mode)
                VpnRuntimeBus.appendLog("[MODE] switched to $mode")
            }.onFailure { err ->
                VpnRuntimeBus.appendLog("[MODE ERR] ${err.message}")
            }
        }
    }

    private fun runManualProbe() {
        scope.launch {
            val ctrl = controller
            if (ctrl == null) {
                VpnRuntimeBus.update { it.copy(lastProbeError = "Туннель не запущен") }
                return@launch
            }
            VpnRuntimeBus.appendLog("[PROBE] sending stateless 0x04 direct probe...")
            runCatching {
                ctrl.probeDirect(3000L)
            }.onSuccess { rtt ->
                VpnRuntimeBus.update { it.copy(lastProbeRttMs = rtt, lastProbeError = null) }
                VpnRuntimeBus.appendLog("[PROBE] 0x05 echo OK rtt=${rtt}ms")
            }.onFailure { err ->
                VpnRuntimeBus.update { it.copy(lastProbeError = err.message ?: "timeout") }
                VpnRuntimeBus.appendLog("[PROBE] direct unavailable: ${err.message}")
            }
        }
    }

    private fun startStatsLoop(ctrl: Controller) {
        statsJob?.cancel()
        statsJob = scope.launch {
            while (isActive) {
                runCatching {
                    val st = json.decodeFromString<EngineStats>(ctrl.statsJson())
                    val diag = json.decodeFromString<List<StreamDiag>>(ctrl.diagnosticsJson())
                    VpnRuntimeBus.update { it.copy(stats = st, diagnostics = diag) }
                    val txMb = st.txBytes / (1024 * 1024)
                    val rxMb = st.rxBytes / (1024 * 1024)
                    updateNotification("QUICTT · ${st.activeTransport.uppercase()} · TX ${txMb}MB / RX ${rxMb}MB")
                }
                delay(1_000L)
            }
        }
    }

    private fun handleNetworkEvent(network: Network, caps: NetworkCapabilities?, lost: Boolean) {
        val curSettings = repo.settings.value
        tracker.updateAutoPausePolicy(
            WifiAutoPausePolicy(
                trustedSsids = WifiAutoPausePolicy.parseSsidList(curSettings.trustedSsids),
                enabled = curSettings.wifiAutoPauseEnabled
            )
        )

        val transition = if (lost) {
            tracker.onLost(network.networkHandle)
        } else {
            if (caps == null || caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN).not()) {
                return
            }
            val transport = when {
                caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> PhysicalTransport.ETHERNET
                caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> PhysicalTransport.WIFI
                caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> PhysicalTransport.CELLULAR
                else -> PhysicalTransport.OTHER
            }
            val ssid = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                (caps.transportInfo as? WifiInfo)?.ssid
            } else {
                null
            }
            tracker.onCapabilitiesChanged(network.networkHandle, transport, ssid)
        }

        val snap = transition.snapshot
        VpnRuntimeBus.update {
            it.copy(
                physicalNetwork = if (snap.available) snap.transport.name.lowercase() else "offline",
                pausedOnTrustedWifi = transition.pauseDecision == WifiPauseDecision.PAUSED_ON_TRUSTED_WIFI
            )
        }

        if (transition.pauseDecision == WifiPauseDecision.PAUSED_ON_TRUSTED_WIFI) {
            if (controller != null) {
                VpnRuntimeBus.appendLog("[WIFI] trusted SSID connected -> auto-pausing tunnel")
                tearDownSessionOnly()
                VpnRuntimeBus.update { it.copy(stats = it.stats.copy(state = "paused")) }
                updateNotification("Пауза на домашнем Wi-Fi")
            }
            return
        }

        val savedUri = lastConnectedUri
        if (controller == null && snap.available && curSettings.wifiAutoPauseEnabled && savedUri != null &&
            VpnRuntimeBus.snapshot.value.pausedOnTrustedWifi.not()
        ) {
            VpnRuntimeBus.appendLog("[WIFI] left trusted Wi-Fi -> resuming tunnel")
            connectTunnel(savedUri, lastConnectedMode)
            return
        }

        if (transition.shouldNotifyEngine) {
            controller?.setNetworkState(snap.available, snap.transport.name.lowercase())
        }
    }

    private fun registerMonitors() {
        if (!networkCallbackRegistered) {
            val cm = getSystemService(ConnectivityManager::class.java)
            val req = NetworkRequest.Builder()
                .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
                .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
                .build()
            runCatching {
                cm?.registerNetworkCallback(req, networkCallback)
                networkCallbackRegistered = true
            }
        }
        if (!screenReceiverRegistered) {
            val filter = IntentFilter().apply {
                addAction(Intent.ACTION_SCREEN_ON)
                addAction(Intent.ACTION_SCREEN_OFF)
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                registerReceiver(screenReceiver, filter, RECEIVER_NOT_EXPORTED)
            } else {
                @Suppress("DEPRECATION")
                registerReceiver(screenReceiver, filter)
            }
            screenReceiverRegistered = true
        }
    }

    private fun unregisterMonitors() {
        if (networkCallbackRegistered) {
            runCatching {
                getSystemService(ConnectivityManager::class.java)?.unregisterNetworkCallback(networkCallback)
            }
            networkCallbackRegistered = false
        }
        if (screenReceiverRegistered) {
            runCatching { unregisterReceiver(screenReceiver) }
            screenReceiverRegistered = false
        }
    }

    private fun tearDownSessionOnly() {
        statsJob?.cancel()
        statsJob = null
        runCatching { controller?.stop() }
        controller = null
        runCatching { tunPfd?.close() }
        tunPfd = null
    }

    private fun disconnectAndStop() {
        connectJob?.cancel()
        connectJob = null
        lastConnectedUri = null
        unregisterMonitors()
        tearDownSessionOnly()
        VpnRuntimeBus.update {
            it.copy(
                stats = EngineStats(state = "stopped"),
                diagnostics = emptyList(),
                pausedOnTrustedWifi = false
            )
        }
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onRevoke() {
        disconnectAndStop()
        super.onRevoke()
    }

    override fun onDestroy() {
        disconnectAndStop()
        scope.cancel()
        super.onDestroy()
    }

    private fun createNotificationChannel() {
        val nm = getSystemService(NotificationManager::class.java) ?: return
        val ch = NotificationChannel(
            CHANNEL_ID,
            "QUICTT VPN Туннель",
            NotificationManager.IMPORTANCE_LOW
        )
        nm.createNotificationChannel(ch)
    }

    private fun buildNotification(text: String): Notification {
        val openIntent = PendingIntent.getActivity(
            this,
            0,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val stopIntent = PendingIntent.getService(
            this,
            1,
            Intent(this, QuicttVpnService::class.java).setAction(ACTION_DISCONNECT),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        return Notification.Builder(this, CHANNEL_ID)
            .setContentTitle("QUICTT VPN")
            .setContentText(text)
            .setSmallIcon(R.drawable.ic_qs_tile)
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(
                Notification.Action.Builder(
                    Icon.createWithResource(this, R.drawable.ic_qs_tile),
                    "Отключить",
                    stopIntent
                ).build()
            )
            .build()
    }

    private fun startForegroundCompat(text: String) {
        val notif = buildNotification(text)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(NOTIF_ID, notif, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(NOTIF_ID, notif)
        }
    }

    private fun updateNotification(text: String) {
        val nm = getSystemService(NotificationManager::class.java) ?: return
        nm.notify(NOTIF_ID, buildNotification(text))
    }

    companion object {
        const val ACTION_CONNECT = "com.endlessastro.quictt.ACTION_CONNECT"
        const val ACTION_DISCONNECT = "com.endlessastro.quictt.ACTION_DISCONNECT"
        const val ACTION_SET_MODE = "com.endlessastro.quictt.ACTION_SET_MODE"
        const val ACTION_PROBE_DIRECT = "com.endlessastro.quictt.ACTION_PROBE_DIRECT"
        const val EXTRA_URI = "extra_uri"
        const val EXTRA_MODE = "extra_mode"

        private const val CHANNEL_ID = "quictt_vpn_channel"
        private const val NOTIF_ID = 4701
    }
}
