<script>
  import { formatRate } from '../lib/api.js';

  export let samples = [];

  const W = 720;
  const H = 190;
  const PAD_L = 8;
  const PAD_R = 8;
  const PAD_T = 14;
  const PAD_B = 18;

  $: maxRate = Math.max(
    1024,
    ...samples.map((s) => Math.max(s.tx || 0, s.rx || 0))
  );

  function buildPoints(key) {
    if (!samples.length) return '';
    const plotW = W - PAD_L - PAD_R;
    const plotH = H - PAD_T - PAD_B;
    const count = Math.max(samples.length - 1, 1);
    return samples
      .map((s, idx) => {
        const x = PAD_L + (idx / count) * plotW;
        const val = s[key] || 0;
        const y = PAD_T + plotH - (val / maxRate) * plotH;
        return `${x.toFixed(1)},${y.toFixed(1)}`;
      })
      .join(' ');
  }

  function buildArea(key) {
    if (!samples.length) return '';
    const pts = buildPoints(key);
    const plotW = W - PAD_L - PAD_R;
    const count = Math.max(samples.length - 1, 1);
    const lastX = (PAD_L + (samples.length - 1) / count * plotW).toFixed(1);
    const bottomY = (H - PAD_B).toFixed(1);
    return `${PAD_L},${bottomY} ${pts} ${lastX},${bottomY}`;
  }

  $: txPoints = buildPoints('tx');
  $: rxPoints = buildPoints('rx');
  $: txArea = buildArea('tx');
  $: rxArea = buildArea('rx');
  $: latest = samples.length ? samples[samples.length - 1] : { tx: 0, rx: 0 };
</script>

<div class="card">
  <div class="card-header">
    <h2 class="card-title">Скорость трафика (окно 60 с)</h2>
    <div style="display:flex;gap:0.75rem;flex-wrap:wrap;font-size:0.82rem;">
      <span class="tabular" style="color:var(--tx-color);font-weight:600;">
        TX: {formatRate(latest.tx)}
      </span>
      <span class="tabular" style="color:var(--rx-color);font-weight:600;">
        RX: {formatRate(latest.rx)}
      </span>
      <span class="tabular" style="color:var(--text-muted);">
        Пик шкалы: {formatRate(maxRate)}
      </span>
    </div>
  </div>

  <svg
    viewBox="0 0 {W} {H}"
    style="width:100%;height:190px;display:block;overflow:visible;"
    role="img"
    aria-label="График скорости приёма и передачи"
  >
    <line x1={PAD_L} y1={PAD_T} x2={W - PAD_R} y2={PAD_T} stroke="var(--border)" stroke-dasharray="3 4" />
    <line x1={PAD_L} y1={(PAD_T + H - PAD_B) / 2} x2={W - PAD_R} y2={(PAD_T + H - PAD_B) / 2} stroke="var(--border)" stroke-dasharray="3 4" />
    <line x1={PAD_L} y1={H - PAD_B} x2={W - PAD_R} y2={H - PAD_B} stroke="var(--border)" />

    {#if samples.length > 1}
      <polygon points={rxArea} fill="var(--rx-color)" fill-opacity="0.12" />
      <polygon points={txArea} fill="var(--tx-color)" fill-opacity="0.12" />
      <polyline points={rxPoints} fill="none" stroke="var(--rx-color)" stroke-width="2.2" stroke-linejoin="round" />
      <polyline points={txPoints} fill="none" stroke="var(--tx-color)" stroke-width="2.2" stroke-linejoin="round" />
    {:else}
      <text x={W / 2} y={H / 2} text-anchor="middle" fill="var(--text-muted)" font-size="13">
        Ожидание телеметрии WebSocket...
      </text>
    {/if}
  </svg>
</div>
