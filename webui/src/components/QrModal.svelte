<script>
  import { onMount } from 'svelte';
  import QRCode from 'qrcode';
  import { apiGet, apiPost, copyToClipboard } from '../lib/api.js';

  export let client = null;
  export let defaultHost = '';
  export let onClose = () => {};

  let hostOverride = '';
  let uri = '';
  let qrSvg = '';
  let loading = false;
  let generatingVk = false;
  let vkTeams = false;
  let error = '';
  let copied = false;

  onMount(() => {
    hostOverride = defaultHost || '';
    if (client) {
      vkTeams = !!client.vk;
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
      // VK Teams is a marker, never a link: the client mints its own call.
      if (vkTeams) q.set('vk', 'vkteams');
      const qs = q.toString();
      const res = await apiGet(`/api/clients/${encodeURIComponent(client.id)}/uri${qs ? `?${qs}` : ''}`);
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

  async function enableVkTeams() {
    generatingVk = true;
    error = '';
    try {
      const res = await apiPost('/api/vk/teams/call', {});
      if ((res.vk || '').trim() !== 'vkteams') throw new Error('Сервер не вернул режим VK Teams');
      vkTeams = true;
      await refreshURI();
    } catch (e) {
      error = e.message;
    } finally {
      generatingVk = false;
    }
  }

  async function disableVkTeams() {
    vkTeams = false;
    await refreshURI();
  }

  async function copyURI() {
    if (!uri) return;
    const ok = await copyToClipboard(uri);
    if (ok) {
      copied = true;
      setTimeout(() => { copied = false; }, 1800);
    } else {
      error = 'Выделите строку профиля выше и скопируйте (Ctrl+C).';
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

    <div class="field">
      <label for="qr-host">Внешний адрес сервера (IP / DDNS)</label>
      <div style="display:flex;gap:0.5rem;align-items:center;">
        <input
          id="qr-host"
          class="input mono"
          type="text"
          bind:value={hostOverride}
          placeholder="203.0.113.10"
          on:change={refreshURI}
        />
        <button type="button" class="btn btn-sm" on:click={refreshURI}>Обновить</button>
      </div>
    </div>

    <div class="field">
      <label for="qr-vk">Режим VK</label>
      <div style="display:flex;gap:0.5rem;align-items:center;flex-wrap:wrap;">
        {#if vkTeams}
          <span class="badge badge-success">VK Teams (авто) включён</span>
          <button type="button" class="btn btn-sm" on:click={disableVkTeams}>Выключить</button>
        {:else}
          <button
            type="button"
            class="btn btn-sm"
            disabled={generatingVk}
            on:click={enableVkTeams}
            title="Клиент сам создаст звонок и получит TURN-учётки (VK отключил анонимный вход по чужим ссылкам)"
          >
            {generatingVk ? 'Генерация...' : 'Включить VK Teams (авто)'}
          </button>
        {/if}
      </div>
      <p style="margin:0;color:var(--text-muted);font-size:0.78rem;">
        Профиль не содержит ни ссылки на звонок, ни токена: клиент регистрируется как анонимный гость VK Teams,
        сам создаёт звонок и получает TURN-учётки при подключении.
      </p>
    </div>

    <div class="qr-box">
      {#if loading}
        <span style="color:#475569;padding:4rem 0;">Генерация QR...</span>
      {:else if qrSvg}
        {@html qrSvg}
      {/if}
    </div>

    <div class="field" style="margin-bottom:0.7rem;">
      <label for="qr-uri">Строка профиля quictt:// (режим Direct / TURN / Автопилот выбирается в приложении)</label>
      <input id="qr-uri" class="input mono" type="text" readonly value={uri} on:focus={(e) => e.target.select()} />
    </div>

    <div style="display:flex;justify-content:flex-end;gap:0.5rem;">
      <button type="button" class="btn btn-primary" on:click={copyURI}>
        {copied ? 'Скопировано!' : 'Копировать URI'}
      </button>
    </div>
  </div>
</div>
