package com.endlessastro.quictt.vpn

import android.content.Intent
import android.net.VpnService
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import androidx.core.content.ContextCompat
import com.endlessastro.quictt.data.AppRepository
import com.endlessastro.quictt.ui.MainActivity

class QuicttTileService : TileService() {

    override fun onStartListening() {
        super.onStartListening()
        refreshTile()
    }

    override fun onClick() {
        super.onClick()
        val state = VpnRuntimeBus.snapshot.value.stats.state
        if (state == "connected" || state == "connecting" || state == "reconnecting") {
            startService(Intent(this, QuicttVpnService::class.java).setAction(QuicttVpnService.ACTION_DISCONNECT))
        } else {
            val prep = VpnService.prepare(this)
            if (prep != null) {
                val launch = Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                startActivity(launch)
                return
            }
            val repo = AppRepository(this)
            val prof = repo.selectedProfile()
            if (prof == null) {
                val launch = Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                startActivity(launch)
                return
            }
            val intent = Intent(this, QuicttVpnService::class.java).apply {
                action = QuicttVpnService.ACTION_CONNECT
                putExtra(QuicttVpnService.EXTRA_URI, prof.uri)
                putExtra(QuicttVpnService.EXTRA_MODE, repo.settings.value.effectiveEngineMode())
            }
            ContextCompat.startForegroundService(this, intent)
        }
        refreshTile()
    }

    private fun refreshTile() {
        val tile = qsTile ?: return
        val snap = VpnRuntimeBus.snapshot.value
        tile.state = when (snap.stats.state) {
            "connected", "connecting", "reconnecting" -> Tile.STATE_ACTIVE
            else -> Tile.STATE_INACTIVE
        }
        tile.subtitle = when (snap.stats.state) {
            "connected" -> snap.stats.activeTransport.uppercase()
            "connecting" -> "Подключение..."
            "reconnecting" -> "Переключение..."
            else -> "Выключен"
        }
        tile.updateTile()
    }
}
