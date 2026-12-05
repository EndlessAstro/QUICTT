package com.endlessastro.quictt.ui

import android.Manifest
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.viewModels
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Apps
import androidx.compose.material.icons.rounded.ListAlt
import androidx.compose.material.icons.rounded.NetworkCheck
import androidx.compose.material.icons.rounded.Settings
import androidx.compose.material.icons.rounded.VpnKey
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Text
import androidx.compose.material3.TopAppBar
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import com.endlessastro.quictt.core.mobile.Mobile

class MainActivity : ComponentActivity() {

    private val viewModel: MainViewModel by viewModels()

    private val vpnPermissionLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == RESULT_OK) {
            viewModel.connect()
        } else {
            viewModel.showToast("Для работы туннеля необходимо разрешение VPN")
        }
    }

    private val notificationPermLauncher = registerForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { _ -> }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            notificationPermLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        }
        handleIncomingIntent(intent)

        setContent {
            QuicttTheme {
                QuicttMainScreen(
                    viewModel = viewModel,
                    onRequestConnect = { startConnectWithPermissionCheck() }
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        handleIncomingIntent(intent)
    }

    private fun handleIncomingIntent(intent: Intent?) {
        val data = intent?.dataString ?: return
        if (data.startsWith("quictt://")) {
            viewModel.importUri(data)
        }
    }

    private fun startConnectWithPermissionCheck() {
        val prepare = VpnService.prepare(this)
        if (prepare != null) {
            vpnPermissionLauncher.launch(prepare)
        } else {
            viewModel.connect()
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun QuicttMainScreen(
    viewModel: MainViewModel,
    onRequestConnect: () -> Unit
) {
    val profiles by viewModel.profiles.collectAsState()
    val settings by viewModel.settings.collectAsState()
    val runtime by viewModel.runtime.collectAsState()
    val logs by viewModel.logs.collectAsState()
    val apps by viewModel.installedApps.collectAsState()
    val turnTestStatus by viewModel.turnTestStatus.collectAsState()
    val dnsTestStatus by viewModel.dnsTestStatus.collectAsState()
    val toast by viewModel.toastMessage.collectAsState()

    var currentTab by remember { mutableIntStateOf(0) }
    val snackbarHostState = remember { SnackbarHostState() }

    LaunchedEffect(toast) {
        if (!toast.isNullOrBlank()) {
            snackbarHostState.showSnackbar(toast!!)
            viewModel.clearToast()
        }
    }

    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    val coreVer = remember { runCatching { Mobile.coreVersion() }.getOrDefault("0.1.0") }
                    Text("QUICTT v$coreVer", fontWeight = FontWeight.Bold)
                }
            )
        },
        snackbarHost = { SnackbarHost(snackbarHostState) },
        bottomBar = {
            NavigationBar {
                NavigationBarItem(
                    selected = currentTab == 0,
                    onClick = { currentTab = 0 },
                    icon = { Icon(Icons.Rounded.VpnKey, contentDescription = null) },
                    label = { Text("Туннель", maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                )
                NavigationBarItem(
                    selected = currentTab == 1,
                    onClick = { currentTab = 1 },
                    icon = { Icon(Icons.Rounded.ListAlt, contentDescription = null) },
                    label = { Text("Профили", maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                )
                NavigationBarItem(
                    selected = currentTab == 2,
                    onClick = { currentTab = 2 },
                    icon = { Icon(Icons.Rounded.NetworkCheck, contentDescription = null) },
                    label = { Text("Каналы", maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                )
                NavigationBarItem(
                    selected = currentTab == 3,
                    onClick = { currentTab = 3 },
                    icon = { Icon(Icons.Rounded.Apps, contentDescription = null) },
                    label = { Text("Обход", maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                )
                NavigationBarItem(
                    selected = currentTab == 4,
                    onClick = { currentTab = 4 },
                    icon = { Icon(Icons.Rounded.Settings, contentDescription = null) },
                    label = { Text("Настройки", maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis) }
                )
            }
        }
    ) { padding ->
        Box(
            modifier = Modifier
                .fillMaxSize()
                .padding(padding)
        ) {
            when (currentTab) {
                0 -> TunnelTab(
                    profiles = profiles,
                    settings = settings,
                    runtime = runtime,
                    onSelectProfile = viewModel::selectProfile,
                    onSelectBaseMode = viewModel::setBaseMode,
                    onToggleAutopilot = viewModel::setAutopilot,
                    onOpenTurnSettings = { currentTab = 4 },
                    onConnectClick = onRequestConnect,
                    onDisconnectClick = viewModel::disconnect
                )
                1 -> ProfilesTab(
                    profiles = profiles,
                    selectedProfileId = settings.selectedProfileId,
                    onImportUri = viewModel::importUri,
                    onSelectProfile = viewModel::selectProfile,
                    onDeleteProfile = viewModel::deleteProfile,
                    onMessage = viewModel::showToast
                )
                2 -> DiagnosticsTab(
                    runtime = runtime,
                    onProbeDirect = viewModel::probeDirect
                )
                3 -> SplitTunnelTab(
                    apps = apps,
                    settings = settings,
                    onToggleSplitTunnel = viewModel::setSplitTunnelEnabled,
                    onTogglePackage = viewModel::togglePackageExclusion
                )
                4 -> SettingsTab(
                    settings = settings,
                    logs = logs,
                    turnTestStatus = turnTestStatus,
                    dnsTestStatus = dnsTestStatus,
                    onSaveSettings = viewModel::saveAdvancedSettings,
                    onTestTurnProvider = viewModel::testTurnProvider,
                    onTestDnsPreset = viewModel::testDnsPreset,
                    onClearLogs = viewModel::clearLogs,
                    onMessage = viewModel::showToast
                )
            }
        }
    }
}
