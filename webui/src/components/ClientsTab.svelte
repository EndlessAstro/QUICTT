<script>
  import QrModal from './QrModal.svelte';
  import { apiDelete, apiPatch, apiPost, copyToClipboard, formatBytes, formatTimestamp } from '../lib/api.js';

  export let clients = [];
  export let publicHost = '';
  export let onRefresh = async () => {};

  let newName = '';
  let vkTeams = false;
  let busy = false;
  let generatingVk = false;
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
      if ((res.vk || '').trim() !== 'vkteams') throw new Error('Сервер не вернул режим VK Teams');
      // VK disabled anonymous call joins, so a profile only ever carries the
      // self-minting VK Teams marker — never a call link or a hash.
      vkTeams = true;
    } catch (e) {
      error = e.message;
    } finally {
      generatingVk = false;
    }
  }

  async function addClient() {
    busy = true;
    error = '';
    try {
      const created = await apiPost('/api/clients', {
        name: newName.trim(),
        host: publicHost.trim(),
        vk: vkTeams ? 'vkteams' : ''
      });
      newName = '';
      vkTeams = false;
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
      <label for="new-client-vk">Режим VK (необязательно)</label>
      <div style="display:flex;gap:0.5rem;align-items:center;flex-wrap:wrap;">
        {#if vkTeams}
          <span class="badge badge-success">VK Teams (авто)</span>
          <button type="button" class="btn btn-sm" on:click={() => { vkTeams = false; }}>Убрать</button>
        {:else}
          <button
            type="button"
            class="btn btn-sm"
            disabled={generatingVk}
            on:click={enableVkTeams}
            title="Клиент сам создаст звонок VK Teams и получит TURN-учётки (VK отключил анонимный вход по чужим ссылкам)"
          >
            {generatingVk ? 'Генерация...' : 'Включить VK Teams (авто)'}
          </button>
        {/if}
      </div>
      <p style="margin:0;color:var(--text-muted);font-size:0.78rem;">
        Ссылки и токены в профиль не попадают: клиент создаёт звонок сам.
      </p>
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
