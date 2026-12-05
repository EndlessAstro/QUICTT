package com.endlessastro.quictt.ui

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.CheckCircle
import androidx.compose.material.icons.rounded.ContentPaste
import androidx.compose.material.icons.rounded.Delete
import androidx.compose.material.icons.rounded.PhotoLibrary
import androidx.compose.material.icons.rounded.QrCode2
import androidx.compose.material.icons.rounded.QrCodeScanner
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import com.endlessastro.quictt.data.SavedProfile

@Composable
fun ProfilesTab(
    profiles: List<SavedProfile>,
    selectedProfileId: String?,
    onImportUri: (String) -> Unit,
    onSelectProfile: (String) -> Unit,
    onDeleteProfile: (String) -> Unit,
    onMessage: (String) -> Unit
) {
    val context = LocalContext.current
    val clipboard = LocalClipboardManager.current
    var uriInput by remember { mutableStateOf("") }
    var qrPreviewProfile by remember { mutableStateOf<SavedProfile?>(null) }
    var showLiveScanner by remember { mutableStateOf(false) }

    val galleryPicker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        if (uri != null) {
            QrBitmapDecoder.decodeFromUri(context, uri)
                .onSuccess { decoded -> onImportUri(decoded) }
                .onFailure { onMessage("QR-код на изображении не распознан: ${it.message}") }
        }
    }

    val cameraPermissionLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission()
    ) { granted ->
        if (granted) {
            showLiveScanner = true
        } else {
            onMessage("Для сканера нужен доступ к камере")
        }
    }

    fun openCameraScanner() {
        val granted = ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) ==
            PackageManager.PERMISSION_GRANTED
        if (granted) {
            showLiveScanner = true
        } else {
            cameraPermissionLauncher.launch(Manifest.permission.CAMERA)
        }
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(16.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp)
    ) {
        item {
            Card(shape = RoundedCornerShape(16.dp), modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text("Добавить единый профиль", style = MaterialTheme.typography.titleSmall, fontWeight = FontWeight.SemiBold)

                    OutlinedTextField(
                        value = uriInput,
                        onValueChange = { uriInput = it },
                        label = { Text("Ссылка quictt://...") },
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth()
                    )

                    Button(
                        onClick = { openCameraScanner() },
                        modifier = Modifier.fillMaxWidth()
                    ) {
                        Icon(Icons.Rounded.QrCodeScanner, contentDescription = null)
                        Text("  Сканировать QR камерой")
                    }

                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.fillMaxWidth()) {
                        OutlinedButton(
                            onClick = {
                                if (uriInput.isNotBlank()) {
                                    onImportUri(uriInput)
                                    uriInput = ""
                                } else {
                                    onMessage("Вставьте ссылку quictt:// или отсканируйте QR")
                                }
                            },
                            modifier = Modifier.weight(1f)
                        ) {
                            Text("Добавить", maxLines = 1)
                        }
                        OutlinedButton(
                            onClick = {
                                val text = clipboard.getText()?.text
                                if (!text.isNullOrBlank()) {
                                    uriInput = text
                                    onImportUri(text)
                                    uriInput = ""
                                } else {
                                    onMessage("Буфер обмена пуст")
                                }
                            }
                        ) {
                            Icon(Icons.Rounded.ContentPaste, contentDescription = "Вставить")
                        }
                        OutlinedButton(onClick = { galleryPicker.launch("image/*") }) {
                            Icon(Icons.Rounded.PhotoLibrary, contentDescription = "QR из галереи")
                        }
                    }
                }
            }
        }

        items(profiles, key = { it.id }) { prof ->
            val isSelected = prof.id == selectedProfileId
            Card(
                colors = CardDefaults.cardColors(
                    containerColor = if (isSelected) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surface
                ),
                onClick = { onSelectProfile(prof.id) },
                shape = RoundedCornerShape(14.dp),
                modifier = Modifier.fillMaxWidth()
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(14.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Column(modifier = Modifier.weight(1f)) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            if (isSelected) {
                                Icon(Icons.Rounded.CheckCircle, contentDescription = "Выбран", modifier = Modifier.size(18.dp))
                            }
                            Text(
                                prof.name,
                                fontWeight = FontWeight.SemiBold,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis
                            )
                        }
                        Text(
                            "${prof.host}:${prof.port} · MTU ${prof.mtu}",
                            fontFamily = FontFamily.Monospace,
                            style = MaterialTheme.typography.bodySmall,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis
                        )
                    }
                    IconButton(onClick = { qrPreviewProfile = prof }) {
                        Icon(Icons.Rounded.QrCode2, contentDescription = "Показать QR")
                    }
                    IconButton(onClick = { onDeleteProfile(prof.id) }) {
                        Icon(Icons.Rounded.Delete, contentDescription = "Удалить")
                    }
                }
            }
        }
    }

    if (showLiveScanner) {
        LiveQrScannerDialog(
            onScanned = { scanned ->
                showLiveScanner = false
                onImportUri(scanned)
            },
            onPickFromGallery = {
                galleryPicker.launch("image/*")
            },
            onDismiss = { showLiveScanner = false }
        )
    }

    qrPreviewProfile?.let { prof ->
        val bmp = remember(prof.uri) { QrBitmapDecoder.encodeToBitmap(prof.uri, 512) }
        AlertDialog(
            onDismissRequest = { qrPreviewProfile = null },
            title = { Text(prof.name, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            text = {
                Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.fillMaxWidth()) {
                    Image(
                        bitmap = bmp.asImageBitmap(),
                        contentDescription = "QR ${prof.name}",
                        modifier = Modifier.size(220.dp)
                    )
                }
            },
            confirmButton = {
                TextButton(onClick = { qrPreviewProfile = null }) {
                    Text("Закрыть")
                }
            }
        )
    }
}
