package com.endlessastro.quictt.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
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
    onSaveSettings: (turnUris: String, externalAuthority: String, wifiAutoPause: Boolean, trustedSsids: String) -> Unit,
    onClearLogs: () -> Unit,
    onMessage: (String) -> Unit
) {
    val clipboard = LocalClipboardManager.current
    var turnUris by remember { mutableStateOf(settings.turnUris) }
    var authority by remember { mutableStateOf(settings.externalTurnAuthority) }
    var wifiPause by remember { mutableStateOf(settings.wifiAutoPauseEnabled) }
    var ssids by remember { mutableStateOf(settings.trustedSsids) }

    LaunchedEffect(settings) {
        turnUris = settings.turnUris
        authority = settings.externalTurnAuthority
        wifiPause = settings.wifiAutoPauseEnabled
        ssids = settings.trustedSsids
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Text("Провайдер TURN-релеев (RFC 5766)", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)

                OutlinedTextField(
                    value = turnUris,
                    onValueChange = { turnUris = it },
                    label = { Text("Адреса turn:// (по одному в строке)") },
                    placeholder = { Text("turn://user:pass@203.0.113.10:3478") },
                    minLines = 2,
                    maxLines = 4,
                    modifier = Modifier.fillMaxWidth()
                )

                OutlinedTextField(
                    value = authority,
                    onValueChange = { authority = it },
                    label = { Text("Внешний ContentProvider (опционально)") },
                    placeholder = { Text("com.example.turnprovider") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth()
                )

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
                    Switch(checked = wifiPause, onCheckedChange = { wifiPause = it })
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

                Button(
                    onClick = { onSaveSettings(turnUris, authority, wifiPause, ssids) },
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Text("Сохранить параметры")
                }
            }
        }

        Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text("Журнал ядра", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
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

                LazyColumn(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 120.dp, max = 260.dp)
                ) {
                    items(logs.asReversed()) { line ->
                        Text(
                            text = line,
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.labelSmall,
                            modifier = Modifier.padding(vertical = 2.dp)
                        )
                    }
                }
            }
        }
    }
}
