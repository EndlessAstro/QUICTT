<script>
  import { onDestroy, onMount } from 'svelte';
  import { apiGet, apiPost, connectWebSocket } from './lib/api.js';
  import LoginView from './components/LoginView.svelte';
  import DashboardTab from './components/DashboardTab.svelte';
  import ClientsTab from './components/ClientsTab.svelte';
  import NetworkTab from './components/NetworkTab.svelte';
  import LogsTab from './components/LogsTab.svelte';

  let activeTab = 'dashboard';
  let theme = 'dark';
  let loading = true;
  let passwordRequired = false;
  let authenticated = true;
  let error = '';

  let status = null;
  let clients = [];
  let network = null;
  let logs = [];
  let telemetry = null;
  let samples = [];
  let wsState = 'disconnected';
  let disconnectWS = null;

  function applyTheme(next) {
    theme = next;
    document.documentElement.setAttribute('data-theme', next);
    try {
      localStorage.setItem('quictt_theme', next);
    } catch {
      // Storage disabled
    }
  }

  function toggleTheme() {
    applyTheme(theme === 'dark' ? 'light' : 'dark');
  }

  function startStream() {
    if (disconnectWS) disconnectWS();
    disconnectWS = connectWebSocket(
      (msg) => {
        if (msg.type === 'telemetry') {
          telemetry = msg;
          samples = [...samples.slice(-59), { tx: msg.tx_rate_bps, rx: msg.rx_rate_bps }];
        } else if (msg.type === 'log' && msg.line) {
          logs = [...logs.slice(-249), msg.line];
        }
      },
      (state) => {
        wsState = state;
      }
    );
  }

  async function loadAllData() {
    error = '';
    try {
      const [st, cl, nw, lg] = await Promise.all([
        apiGet('/api/status'),
        apiGet('/api/clients'),
        apiGet('/api/network'),
        apiGet('/api/logs')
      ]);
      status = st;
      clients = cl.clients || [];
      network = nw;
      logs = lg.lines || [];
      startStream();
    } catch (e) {
      if (e.status === 401) {
        authenticated = false;
        if (disconnectWS) disconnectWS();
        return;
      }
      error = e.message;
    }
  }

  async function refreshAuthAndData() {
    loading = true;
    try {
      const auth = await apiGet('/api/auth/status');
      passwordRequired = Boolean(auth.password_required);
      authenticated = Boolean(auth.authenticated);
      if (authenticated) {
        await loadAllData();
      }
    } catch (e) {
      error = e.message;
    } finally {
      loading = false;
    }
  }

  async function refreshClientsAndStatus() {
    try {
      const [st, cl, nw] = await Promise.all([apiGet('/api/status'), apiGet('/api/clients'), apiGet('/api/network')]);
      status = st;
      clients = cl.clients || [];
      network = nw;
    } catch (e) {
      error = e.message;
    }
  }

  async function refreshNetwork() {
    try {
      const [st, nw] = await Promise.all([apiGet('/api/status'), apiGet('/api/network')]);
      status = st;
      network = nw;
    } catch (e) {
      error = e.message;
    }
  }

  async function logout() {
    await apiPost('/api/auth/logout', {});
    if (disconnectWS) disconnectWS();
    authenticated = false;
  }

  onMount(() => {
    try {
      const savedTheme = localStorage.getItem('quictt_theme');
      if (savedTheme === 'light' || savedTheme === 'dark') {
        applyTheme(savedTheme);
      } else {
        applyTheme('dark');
      }
    } catch {
      applyTheme('dark');
    }
    refreshAuthAndData();
  });

  onDestroy(() => {
    if (disconnectWS) disconnectWS();
  });
</script>

{#if loading}
  <div style="min-height:100vh;display:flex;align-items:center;justify-content:center;color:var(--text-muted);">
    Загрузка панели управления QUICTT...
  </div>
{:else if !authenticated}
  <LoginView onSuccess={refreshAuthAndData} />
{:else}
  <div class="shell">
    <header class="topbar">
      <div class="topbar-inner">
        <div class="brand">
          <span class="brand-mark" aria-hidden="true">
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2">
              <path d="M12 2L3 7v6c0 5.55 3.84 10.74 9 12 5.16-1.26 9-6.45 9-12V7l-9-5z" />
            </svg>
          </span>
          <span>QUICTT</span>
          <span class="badge {wsState === 'connected' ? 'badge-success' : 'badge-muted'}">
            {wsState === 'connected' ? 'LIVE' : 'ОФЛАЙН'}
          </span>
        </div>

        <nav class="nav-tabs" aria-label="Разделы панели">
          <button
            type="button"
            class="nav-btn {activeTab === 'dashboard' ? 'active' : ''}"
            on:click={() => { activeTab = 'dashboard'; }}
          >
            Дашборд
          </button>
          <button
            type="button"
            class="nav-btn {activeTab === 'clients' ? 'active' : ''}"
            on:click={() => { activeTab = 'clients'; }}
          >
            Клиенты
          </button>
          <button
            type="button"
            class="nav-btn {activeTab === 'network' ? 'active' : ''}"
            on:click={() => { activeTab = 'network'; }}
          >
            Сеть и тег
          </button>
          <button
            type="button"
            class="nav-btn {activeTab === 'logs' ? 'active' : ''}"
            on:click={() => { activeTab = 'logs'; }}
          >
            Логи и обновления
          </button>
        </nav>

        <div class="topbar-actions">
          <button type="button" class="btn btn-sm" on:click={toggleTheme}>
            {theme === 'dark' ? 'Светлая тема' : 'Тёмная тема'}
          </button>
          {#if passwordRequired}
            <button type="button" class="btn btn-sm" on:click={logout}>Выход</button>
          {/if}
        </div>
      </div>
    </header>

    <main class="main-content">
      {#if error}
        <div class="alert alert-error">{error}</div>
      {/if}

      {#if activeTab === 'dashboard'}
        <DashboardTab {status} {telemetry} {samples} />
      {:else if activeTab === 'clients'}
        <ClientsTab
          {clients}
          publicHost={network ? network.public_host : ''}
          onRefresh={refreshClientsAndStatus}
        />
      {:else if activeTab === 'network'}
        <NetworkTab
          {network}
          {status}
          {passwordRequired}
          onSaved={refreshNetwork}
          onAuthChanged={refreshAuthAndData}
        />
      {:else if activeTab === 'logs'}
        <LogsTab
          {logs}
          currentVersion={status ? status.version : 'dev'}
          onClearLogs={() => { logs = []; }}
        />
      {/if}
    </main>
  </div>
{/if}
