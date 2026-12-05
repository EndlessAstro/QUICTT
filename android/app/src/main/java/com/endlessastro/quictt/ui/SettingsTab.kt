package com.endlessastro.quictt.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.endlessastro.quictt.data.AppSettings

@Composable
fun SettingsTab(
    settings: AppSettings,
    logs: List<String>,
    turnTestStatus: String?,
    onSaveSettings: (
        turnUris: String,
        turnProviderUrl: String,
        turnProviderToken: String,
        externalAuthority: String,
        wifiAutoPause: Boolean,
        trustedSsids: String
    ) -> Unit,
    onTestTurnProvider: (
        turnUris: String,
        turnProviderUrl: String,
        turnProviderToken: String,
        externalAuthority: String
    ) -> Unit,
    onClearLogs: () -> Unit,
    onMessage: (String) -> Unit
) {
    val clipboard = LocalClipboardManager.current
    var turnUris by remember { mutableStateOf(settings.turnUris) }
    var turnProviderUrl by remember { mutableStateOf(settings.turnProviderUrl) }
    var turnProviderToken by remember { mutableStateOf(settings.turnProviderToken) }
    var authority by remember { mutableStateOf(settings.externalTurnAuthority) }
    var wifiPause by remember { mutableStateOf(settings.wifiAutoPauseEnabled) }
    var ssids by remember { mutableStateOf(settings.trustedSsids) }

    LaunchedEffect(settings) {
        turnUris = settings.turnUris
        turnProviderUrl = settings.turnProviderUrl
        turnProviderToken = settings.turnProviderToken
        authority = settings.externalTurnAuthority
        wifiPause = settings.wifiAutoPauseEnabled
        ssids = settings.trustedSsids
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "Провайдер TURN-релеев (RFC 5766 / WebRTC ICE)",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold
                    )

                    OutlinedTextField(
                        value = turnUris,
                        onValueChange = { turnUris = it },
                        label = { Text("Прямые адреса turn:// или turn: (по одному в строке)") },
                        placeholder = { Text("turn://user:pass@203.0.113.10:3478") },
                        minLines = 2,
                        maxLines = 4,
                        modifier = Modifier.fillMaxWidth()
                    )

                    OutlinedTextField(
                        value = turnProviderUrl,
                        onValueChange = { turnProviderUrl = it },
                        label = { Text("HTTP/HTTPS JSON эндпоинт TURN (iceServers / urls)") },
                        placeholder = { Text("https://example.org/api/turn-credentials") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )

                    if (turnProviderUrl.isNotBlank()) {
                        OutlinedTextField(
                            value = turnProviderToken,
                            onValueChange = { turnProviderToken = it },
                            label = { Text("Bearer-токен для HTTP провайдера (если нужен)") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                    }

                    OutlinedTextField(
                        value = authority,
                        onValueChange = { authority = it },
                        label = { Text("Внешний Android ContentProvider (опционально)") },
                        placeholder = { Text("com.example.turnprovider") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )

                    turnTestStatus?.let { status ->
                        Text(
                            text = status,
                            color = if (status.startsWith("OK")) AccentEmerald else MaterialTheme.colorScheme.onSurfaceVariant,
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.bodySmall
                        )
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                        OutlinedButton(
                            onClick = { onTestTurnProvider(turnUris, turnProviderUrl, turnProviderToken, authority) },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("Проверить TURN", maxLines = 1)
                        }
                        Button(
                            onClick = {
                                onSaveSettings(turnUris, turnProviderUrl, turnProviderToken, authority, wifiPause, ssids)
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("Сохранить", maxLines = 1)
                        }
                    }
                }
            }
        }

        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("Автопауза на доверенном Wi-Fi", fontWeight = FontWeight.Medium)
                            Text(
                                "Приостанавливать VPN на домашней сети, чтобы не замыкать трафик через роутер.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }
                        Switch(checked = wifiPause, onCheckedChange = {
                            wifiPause = it
                            onSaveSettings(turnUris, turnProviderUrl, turnProviderToken, authority, it, ssids)
                        })
                    }

                    if (wifiPause) {
                        OutlinedTextField(
                            value = ssids,
                            onValueChange = { ssids = it },
                            label = { Text("Имена Wi-Fi (SSID через запятую)") },
                            placeholder = { Text("HomeRouter_5G, HomeRouter") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                    }
                }
            }
        }

        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(16.dp),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text("Журнал ядра (${logs.size})", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(onClick = {
                            clipboard.setText(AnnotatedString(logs.joinToString("\n")))
                            onMessage("Журнал скопирован")
                        }) {
                            Text("Копировать")
                        }
                        OutlinedButton(onClick = onClearLogs) {
                            Text("Очистить")
                        }
                    }
                }
            }
        }

        items(logs.asReversed()) { line ->
            Text(
                text = line,
                fontFamily = FontFamily.Monospace,
                style = MaterialTheme.typography.labelSmall,
                modifier = Modifier.padding(horizontal = 4.dp, vertical = 1.dp)
            )
        }
    }
}
