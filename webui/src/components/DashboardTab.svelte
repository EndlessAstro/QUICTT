<script>
  import TrafficChart from './TrafficChart.svelte';
  import { formatBytes, formatRate, formatUptime, formatTimestamp } from '../lib/api.js';

  export let status = null;
  export let telemetry = null;
  export let samples = [];

  $: uptime = telemetry ? telemetry.uptime_sec : (status ? status.uptime_sec : 0);
  $: activeClients = status ? (status.active_clients || []) : [];
  $: activeCount = telemetry ? telemetry.active_clients : activeClients.length;
  $: activeStreams = telemetry ? telemetry.active_streams : (status ? status.active_streams : 0);
  $: totalTx = telemetry ? telemetry.total_tx_bytes : (status ? status.total_tx_bytes : 0);
  $: totalRx = telemetry ? telemetry.total_rx_bytes : (status ? status.total_rx_bytes : 0);
  $: txRate = telemetry ? telemetry.tx_rate_bps : 0;
  $: rxRate = telemetry ? telemetry.rx_rate_bps : 0;
  $: dropped = telemetry ? telemetry.dropped_packets : (status ? status.dropped_packets : 0);
  $: received = telemetry ? telemetry.received_packets : (status ? status.received_packets : 0);
  $: memAlloc = telemetry ? telemetry.mem_alloc_bytes : (status ? status.mem_alloc_bytes : 0);
  $: goroutines = telemetry ? telemetry.num_goroutine : (status ? status.num_goroutine : 0);
</script>

<div class="grid-cards">
  <div class="card">
    <div class="stat-label">Сетевой интерфейс</div>
    <div class="stat-value mono">{status ? (status.ndms_name || status.tun_name || '—') : '—'}</div>
    <div class="stat-sub" style="display:flex;align-items:center;gap:0.35rem;flex-wrap:wrap;">
      <span>Тег: <span class="badge badge-accent mono">{status ? status.interface_tag : 'QUICTT'}</span></span>
      {#if status && status.ndms_managed}
        <span class="badge badge-success">Entware OpkgTun</span>
      {:else}
        <span class="badge badge-muted">Linux TUN</span>
      {/if}
    </div>
  </div>

  <div class="card">
    <div class="stat-label">Активные клиенты</div>
    <div class="stat-value tabular">{activeCount} <span style="font-size:0.9rem;color:var(--text-muted);font-weight:500;">/ {status ? status.total_clients : 0}</span></div>
    <div class="stat-sub tabular">Активных QUIC-потоков: {activeStreams}</div>
  </div>

  <div class="card">
    <div class="stat-label">Суммарный трафик</div>
    <div class="stat-value tabular">{formatBytes(totalRx + totalTx)}</div>
    <div class="stat-sub tabular">
      TX {formatBytes(totalTx)} · RX {formatBytes(totalRx)} ({formatRate(txRate + rxRate)})
    </div>
  </div>

  <div class="card">
    <div class="stat-label">Система и защита</div>
    <div class="stat-value tabular">{formatUptime(uptime)}</div>
    <div class="stat-sub tabular">
      ОЗУ Go: {formatBytes(memAlloc)} · Получено UDP: {received} · Отброшено UDP: {dropped} · Go: {goroutines}
    </div>
    {#if received === 0}
      <div class="stat-sub" style="color:var(--warning,#d97706);margin-top:0.35rem;">
        UDP-пакеты ещё не приходили: если клиент пытается подключиться, порт блокирует файрвол или облачная группа безопасности, либо неверен публичный IP/порт.
      </div>
    {/if}
  </div>
</div>

<div style="margin-bottom:1rem;">
  <TrafficChart {samples} />
</div>

<div class="card">
  <div class="card-header">
    <h2 class="card-title">Активные сессии</h2>
    <span class="badge badge-muted mono">{status ? status.listen_addr : '0.0.0.0:56000'}</span>
  </div>

  {#if activeClients.length === 0}
    <p style="color:var(--text-muted);margin:0.25rem 0;">Нет подключённых клиентов в данный момент.</p>
  {:else}
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Устройство</th>
            <th>IP в туннеле</th>
            <th>Режим</th>
            <th>Потоки</th>
            <th>Отдано (TX)</th>
            <th>Получено (RX)</th>
            <th>Активность</th>
          </tr>
        </thead>
        <tbody>
          {#each activeClients as c}
            <tr>
              <td>
                <span class="dot dot-online" style="margin-right:0.4rem;"></span>
                <strong>{c.name}</strong>
              </td>
              <td class="mono">{c.assigned_ip}</td>
              <td><span class="badge badge-accent mono">{c.mode || 'direct'}</span></td>
              <td class="tabular">{c.active_streams}</td>
              <td class="tabular">{formatBytes(c.tx_bytes)}</td>
              <td class="tabular">{formatBytes(c.rx_bytes)}</td>
              <td class="tabular" style="color:var(--text-muted);">{formatTimestamp(c.last_seen)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>
