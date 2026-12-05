<script>
  import { onMount } from 'svelte';
  import QRCode from 'qrcode';
  import { apiGet, apiPost, copyToClipboard } from '../lib/api.js';

  export let client = null;
  export let defaultHost = '';
  export let onClose = () => {};

  let hostOverride = '';
  let vkOverride = '';
  let uri = '';
  let qrSvg = '';
  let loading = false;
  let generatingVk = false;
  let generatingHash = false;
  let error = '';
  let copied = false;

  onMount(() => {
    hostOverride = defaultHost || '';
    if (client) {
      vkOverride = client.vk || '';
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
      if (vkOverride.trim()) q.set('vk', vkOverride.trim());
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
      const link = (res.vk || '').trim();
      if (!link) throw new Error('Сервер не вернул VK-режим');
      vkOverride = vkOverride.trim() ? `${vkOverride.trim()}\n${link}` : link;
      await refreshURI();
    } catch (e) {
      error = e.message;
    } finally {
      generatingVk = false;
    }
  }

  async function generateVkHash() {
    generatingHash = true;
    error = '';
    try {
      const res = await apiPost('/api/vk/teams/call?mint=1', {});
      const link = (res.join_link || '').trim();
      if (!link) throw new Error('Сервер не вернул хеш звонка');
      vkOverride = vkOverride.trim() ? `${vkOverride.trim()}\n${link}` : link;
      await refreshURI();
    } catch (e) {
      error = e.message;
    } finally {
      generatingHash = false;
    }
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
      <label for="qr-vk">VK Calls: ссылки или хеши звонков (по одному в строке, режим hash — без токена)</label>
      <div style="display:flex;gap:0.5rem;align-items:flex-start;">
        <textarea
          id="qr-vk"
          class="input mono"
          rows="2"
          bind:value={vkOverride}
          placeholder={'https://vk.com/call/join/…\nhttps://vk.com/call/join/…'}
          on:change={refreshURI}
          style="resize:vertical;"
        ></textarea>
        <button type="button" class="btn btn-sm" on:click={refreshURI}>Обновить</button>
      </div>
      <div style="display:flex;justify-content:flex-end;gap:0.5rem;margin-top:0.35rem;">
        <button
          type="button"
          class="btn btn-sm"
          disabled={generatingHash}
          on:click={generateVkHash}
          title="Создать звонок VK Teams на сервере и подставить его хеш (join_link) в профиль"
        >
          {generatingHash ? 'Генерация...' : 'Сгенерировать VK-хеш'}
        </button>
        <button
          type="button"
          class="btn btn-sm"
          disabled={generatingVk}
          on:click={enableVkTeams}
          title="Подставить маркер vkteams: клиент сам создаст звонок и получит TURN-учётки (VK отключил анонимный вход по чужим ссылкам)"
        >
          {generatingVk ? 'Генерация...' : 'Включить VK Teams (авто)'}
        </button>
      </div>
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
