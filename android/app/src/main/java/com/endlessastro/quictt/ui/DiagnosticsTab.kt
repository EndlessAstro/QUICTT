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
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import com.endlessastro.quictt.vpn.VpnRuntimeSnapshot
import java.util.Locale

@Composable
fun DiagnosticsTab(
    runtime: VpnRuntimeSnapshot,
    onProbeDirect: () -> Unit
) {
    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("Диагностика транспортного пути", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)
                    Text(
                        "Активная сеть: ${runtime.physicalNetwork} · Транспорт: ${runtime.stats.activeTransport} · Здоровых потоков: ${runtime.stats.healthyStreams}/${runtime.stats.streamCount}",
                        style = MaterialTheme.typography.bodySmall
                    )
                    Button(onClick = onProbeDirect, modifier = Modifier.fillMaxWidth()) {
                        Text("Проверить прямой путь (0x04 эхо)")
                    }
                    runtime.lastProbeRttMs?.let { rtt ->
                        Text(
                            "Последняя проба прямого UDP-канала: $rtt мс (OK)",
                            color = AccentEmerald,
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.bodySmall
                        )
                    }
                    runtime.lastProbeError?.let { err ->
                        Text(
                            "Ошибка прямой пробы: $err",
                            color = AccentRose,
                            style = MaterialTheme.typography.bodySmall
                        )
                    }
                }
            }
        }

        if (runtime.diagnostics.isEmpty()) {
            item {
                Text(
                    "Потоки появятся после запуска туннеля.",
                    color = MaterialTheme.colorScheme.onSurfaceVariant
                )
            }
        } else {
            items(runtime.diagnostics, key = { it.id }) { stream ->
                val stateColor = when (stream.state) {
                    "healthy" -> AccentEmerald
                    "degraded" -> AccentAmber
                    else -> AccentRose
                }
                Card(shape = RoundedCornerShape(12.dp), modifier = Modifier.fillMaxWidth()) {
                    Row(
                        modifier = Modifier
                            .fillMaxWidth()
                            .padding(14.dp),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column {
                            Text("Поток #${stream.id}", fontWeight = FontWeight.SemiBold)
                            Text(
                                "RTT: ${String.format(Locale.US, "%.1f", stream.rttMs)} мс · Потерь подряд: ${stream.consecutiveMisses}",
                                fontFamily = FontFamily.Monospace,
                                style = MaterialTheme.typography.bodySmall
                            )
                        }
                        Column(horizontalAlignment = Alignment.End) {
                            Text(stream.state.uppercase(Locale.US), color = stateColor, fontWeight = FontWeight.Bold)
                            Text(
                                "score=${String.format(Locale.US, "%.0f", stream.score)}",
                                fontFamily = FontFamily.Monospace,
                                style = MaterialTheme.typography.labelSmall
                            )
                        }
                    }
                }
            }
        }
    }
}
