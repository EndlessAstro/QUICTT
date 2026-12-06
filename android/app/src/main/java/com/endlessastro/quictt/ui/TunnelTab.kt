package com.endlessastro.quictt.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.PowerSettingsNew
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.ExposedDropdownMenuBox
import androidx.compose.material3.ExposedDropdownMenuDefaults
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.MenuAnchorType
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.endlessastro.quictt.data.AppSettings
import com.endlessastro.quictt.data.SavedProfile
import com.endlessastro.quictt.vpn.VpnRuntimeSnapshot
import java.util.Locale

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun TunnelTab(
    profiles: List<SavedProfile>,
    settings: AppSettings,
    runtime: VpnRuntimeSnapshot,
    onSelectProfile: (String) -> Unit,
    onSelectBaseMode: (String) -> Unit,
    onToggleAutopilot: (Boolean) -> Unit,
    onOpenTurnSettings: () -> Unit,
    onConnectClick: () -> Unit,
    onDisconnectClick: () -> Unit
) {
    val selected = profiles.firstOrNull { it.id == settings.selectedProfileId } ?: profiles.firstOrNull()
    val state = runtime.stats.state
    val isActive = state == "connected" || state == "connecting" || state == "reconnecting"
    // A "vkteams" profile mints its own call, so TURN needs no manual setup.
    val profileVkTeams = selected?.parsed()?.getOrNull()?.vk?.equals("vkteams", ignoreCase = true) == true
    val needsTurnWarning = (settings.autopilotEnabled || settings.selectedMode == "turn") &&
        !settings.hasTurnConfigured() && !profileVkTeams

    var dropdownExpanded by remember { mutableStateOf(false) }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(16.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp)
    ) {
        Card(
            colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
            shape = RoundedCornerShape(20.dp),
            modifier = Modifier.fillMaxWidth()
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(20.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(12.dp)
            ) {
                val statusLabel = when {
                    runtime.pausedOnTrustedWifi -> "Пауза (домашний Wi-Fi)"
                    state == "connected" -> "Подключено · ${runtime.stats.activeTransport.uppercase(Locale.US)}"
                    state == "connecting" -> "Установка QUIC-сессии..."
                    state == "reconnecting" -> "Переключение канала..."
                    state == "error" -> "Ошибка подключения"
                    else -> "Отключено"
                }
                val buttonColor = when {
                    state == "connected" -> AccentEmerald
                    state == "connecting" || state == "reconnecting" -> AccentAmber
                    state == "error" -> AccentRose
                    else -> MaterialTheme.colorScheme.primary
                }

                Button(
                    onClick = { if (isActive) onDisconnectClick() else onConnectClick() },
                    shape = CircleShape,
                    colors = ButtonDefaults.buttonColors(containerColor = buttonColor),
                    modifier = Modifier.size(112.dp)
                ) {
                    Icon(
                        imageVector = Icons.Rounded.PowerSettingsNew,
                        contentDescription = statusLabel,
                        modifier = Modifier.size(46.dp)
                    )
                }

                Text(
                    text = statusLabel,
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis
                )

                if (!runtime.lastError.isNullOrBlank()) {
                    Text(
                        text = runtime.lastError,
                        color = AccentRose,
                        style = MaterialTheme.typography.bodySmall
                    )
                }

                if (state == "connected") {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceEvenly
                    ) {
                        MetricColumn("IP", runtime.stats.assignedIp.ifBlank { "—" })
                        MetricColumn("Потоки", "${runtime.stats.healthyStreams}/${runtime.stats.streamCount}")
                        MetricColumn("TX", formatHumanBytes(runtime.stats.txBytes))
                        MetricColumn("RX", formatHumanBytes(runtime.stats.rxBytes))
                    }
                }
            }
        }

        Card(
            shape = RoundedCornerShape(16.dp),
            modifier = Modifier.fillMaxWidth()
        ) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text("Активный профиль", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)

                if (profiles.isEmpty()) {
                    Text(
                        "Нет сохранённых профилей. Откройте вкладку «Профили» и отсканируйте QR-код или вставьте ссылку quictt://.",
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                } else {
                    ExposedDropdownMenuBox(
                        expanded = dropdownExpanded,
                        onExpandedChange = { dropdownExpanded = it }
                    ) {
                        OutlinedTextField(
                            value = selected?.let { "${it.name} (${it.host}:${it.port})" } ?: "",
                            onValueChange = {},
                            readOnly = true,
                            singleLine = true,
                            trailingIcon = { ExposedDropdownMenuDefaults.TrailingIcon(expanded = dropdownExpanded) },
                            modifier = Modifier
                                .fillMaxWidth()
                                .menuAnchor(MenuAnchorType.PrimaryNotEditable)
                        )
                        ExposedDropdownMenu(
                            expanded = dropdownExpanded,
                            onDismissRequest = { dropdownExpanded = false }
                        ) {
                            profiles.forEach { prof ->
                                DropdownMenuItem(
                                    text = {
                                        Text(
                                            "${prof.name} — ${prof.host}:${prof.port}",
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis
                                        )
                                    },
                                    onClick = {
                                        onSelectProfile(prof.id)
                                        dropdownExpanded = false
                                    }
                                )
                            }
                        }
                    }
                }
            }
        }

        Card(
            shape = RoundedCornerShape(16.dp),
            modifier = Modifier.fillMaxWidth()
        ) {
            Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                Text("Режим транспорта", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)

                Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
                    FilterChip(
                        selected = !settings.autopilotEnabled && settings.selectedMode == "direct",
                        onClick = { onSelectBaseMode("direct") },
                        label = { Text("Прямой QUIC", maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        enabled = !settings.autopilotEnabled,
                        modifier = Modifier.weight(1f)
                    )
                    FilterChip(
                        selected = !settings.autopilotEnabled && settings.selectedMode == "turn",
                        onClick = { onSelectBaseMode("turn") },
                        label = { Text("TURN-пул", maxLines = 1, overflow = TextOverflow.Ellipsis) },
                        enabled = !settings.autopilotEnabled,
                        modifier = Modifier.weight(1f)
                    )
                }

                if (needsTurnWarning) {
                    Card(
                        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
                        shape = RoundedCornerShape(12.dp),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Row(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 12.dp, vertical = 10.dp),
                            horizontalArrangement = Arrangement.SpaceBetween,
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            Text(
                                "TURN-реле или провайдер ещё не заданы",
                                style = MaterialTheme.typography.bodySmall,
                                color = AccentAmber,
                                modifier = Modifier.weight(1f)
                            )
                            Spacer(Modifier.size(8.dp))
                            OutlinedButton(onClick = onOpenTurnSettings) {
                                Text("Настроить", maxLines = 1)
                            }
                        }
                    }
                }

                if (profileVkTeams && !settings.hasTurnConfigured()) {
                    Card(
                        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceVariant),
                        shape = RoundedCornerShape(12.dp),
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Text(
                            "VK Teams (авто): при подключении приложение само создаст звонок и получит TURN-учётки. Ничего настраивать не нужно.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(horizontal = 12.dp, vertical = 10.dp)
                        )
                    }
                }

                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        Text("Автопилот (экспериментальный)", fontWeight = FontWeight.Medium)
                        Text(
                            "Стартует напрямую, при блокировке уходит в TURN и возвращает назад по эхо-пробам 0x04.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }
                    Spacer(Modifier.size(8.dp))
                    Switch(
                        checked = settings.autopilotEnabled,
                        onCheckedChange = onToggleAutopilot
                    )
                }
            }
        }

        Spacer(Modifier.height(8.dp))
    }
}

@Composable
private fun MetricColumn(label: String, value: String) {
    Column(horizontalAlignment = Alignment.CenterHorizontally) {
        Text(label, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold, maxLines = 1)
    }
}

fun formatHumanBytes(bytes: Long): String {
    if (bytes < 1024L) return "$bytes B"
    val kb = bytes / 1024.0
    if (kb < 1024.0) return String.format(Locale.US, "%.1f KB", kb)
    val mb = kb / 1024.0
    if (mb < 1024.0) return String.format(Locale.US, "%.1f MB", mb)
    return String.format(Locale.US, "%.2f GB", mb / 1024.0)
}
