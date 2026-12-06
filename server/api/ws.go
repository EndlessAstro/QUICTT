package api

import (
	"log"
	"net/http"
	"runtime"
	"time"

	"github.com/gorilla/websocket"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

// TelemetryMessage is broadcast periodically over /api/ws.
type TelemetryMessage struct {
	Type            string `json:"type"`
	Timestamp       int64  `json:"ts"`
	UptimeSec       int64  `json:"uptime_sec"`
	ActiveClients   int    `json:"active_clients"`
	ActiveStreams   int    `json:"active_streams"`
	TotalTxBytes    uint64 `json:"total_tx_bytes"`
	TotalRxBytes    uint64 `json:"total_rx_bytes"`
	TxRateBps       uint64 `json:"tx_rate_bps"`
	RxRateBps       uint64 `json:"rx_rate_bps"`
	DroppedPackets  uint64 `json:"dropped_packets"`
	ReceivedPackets uint64 `json:"received_packets"`
	MemAllocBytes   uint64 `json:"mem_alloc_bytes"`
	NumGoroutine    int    `json:"num_goroutine"`
}

// LogMessage carries a single log line over /api/ws.
type LogMessage struct {
	Type string `json:"type"`
	Line string `json:"line"`
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("[API] websocket upgrade failed: %v", err)
		return
	}
	defer conn.Close()

	logCh, unsub := s.logs.Subscribe()
	defer unsub()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	prevTx, prevRx := s.totalClientTraffic()
	prevAt := time.Now()

	// Send initial telemetry snapshot immediately so UI charts render without delay.
	if err := conn.WriteJSON(s.buildTelemetrySnapshot(prevTx, prevRx, 0, 0)); err != nil {
		return
	}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case <-r.Context().Done():
			return
		case line, ok := <-logCh:
			if !ok {
				return
			}
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteJSON(LogMessage{Type: "log", Line: line}); err != nil {
				return
			}
		case now := <-ticker.C:
			curTx, curRx := s.totalClientTraffic()
			dt := now.Sub(prevAt).Seconds()
			var txRate, rxRate uint64
			if dt > 0 {
				if curTx >= prevTx {
					txRate = uint64(float64(curTx-prevTx) / dt)
				}
				if curRx >= prevRx {
					rxRate = uint64(float64(curRx-prevRx) / dt)
				}
			}
			prevTx, prevRx, prevAt = curTx, curRx, now

			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteJSON(s.buildTelemetrySnapshot(curTx, curRx, txRate, rxRate)); err != nil {
				return
			}
		}
	}
}

func (s *Server) totalClientTraffic() (tx, rx uint64) {
	for _, c := range s.store.ListClients() {
		tx += c.TxBytes
		rx += c.RxBytes
	}
	return tx, rx
}

func (s *Server) buildTelemetrySnapshot(totalTx, totalRx, txRate, rxRate uint64) TelemetryMessage {
	active := s.daemon.ActiveClients()
	streams := 0
	for _, a := range active {
		streams += a.ActiveStreams
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	uptime := int64(time.Since(s.runtime.StartTime).Seconds())
	if uptime < 0 {
		uptime = 0
	}

	return TelemetryMessage{
		Type:            "telemetry",
		Timestamp:       time.Now().Unix(),
		UptimeSec:       uptime,
		ActiveClients:   len(active),
		ActiveStreams:   streams,
		TotalTxBytes:    totalTx,
		TotalRxBytes:    totalRx,
		TxRateBps:       txRate,
		RxRateBps:       rxRate,
		DroppedPackets:  s.daemon.DroppedPackets(),
		ReceivedPackets: s.daemon.ReceivedPackets(),
		MemAllocBytes:   ms.Alloc,
		NumGoroutine:    runtime.NumGoroutine(),
	}
}
