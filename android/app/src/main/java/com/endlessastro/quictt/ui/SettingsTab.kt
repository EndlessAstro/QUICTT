package com.endlessastro.quictt.ui

import android.app.Activity
import android.content.Intent
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Slider
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import com.endlessastro.quictt.BuildConfig
import com.endlessastro.quictt.data.AppSettings
import com.endlessastro.quictt.policy.TurnSourceKind
import com.endlessastro.quictt.policy.TurnSourceParser
import com.endlessastro.quictt.vk.VkLoginActivity
import com.endlessastro.quictt.vk.VkSpecCodec
import com.endlessastro.quictt.vk.VkTokenStore
import kotlin.math.roundToInt

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun SettingsTab(
    settings: AppSettings,
    logs: List<String>,
    turnTestStatus: String?,
    dnsTestStatus: String?,
    onSaveSettings: (
        turnSource: String,
        turnProviderToken: String,
        turnTransport: String,
        rtpPayloadType: Int,
        turnStreams: Int,
        bootstrapDnsPreset: String,
        dnsPreset: String,
        wifiAutoPause: Boolean,
        trustedSsids: String
    ) -> Unit,
    onTestTurnProvider: (
        turnSource: String,
        turnProviderToken: String
    ) -> Unit,
    onTestDnsPreset: (dnsPreset: String) -> Unit,
    onClearLogs: () -> Unit,
    onMessage: (String) -> Unit
) {
    val clipboard = LocalClipboardManager.current
    val context = LocalContext.current
    val vkStore = remember { VkTokenStore(context) }
    var turnSource by remember { mutableStateOf(settings.effectiveTurnSource()) }
    var turnProviderToken by remember { mutableStateOf(settings.turnProviderToken) }
    var turnTransport by remember { mutableStateOf(settings.turnTransport) }
    var rtpPayloadType by remember { mutableIntStateOf(settings.rtpPayloadType) }
    var turnStreams by remember { mutableFloatStateOf(settings.turnStreams.toFloat()) }
    var bootstrapDnsPreset by remember { mutableStateOf(settings.bootstrapDnsPreset) }
    var dnsPreset by remember { mutableStateOf(settings.dnsPreset) }
    var wifiPause by remember { mutableStateOf(settings.wifiAutoPauseEnabled) }
    var ssids by remember { mutableStateOf(settings.trustedSsids) }

    var vkMode by remember { mutableStateOf("off") }
    var vkLink by remember { mutableStateOf("") }
    var vkTokenInput by remember { mutableStateOf("") }
    var vkTokenPresent by remember { mutableStateOf(false) }

    val vkLoginLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        val token = result.data?.getStringExtra(VkLoginActivity.EXTRA_TOKEN)
        if (result.resultCode == Activity.RESULT_OK && !token.isNullOrBlank()) {
            vkStore.save(token)
            vkTokenPresent = true
            vkMode = "token"
            vkLink = ""
            turnSource = VkSpecCodec.tokenJson(VkSpecCodec.STORED_TOKEN)
            onMessage("Вход в VK выполнен, токен сохранён")
        }
    }

    LaunchedEffect(settings) {
        turnSource = settings.effectiveTurnSource()
        turnProviderToken = settings.turnProviderToken
        turnTransport = settings.turnTransport
        rtpPayloadType = settings.rtpPayloadType
        turnStreams = settings.turnStreams.toFloat()
        bootstrapDnsPreset = settings.bootstrapDnsPreset
        dnsPreset = settings.dnsPreset
        wifiPause = settings.wifiAutoPauseEnabled
        ssids = settings.trustedSsids

        val vk = VkSpecCodec.parse(settings.effectiveTurnSource())
        vkMode = when {
            vk == null -> "off"
            vk.isTeams -> "teams"
            vk.callLink.isNotEmpty() -> "hash"
            else -> "token"
        }
        vkLink = vk?.callLink.orEmpty()
        vkTokenPresent = vkStore.hasToken() || (vk?.accessToken?.isNotEmpty() == true && !vk.usesStoredToken)
    }

    fun selectVkMode(mode: String) {
        val currentIsVk = VkSpecCodec.parse(turnSource) != null
        vkMode = mode
        when (mode) {
            "off" -> if (currentIsVk) turnSource = ""
            "teams" -> turnSource = VkSpecCodec.teamsJson()
            "hash" -> turnSource = vkLink.trim().takeIf { it.isNotEmpty() }
                ?.let { VkSpecCodec.linkJson(it) }
                ?: if (currentIsVk) "" else turnSource
            "token" -> {
                vkTokenPresent = vkStore.hasToken()
                turnSource = if (vkTokenPresent) {
                    VkSpecCodec.tokenJson(VkSpecCodec.STORED_TOKEN)
                } else if (currentIsVk) {
                    ""
                } else {
                    turnSource
                }
            }
        }
    }

    val parsedSource = remember(turnSource) { TurnSourceParser.parse(turnSource) }
    val vkSpec = remember(turnSource) { VkSpecCodec.parse(turnSource) }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "Источник TURN (одно поле — любой формат)",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold
                    )

                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        AssistChip(
                            onClick = {
                                turnSource = "turn://user:pass@203.0.113.10:3478"
                                onMessage("Шаблон coturn / VPS подставлен — замените user:pass и IP")
                            },
                            label = { Text("Свой coturn / VPS") }
                        )
                        AssistChip(
                            onClick = {
                                turnSource = "https://rtc.live.cloudflare.com/v1/turn/keys/<KEY_ID>/credentials/generate-ice-servers"
                                onMessage("Укажите ключ Cloudflare Calls TURN и Bearer-токен")
                            },
                            label = { Text("Cloudflare TURN") }
                        )
                        AssistChip(
                            onClick = {
                                turnSource = """{"iceServers":[{"urls":["turn:203.0.113.10:3478"],"username":"u","credential":"p"}]}"""
                                onMessage("Подставлен шаблон WebRTC iceServers JSON")
                            },
                            label = { Text("WebRTC JSON") }
                        )
                        AssistChip(
                            onClick = {
                                turnSource = "content://org.example.quictt.turnprovider/credentials"
                                onMessage("Укажите authority внешнего плагина ContentProvider")
                            },
                            label = { Text("ContentProvider") }
                        )
                    }

                    OutlinedTextField(
                        value = turnSource,
                        onValueChange = { turnSource = it },
                        label = { Text("Вставьте turn://, HTTPS-ссылку, host:port:user:pass, JSON или content://") },
                        placeholder = { Text("turn://user:pass@203.0.113.10:3478") },
                        minLines = 2,
                        maxLines = 5,
                        modifier = Modifier.fillMaxWidth()
                    )

                    Text(
                        text = if (vkSpec != null) {
                            when {
                                vkSpec.isTeams -> "VK Teams · анонимный гость, звонок создаётся автоматически"
                                vkSpec.callLink.isNotEmpty() -> "VK Calls · звонок по ссылке/хешу"
                                else -> "VK Calls · токен пользователя"
                            }
                        } else {
                            parsedSource.summary
                        },
                        color = when {
                            vkSpec != null -> AccentEmerald
                            parsedSource.kind == TurnSourceKind.DIRECT_URIS ||
                                parsedSource.kind == TurnSourceKind.INLINE_JSON ||
                                parsedSource.kind == TurnSourceKind.HTTP_ENDPOINT ||
                                parsedSource.kind == TurnSourceKind.CONTENT_PROVIDER -> AccentEmerald
                            else -> MaterialTheme.colorScheme.onSurfaceVariant
                        },
                        style = MaterialTheme.typography.bodySmall
                    )

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                        OutlinedButton(
                            onClick = {
                                val clip = clipboard.getText()?.text?.trim().orEmpty()
                                if (clip.isEmpty()) {
                                    onMessage("Буфер обмена пуст")
                                } else {
                                    turnSource = clip
                                    onMessage("Вставлено: ${TurnSourceParser.parse(clip).summary}")
                                }
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("Вставить", maxLines = 1)
                        }
                        OutlinedButton(
                            onClick = {
                                turnSource = ""
                                turnProviderToken = ""
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("Очистить", maxLines = 1)
                        }
                    }

                    if (parsedSource.kind == TurnSourceKind.HTTP_ENDPOINT) {
                        OutlinedTextField(
                            value = turnProviderToken,
                            onValueChange = { turnProviderToken = it },
                            label = { Text("Bearer-токен (если требуется для HTTPS-эндпоинта)") },
                            singleLine = true,
                            modifier = Modifier.fillMaxWidth()
                        )
                    }

                    turnTestStatus?.let { status ->
                        Text(
                            text = status,
                            color = if (status.startsWith("OK")) AccentEmerald else MaterialTheme.colorScheme.onSurfaceVariant,
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.bodySmall
                        )
                    }

                    OutlinedButton(
                        onClick = { onTestTurnProvider(turnSource, turnProviderToken) },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Text("Проверить TURN-источник")
                    }
                }
            }
        }

        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "VK Calls · обход белых списков",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold
                    )
                    Text(
                        "Трафик уходит на TURN-серверы VK, поэтому фильтр видит только разрешённые адреса VK. Учётки выдаёт сам VK.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )

                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        FilterChip(
                            selected = vkMode == "off",
                            onClick = { selectVkMode("off") },
                            label = { Text("Выкл") }
                        )
                        FilterChip(
                            selected = vkMode == "teams",
                            onClick = { selectVkMode("teams") },
                            label = { Text("VK Teams (авто)") }
                        )
                        FilterChip(
                            selected = vkMode == "hash",
                            onClick = { selectVkMode("hash") },
                            label = { Text("Ссылка / хеш звонка") }
                        )
                        FilterChip(
                            selected = vkMode == "token",
                            onClick = { selectVkMode("token") },
                            label = { Text("Токен VK") }
                        )
                    }

                    when (vkMode) {
                        "teams" -> {
                            Text(
                                "Анонимный гость VK Teams: приложение само регистрируется, создаёт звонок и получает TURN-учётки. Аккаунт VK, токен и хеши звонков не нужны.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            Text(
                                "Это основной режим обхода белых списков. Учётки живут около 8 часов и обновляются автоматически.",
                                style = MaterialTheme.typography.bodySmall,
                                color = AccentEmerald
                            )
                        }

                        "hash" -> {
                            OutlinedTextField(
                                value = vkLink,
                                onValueChange = { value ->
                                    vkLink = value
                                    val trimmed = value.trim()
                                    turnSource = if (trimmed.isEmpty()) "" else VkSpecCodec.linkJson(trimmed)
                                },
                                label = { Text("Ссылки или хеши звонков VK") },
                                placeholder = { Text("По одному в строке:\nhttps://vk.com/call/join/…") },
                                minLines = 2,
                                maxLines = 6,
                                modifier = Modifier.fillMaxWidth()
                            )
                            Text(
                                "Вход анонимный: логин VK не нужен. Можно указать несколько звонков — пул потоков распределится между ними, а недоступный звонок будет пропущен.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                            Text(
                                "VK отключил анонимные звонки (error 960). Если ссылки перестали работать, приложение автоматически переключится на VK Teams — отдельные действия не нужны.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.tertiary
                            )
                        }

                        "token" -> {
                            if (vkTokenPresent) {
                                Text(
                                    "Токен VK сохранён в защищённом хранилище",
                                    color = AccentEmerald,
                                    style = MaterialTheme.typography.bodySmall
                                )
                                OutlinedButton(
                                    onClick = {
                                        vkStore.clear()
                                        vkTokenPresent = false
                                        if (VkSpecCodec.parse(turnSource) != null) turnSource = ""
                                        onMessage("Токен VK удалён")
                                    },
                                    modifier = Modifier.fillMaxWidth()
                                ) {
                                    Text("Выйти из VK")
                                }
                            } else {
                                Button(
                                    onClick = {
                                        vkLoginLauncher.launch(Intent(context, VkLoginActivity::class.java))
                                    },
                                    modifier = Modifier.fillMaxWidth()
                                ) {
                                    Text("Войти в VK")
                                }
                                OutlinedTextField(
                                    value = vkTokenInput,
                                    onValueChange = { vkTokenInput = it },
                                    label = { Text("Или вставьте access_token вручную") },
                                    singleLine = true,
                                    visualTransformation = PasswordVisualTransformation(),
                                    modifier = Modifier.fillMaxWidth()
                                )
                                OutlinedButton(
                                    onClick = {
                                        val token = vkTokenInput.trim()
                                        if (token.length < 16) {
                                            onMessage("Токен слишком короткий")
                                        } else {
                                            vkStore.save(token)
                                            vkTokenInput = ""
                                            vkTokenPresent = true
                                            vkMode = "token"
                                            turnSource = VkSpecCodec.tokenJson(VkSpecCodec.STORED_TOKEN)
                                            onMessage("Токен VK сохранён")
                                        }
                                    },
                                    modifier = Modifier.fillMaxWidth()
                                ) {
                                    Text("Сохранить токен")
                                }
                            }
                            Text(
                                "Клиент сам создаст приватный звонок VK и получит отдельные TURN-учётки на каждый поток пула.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant
                            )
                        }

                        else -> Text(
                            "VK-режим выключен — используется TURN-источник выше.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                    }

                    if (vkMode == "teams" || vkMode == "hash" || vkMode == "token") {
                        Button(
                            onClick = {
                                onSaveSettings(
                                    turnSource,
                                    turnProviderToken,
                                    turnTransport,
                                    rtpPayloadType,
                                    turnStreams.roundToInt(),
                                    bootstrapDnsPreset,
                                    dnsPreset,
                                    wifiPause,
                                    ssids
                                )
                                onMessage("VK-настройки сохранены")
                            },
                            modifier = Modifier.fillMaxWidth()
                        ) {
                            Text("Сохранить VK-настройки")
                        }
                    }
                }
            }
        }

        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text("Транспорт TURN, RTP-маскировка и DNS", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)

                    Text("Транспорт до TURN-реле", style = MaterialTheme.typography.labelMedium)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                        FilterChip(
                            selected = turnTransport == "udp",
                            onClick = { turnTransport = "udp" },
                            label = { Text("UDP (быстрее)") },
                            modifier = Modifier.weight(1f)
                        )
                        FilterChip(
                            selected = turnTransport == "tcp",
                            onClick = { turnTransport = "tcp" },
                            label = { Text("TCP (если UDP режется)") },
                            modifier = Modifier.weight(1f)
                        )
                    }

                    Text("Профиль RTP-заголовков", style = MaterialTheme.typography.labelMedium)
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                        FilterChip(
                            selected = rtpPayloadType == 111,
                            onClick = { rtpPayloadType = 111 },
                            label = { Text("Аудио (Opus 111)") },
                            modifier = Modifier.weight(1f)
                        )
                        FilterChip(
                            selected = rtpPayloadType == 96,
                            onClick = { rtpPayloadType = 96 },
                            label = { Text("Видео (H.264 96)") },
                            modifier = Modifier.weight(1f)
                        )
                    }

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text("Потоков в TURN-пуле", style = MaterialTheme.typography.labelMedium)
                        Text("${turnStreams.roundToInt()} (реком. 4–8)", fontFamily = FontFamily.Monospace)
                    }
                    Slider(
                        value = turnStreams,
                        onValueChange = { turnStreams = it },
                        valueRange = 1f..12f,
                        steps = 10
                    )

                    Text("DNS до подключения (для белых списков)", style = MaterialTheme.typography.labelMedium)
                    Text(
                        "Используется до старта VPN для резолва домена роутера/VPS и TURN-серверов.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        listOf(
                            "system" to "Системный",
                            "yandex" to "Яндекс DNS 77.88.8.8",
                            "cloudflare" to "Cloudflare 1.1.1.1",
                            "google" to "Google 8.8.8.8"
                        ).forEach { (id, label) ->
                            FilterChip(
                                selected = bootstrapDnsPreset == id,
                                onClick = { bootstrapDnsPreset = id },
                                label = { Text(label) }
                            )
                        }
                    }

                    Text("DNS-сервер в туннеле", style = MaterialTheme.typography.labelMedium)
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        listOf(
                            "auto" to "От сервера",
                            "cloudflare" to "Cloudflare 1.1.1.1",
                            "yandex" to "Яндекс DNS",
                            "google" to "Google 8.8.8.8",
                            "adguard" to "AdGuard DNS"
                        ).forEach { (id, label) ->
                            FilterChip(
                                selected = dnsPreset == id,
                                onClick = { dnsPreset = id },
                                label = { Text(label) }
                            )
                        }
                    }

                    dnsTestStatus?.let { st ->
                        Text(
                            text = st,
                            color = if (st.startsWith("OK")) AccentEmerald else MaterialTheme.colorScheme.onSurfaceVariant,
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.bodySmall
                        )
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                        OutlinedButton(
                            onClick = { onTestDnsPreset(dnsPreset) },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("Проверить DNS", maxLines = 1)
                        }
                        Button(
                            onClick = {
                                onSaveSettings(
                                    turnSource,
                                    turnProviderToken,
                                    turnTransport,
                                    rtpPayloadType,
                                    turnStreams.roundToInt(),
                                    bootstrapDnsPreset,
                                    dnsPreset,
                                    wifiPause,
                                    ssids
                                )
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
                            onSaveSettings(
                                turnSource,
                                turnProviderToken,
                                turnTransport,
                                rtpPayloadType,
                                turnStreams.roundToInt(),
                                bootstrapDnsPreset,
                                dnsPreset,
                                it,
                                ssids
                            )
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

                    Text(
                        "Сборка приложения: v${BuildConfig.VERSION_NAME} (code ${BuildConfig.VERSION_CODE})",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant
                    )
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
