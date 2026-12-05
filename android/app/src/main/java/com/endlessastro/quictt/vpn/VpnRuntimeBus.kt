package com.endlessastro.quictt.vpn

import com.endlessastro.quictt.data.EngineStats
import com.endlessastro.quictt.data.StreamDiag
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

data class VpnRuntimeSnapshot(
    val stats: EngineStats = EngineStats(),
    val diagnostics: List<StreamDiag> = emptyList(),
    val lastProbeRttMs: Long? = null,
    val lastProbeError: String? = null,
    val lastError: String? = null,
    val pausedOnTrustedWifi: Boolean = false,
    val physicalNetwork: String = "unknown"
)

object VpnRuntimeBus {
    private val _snapshot = MutableStateFlow(VpnRuntimeSnapshot())
    val snapshot: StateFlow<VpnRuntimeSnapshot> = _snapshot.asStateFlow()

    private val _logs = MutableStateFlow<List<String>>(emptyList())
    val logs: StateFlow<List<String>> = _logs.asStateFlow()

    fun update(transform: (VpnRuntimeSnapshot) -> VpnRuntimeSnapshot) {
        _snapshot.value = transform(_snapshot.value)
    }

    fun appendLog(line: String) {
        val cur = _logs.value
        val next = if (cur.size >= 300) cur.drop(cur.size - 299) + line else cur + line
        _logs.value = next
    }

    fun clearLogs() {
        _logs.value = emptyList()
    }
}
