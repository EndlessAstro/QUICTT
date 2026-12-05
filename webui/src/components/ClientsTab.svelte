<script>
  import QrModal from './QrModal.svelte';
  import { apiDelete, apiPatch, apiPost, copyToClipboard, formatBytes, formatTimestamp } from '../lib/api.js';

  export let clients = [];
  export let publicHost = '';
  export let onRefresh = async () => {};

  let newName = '';
  let newVk = '';
  let busy = false;
  let generatingVk = false;
  let generatingHash = false;
  let detectingHost = false;
  let error = '';
  let copiedId = '';
  let qrClient = null;

  $: hostMissing = !publicHost || publicHost.trim() === '' || publicHost.trim() === '203.0.113.10';

  async function detectPublicHost() {
    detectingHost = true;
    error = '';
    try {
      await apiPost('/api/network/detect', { apply: true });
      await onRefresh();
    } catch (e) {
      error = e.message;
    } finally {
      detectingHost = false;
    }
  }

  async function enableVkTeams() {
    generatingVk = true;
    error = '';
    try {
      const res = await apiPost('/api/vk/teams/call', {});
      const link = (res.vk || '').trim();
      if (!link) throw new Error('Сервер не вернул VK-режим');
      // VK disabled anonymous call joins, so the server provisions the
      // self-minting VK Teams marker instead of a dead call hash.
      newVk = newVk.trim() ? `${newVk.trim()}\n${link}` : link;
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
      newVk = newVk.trim() ? `${newVk.trim()}\n${link}` : link;
    } catch (e) {
      error = e.message;
    } finally {
      generatingHash = false;
    }
  }

  async function addClient() {
    busy = true;
    error = '';
    try {
      const created = await apiPost('/api/clients', {
        name: newName.trim(),
        host: publicHost.trim(),
        vk: newVk.trim()
      });
      newName = '';
      newVk = '';
      await onRefresh();
      qrClient = created;
    } catch (e) {
      error = e.message;
    } finally {
      busy = false;
    }
  }

  async function toggleDisabled(c) {
    error = '';
    try {
      await apiPatch(`/api/clients/${encodeURIComponent(c.id)}`, {
        disabled: !c.disabled
      });
      await onRefresh();
    } catch (e) {
      error = e.message;
    }
  }

  async function removeClient(c) {
    if (!window.confirm(`Удалить профиль «${c.name}» (${c.assigned_ip})?`)) return;
    error = '';
    try {
      await apiDelete(`/api/clients/${encodeURIComponent(c.id)}`);
      await onRefresh();
    } catch (e) {
      error = e.message;
    }
  }

  async function copyURI(c) {
    if (!c.uri) return;
    const ok = await copyToClipboard(c.uri);
    if (ok) {
      copiedId = c.id;
      setTimeout(() => { copiedId = ''; }, 1800);
    } else {
      error = 'Браузер запретил доступ к буферу обмена — откройте QR и скопируйте строку вручную.';
    }
  }
</script>

{#if error}
  <div class="alert alert-error">{error}</div>
{/if}

{#if hostMissing}
  <div class="alert alert-info" style="display:flex;align-items:center;justify-content:space-between;gap:0.75rem;flex-wrap:wrap;">
    <span>Внешний IP или DDNS-домен роутера ещё не задан — ссылки <span class="mono">quictt://</span> будут использовать адрес-заглушку.</span>
    <button type="button" class="btn btn-sm btn-primary" disabled={detectingHost} on:click={detectPublicHost}>
      {detectingHost ? 'Определение...' : 'Определить внешний IP'}
    </button>
  </div>
{/if}

<div class="card" style="margin-bottom:1rem;">
  <div class="card-header">
    <h2 class="card-title">Добавить клиентское устройство</h2>
    <span class="badge badge-muted">1 ключ = единый профиль (режим выбирается на клиенте)</span>
  </div>
  <form on:submit|preventDefault={addClient} style="display:flex;gap:0.7rem;flex-wrap:wrap;align-items:flex-end;">
    <div class="field" style="flex:1;min-width:220px;margin-bottom:0;">
      <label for="new-client-name">Название устройства</label>
      <input
        id="new-client-name"
        class="input"
        type="text"
        bind:value={newName}
        placeholder="Например, Phone-1 или Laptop"
      />
    </div>
    <div class="field" style="flex:1;min-width:260px;margin-bottom:0;">
      <label for="new-client-vk">VK Calls: ссылки или хеши звонков (по одному в строке, необязательно)</label>
      <textarea
        id="new-client-vk"
        class="input mono"
        rows="2"
        bind:value={newVk}
        placeholder={'https://vk.com/call/join/…\nhttps://vk.com/call/join/…'}
        style="resize:vertical;"
      ></textarea>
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
    <button type="submit" class="btn btn-primary" disabled={busy}>
      {busy ? 'Создание...' : 'Создать профиль'}
    </button>
  </form>
</div>

<div class="card">
  <div class="card-header">
    <h2 class="card-title">Зарегистрированные клиенты ({clients.length})</h2>
    <button type="button" class="btn btn-sm" on:click={onRefresh}>Обновить</button>
  </div>

  {#if clients.length === 0}
    <p style="color:var(--text-muted);margin:0.25rem 0;">Клиенты ещё не созданы.</p>
  {:else}
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Устройство</th>
            <th>IP</th>
            <th>Состояние</th>
            <th>Трафик (TX / RX)</th>
            <th>Последняя активность</th>
            <th>Действия</th>
          </tr>
        </thead>
        <tbody>
          {#each clients as c}
            <tr>
              <td>
                <div style="font-weight:600;">{c.name}</div>
                <div class="mono" style="font-size:0.75rem;color:var(--text-muted);">{c.id}</div>
              </td>
              <td class="mono">{c.assigned_ip}</td>
              <td>
                {#if c.disabled}
                  <span class="badge badge-danger">Отключён</span>
                {:else if c.online}
                  <span class="badge badge-success">Онлайн ({c.active_streams} · {c.mode || 'direct'})</span>
                {:else}
                  <span class="badge badge-muted">Офлайн</span>
                {/if}
              </td>
              <td class="tabular">
                {formatBytes(c.tx_bytes)} / {formatBytes(c.rx_bytes)}
              </td>
              <td class="tabular" style="color:var(--text-muted);">{formatTimestamp(c.last_seen)}</td>
              <td>
                <div class="row-actions">
                  <button type="button" class="btn btn-sm" on:click={() => { qrClient = c; }}>QR</button>
                  <button type="button" class="btn btn-sm" on:click={() => copyURI(c)}>
                    {copiedId === c.id ? 'Скопировано!' : 'Копировать URI'}
                  </button>
                  <button type="button" class="btn btn-sm" on:click={() => toggleDisabled(c)}>
                    {c.disabled ? 'Включить' : 'Отключить'}
                  </button>
                  <button type="button" class="btn btn-sm btn-danger" on:click={() => removeClient(c)}>Удалить</button>
                </div>
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

{#if qrClient}
  <QrModal
    client={qrClient}
    defaultHost={publicHost}
    onClose={() => { qrClient = null; }}
  />
{/if}
