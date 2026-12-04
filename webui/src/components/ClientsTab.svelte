<script>
  import QrModal from './QrModal.svelte';
  import { apiDelete, apiPatch, apiPost, formatBytes, formatTimestamp } from '../lib/api.js';

  export let clients = [];
  export let publicHost = '';
  export let onRefresh = async () => {};

  let newName = '';
  let newMode = 'direct';
  let busy = false;
  let error = '';
  let copiedId = '';
  let qrClient = null;

  async function addClient() {
    busy = true;
    error = '';
    try {
      const created = await apiPost('/api/clients', {
        name: newName.trim(),
        mode: newMode,
        host: publicHost.trim()
      });
      newName = '';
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
    try {
      await navigator.clipboard.writeText(c.uri);
      copiedId = c.id;
      setTimeout(() => { copiedId = ''; }, 1600);
    } catch {
      // Clipboard fallback ignored
    }
  }
</script>

{#if error}
  <div class="alert alert-error">{error}</div>
{/if}

<div class="card" style="margin-bottom:1rem;">
  <div class="card-header">
    <h2 class="card-title">Добавить клиентское устройство</h2>
  </div>
  <form on:submit|preventDefault={addClient} style="display:flex;gap:0.7rem;flex-wrap:wrap;align-items:flex-end;">
    <div class="field" style="flex:2;min-width:200px;margin-bottom:0;">
      <label for="new-client-name">Название устройства</label>
      <input
        id="new-client-name"
        class="input"
        type="text"
        bind:value={newName}
        placeholder="Например, Phone-1 или Laptop"
      />
    </div>
    <div class="field" style="flex:1;min-width:160px;margin-bottom:0;">
      <label for="new-client-mode">Режим по умолчанию</label>
      <select id="new-client-mode" class="select" bind:value={newMode}>
        <option value="direct">direct</option>
        <option value="turn">turn</option>
        <option value="auto">auto</option>
      </select>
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
                    {copiedId === c.id ? 'Скопировано' : 'URI'}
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
