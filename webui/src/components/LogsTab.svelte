<script>
  import { afterUpdate } from 'svelte';
  import { apiGet, copyToClipboard } from '../lib/api.js';

  export let logs = [];
  export let currentVersion = 'dev';
  export let onClearLogs = () => {};

  let filterText = '';
  let autoScroll = true;
  let logBoxEl = null;

  let checking = false;
  let updateInfo = null;
  let checkError = '';
  let copiedLogs = false;

  $: filteredLogs = filterText.trim()
    ? logs.filter((l) => l.toLowerCase().includes(filterText.trim().toLowerCase()))
    : logs;

  afterUpdate(() => {
    if (autoScroll && logBoxEl) {
      logBoxEl.scrollTop = logBoxEl.scrollHeight;
    }
  });

  async function checkUpdates() {
    checking = true;
    checkError = '';
    try {
      updateInfo = await apiGet('/api/updates');
      if (updateInfo.error) {
        checkError = updateInfo.error;
      }
    } catch (e) {
      checkError = e.message;
    } finally {
      checking = false;
    }
  }

  async function copyLogs() {
    const ok = await copyToClipboard(filteredLogs.join('\n'));
    if (ok) {
      copiedLogs = true;
      setTimeout(() => { copiedLogs = false; }, 1600);
    }
  }
</script>

<div class="card" style="margin-bottom:1rem;">
  <div class="card-header">
    <div>
      <h2 class="card-title">Обновления сервера (GitHub Releases)</h2>
      <div style="font-size:0.82rem;color:var(--text-muted);margin-top:0.2rem;">
        Текущая версия сборки: <span class="mono">{currentVersion}</span>
      </div>
    </div>
    <button type="button" class="btn btn-primary" disabled={checking} on:click={checkUpdates}>
      {checking ? 'Проверка...' : 'Проверить обновления'}
    </button>
  </div>

  {#if checkError}
    <div class="alert alert-error">{checkError}</div>
  {:else if updateInfo}
    {#if updateInfo.update_available}
      <div class="alert alert-info">
        Доступен новый релиз <strong class="mono">{updateInfo.latest_version}</strong>
        {#if updateInfo.release_url}
          · <a href={updateInfo.release_url} target="_blank" rel="noreferrer" style="color:inherit;text-decoration:underline;">Открыть страницу релиза</a>
        {/if}
      </div>
    {:else if updateInfo.latest_version}
      <div class="alert alert-success">
        Установлена актуальная версия ({updateInfo.latest_version}).
      </div>
    {:else}
      <div class="alert alert-info">
        {updateInfo.message || 'Опубликованные релизы ещё не найдены.'}
      </div>
    {/if}
  {/if}
</div>

<div class="card">
  <div class="card-header">
    <h2 class="card-title">Журнал событий ({filteredLogs.length})</h2>
    <div style="display:flex;gap:0.45rem;flex-wrap:wrap;align-items:center;">
      <input
        class="input"
        style="width:190px;padding:0.32rem 0.6rem;font-size:0.8rem;"
        type="text"
        bind:value={filterText}
        placeholder="Фильтр логов..."
      />
      <label style="display:inline-flex;align-items:center;gap:0.3rem;font-size:0.8rem;color:var(--text-muted);cursor:pointer;">
        <input type="checkbox" bind:checked={autoScroll} />
        Автопрокрутка
      </label>
      <button type="button" class="btn btn-sm" on:click={copyLogs}>
        {copiedLogs ? 'Скопировано!' : 'Копировать'}
      </button>
      <button type="button" class="btn btn-sm" on:click={onClearLogs}>Очистить</button>
    </div>
  </div>

  <div class="log-box mono" bind:this={logBoxEl}>
    {#if filteredLogs.length === 0}
      <span style="color:var(--text-muted);">Записей в журнале пока нет.</span>
    {:else}
      {#each filteredLogs as line}
        <div>{line}</div>
      {/each}
    {/if}
  </div>
</div>
