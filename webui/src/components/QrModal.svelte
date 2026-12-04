<script>
  import { onMount } from 'svelte';
  import QRCode from 'qrcode';
  import { apiGet } from '../lib/api.js';

  export let client = null;
  export let defaultHost = '';
  export let onClose = () => {};

  let mode = 'direct';
  let hostOverride = '';
  let uri = '';
  let qrSvg = '';
  let loading = false;
  let error = '';
  let copied = false;

  onMount(() => {
    hostOverride = defaultHost || '';
    if (client) {
      uri = client.uri || '';
      refreshURI();
    }
  });

  async function refreshURI() {
    if (!client) return;
    loading = true;
    error = '';
    try {
      const q = new URLSearchParams();
      if (hostOverride.trim()) q.set('host', hostOverride.trim());
      if (mode) q.set('mode', mode);
      const res = await apiGet(`/api/clients/${encodeURIComponent(client.id)}/uri?${q.toString()}`);
      uri = res.uri;
      qrSvg = await QRCode.toString(uri, {
        type: 'svg',
        margin: 1,
        width: 240,
        color: {
          dark: '#0b0f14',
          light: '#ffffff'
        }
      });
    } catch (e) {
      error = e.message;
    } finally {
      loading = false;
    }
  }

  async function copyURI() {
    if (!uri) return;
    try {
      await navigator.clipboard.writeText(uri);
      copied = true;
      setTimeout(() => { copied = false; }, 1800);
    } catch {
      // Fallback ignored
    }
  }
</script>

<div class="modal-backdrop" role="presentation" on:click|self={onClose}>
  <div class="modal" role="dialog" aria-modal="true" aria-label="Профиль клиента QR">
    <div class="card-header">
      <h2 class="card-title">Профиль: {client ? client.name : ''}</h2>
      <button type="button" class="btn btn-sm" on:click={onClose}>Закрыть</button>
    </div>

    {#if error}
      <div class="alert alert-error">{error}</div>
    {/if}

    <div class="grid-2" style="grid-template-columns:1fr 1fr;gap:0.65rem;">
      <div class="field">
        <label for="qr-mode">Режим транспорта</label>
        <select id="qr-mode" class="select" bind:value={mode} on:change={refreshURI}>
          <option value="direct">direct (прямой QUIC)</option>
          <option value="turn">turn (пул TURN)</option>
          <option value="auto">auto (автопереключение)</option>
        </select>
      </div>
      <div class="field">
        <label for="qr-host">Адрес сервера (IP / DDNS)</label>
        <input
          id="qr-host"
          class="input mono"
          type="text"
          bind:value={hostOverride}
          placeholder="203.0.113.10"
          on:change={refreshURI}
        />
      </div>
    </div>

    <div style="display:flex;justify-content:center;background:#ffffff;border-radius:10px;padding:0.75rem;margin:0.4rem 0 0.85rem;">
      {#if loading}
        <span style="color:#475569;padding:4rem 0;">Генерация QR...</span>
      {:else if qrSvg}
        {@html qrSvg}
      {/if}
    </div>

    <div class="field" style="margin-bottom:0.7rem;">
      <label for="qr-uri">Строка профиля quictt://</label>
      <input id="qr-uri" class="input mono" type="text" readonly value={uri} on:focus={(e) => e.target.select()} />
    </div>

    <div style="display:flex;justify-content:flex-end;gap:0.5rem;">
      <button type="button" class="btn btn-primary" on:click={copyURI}>
        {copied ? 'Скопировано' : 'Копировать URI'}
      </button>
    </div>
  </div>
</div>
