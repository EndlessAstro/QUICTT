<script>
  import { apiPost, apiPut } from '../lib/api.js';

  export let network = null;
  export let passwordRequired = false;
  export let onSaved = async () => {};
  export let onAuthChanged = async () => {};

  let publicHost = '';
  let interfaceTag = 'QUICTT';
  let mtu = 1280;
  let dnsText = '10.77.0.1';
  let listenAddr = '0.0.0.0:56000';
  let webUIAddr = '0.0.0.0:2223';

  let savingNet = false;
  let detectingHost = false;
  let netError = '';
  let netNotice = '';

  let currentPassword = '';
  let newPassword = '';
  let savingAuth = false;
  let authError = '';
  let authNotice = '';

  let loadedNonce = '';
  $: if (network && JSON.stringify(network) !== loadedNonce) {
    loadedNonce = JSON.stringify(network);
    publicHost = network.public_host || '';
    interfaceTag = network.interface_tag || 'QUICTT';
    mtu = network.mtu || 1280;
    dnsText = (network.dns || ['10.77.0.1']).join(', ');
    listenAddr = network.listen_addr || '0.0.0.0:56000';
    webUIAddr = network.web_ui_addr || '0.0.0.0:2223';
  }

  async function detectPublicHost() {
    detectingHost = true;
    netError = '';
    netNotice = '';
    try {
      const res = await apiPost('/api/network/detect', { apply: true });
      if (res.public_host) {
        publicHost = res.public_host;
        netNotice = `Определён адрес ${res.public_host} (источник: ${res.source}).`;
      }
      await onSaved();
    } catch (e) {
      netError = e.message;
    } finally {
      detectingHost = false;
    }
  }

  async function saveNetwork() {
    savingNet = true;
    netError = '';
    netNotice = '';
    try {
      const dns = dnsText
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);

      const res = await apiPut('/api/network', {
        public_host: publicHost.trim(),
        interface_tag: interfaceTag.trim(),
        mtu: Number(mtu),
        dns,
        listen_addr: listenAddr.trim(),
        web_ui_addr: webUIAddr.trim()
      });

      if (res.ndms_warning) {
        netNotice = `Сохранено, но обновление тега OpkgTun вернуло предупреждение: ${res.ndms_warning}`;
      } else if (res.restart_needed) {
        netNotice = 'Настройки сохранены. Для применения новых портов или MTU перезапустите службу сервера.';
      } else {
        netNotice = 'Сетевые настройки успешно сохранены.';
      }
      await onSaved();
    } catch (e) {
      netError = e.message;
    } finally {
      savingNet = false;
    }
  }

  async function updatePassword() {
    savingAuth = true;
    authError = '';
    authNotice = '';
    try {
      const res = await apiPost('/api/auth/password', {
        current_password: currentPassword,
        new_password: newPassword
      });
      currentPassword = '';
      newPassword = '';
      authNotice = res.password_required
        ? 'Пароль панели управления установлен.'
        : 'Защита паролем отключена.';
      await onAuthChanged();
    } catch (e) {
      authError = e.message;
    } finally {
      savingAuth = false;
    }
  }
</script>

<div class="grid-2">
  <div class="card">
    <div class="card-header">
      <h2 class="card-title">Сеть, MTU и тег интерфейса</h2>
      {#if network && network.ndms_managed}
        <span class="badge badge-success mono">{network.ndms_name}</span>
      {:else}
        <span class="badge badge-muted mono">{network ? network.tun_name : 'quictt0'}</span>
      {/if}
    </div>

    {#if netError}
      <div class="alert alert-error">{netError}</div>
    {/if}
    {#if netNotice}
      <div class="alert alert-success">{netNotice}</div>
    {/if}

    <form on:submit|preventDefault={saveNetwork}>
      <div class="field">
        <label for="net-host">Публичный хост (IP или домен DDNS для quictt://)</label>
        <div style="display:flex;gap:0.5rem;align-items:center;flex-wrap:wrap;">
          <input
            id="net-host"
            class="input mono"
            style="flex:1;min-width:180px;"
            type="text"
            bind:value={publicHost}
            placeholder="myrouter.example.org или 203.0.113.10"
          />
          <button type="button" class="btn" disabled={detectingHost} on:click={detectPublicHost}>
            {detectingHost ? 'Поиск...' : 'Автоопределение'}
          </button>
        </div>
      </div>

      <div class="grid-2-tight">
        <div class="field">
          <label for="net-tag">Системный тег интерфейса (OpkgTun description)</label>
          <input id="net-tag" class="input mono" type="text" bind:value={interfaceTag} />
        </div>
        <div class="field">
          <label for="net-mtu">TUN MTU (1180..1400)</label>
          <input id="net-mtu" class="input tabular" type="number" min="1180" max="1400" bind:value={mtu} />
        </div>
      </div>

      <div class="field">
        <label for="net-dns">DNS-серверы для клиентов (через запятую)</label>
        <input id="net-dns" class="input mono" type="text" bind:value={dnsText} placeholder="10.77.0.1, 1.1.1.1" />
      </div>

      <div class="grid-2-tight">
        <div class="field">
          <label for="net-listen">UDP адрес туннеля</label>
          <input id="net-listen" class="input mono" type="text" bind:value={listenAddr} />
        </div>
        <div class="field">
          <label for="net-webui">HTTP адрес Web UI</label>
          <input id="net-webui" class="input mono" type="text" bind:value={webUIAddr} />
        </div>
      </div>

      <button type="submit" class="btn btn-primary" disabled={savingNet}>
        {savingNet ? 'Сохранение...' : 'Сохранить настройки'}
      </button>
    </form>
  </div>

  <div style="display:flex;flex-direction:column;gap:1rem;">
    <div class="card">
      <div class="card-header">
        <h2 class="card-title">Параметры безопасности туннеля</h2>
      </div>
      <div class="field">
        <label for="cert-pin">SHA-256 отпечаток сертификата (cert_pin)</label>
        <input
          id="cert-pin"
          class="input mono"
          type="text"
          readonly
          value={network ? network.cert_pin : ''}
          on:focus={(e) => e.target.select()}
        />
      </div>
      <div class="field" style="margin-bottom:0;">
        <label for="subnet-info">Виртуальная подсеть туннеля</label>
        <input
          id="subnet-info"
          class="input mono"
          type="text"
          readonly
          value={network ? `${network.subnet_cidr} (шлюз ${network.server_ip})` : '10.77.0.0/24'}
        />
      </div>
    </div>

    <div class="card">
      <div class="card-header">
        <h2 class="card-title">Доступ к Web UI</h2>
        {#if passwordRequired}
          <span class="badge badge-success">Пароль включён</span>
        {:else}
          <span class="badge badge-warning">Без пароля</span>
        {/if}
      </div>

      {#if authError}
        <div class="alert alert-error">{authError}</div>
      {/if}
      {#if authNotice}
        <div class="alert alert-success">{authNotice}</div>
      {/if}

      <form on:submit|preventDefault={updatePassword}>
        {#if passwordRequired}
          <div class="field">
            <label for="pw-cur">Текущий пароль</label>
            <input id="pw-cur" class="input" type="password" bind:value={currentPassword} autocomplete="current-password" />
          </div>
        {/if}
        <div class="field">
          <label for="pw-new">Новый пароль (минимум 6 символов; пустое поле отключит пароль)</label>
          <input id="pw-new" class="input" type="password" bind:value={newPassword} autocomplete="new-password" />
        </div>
        <button type="submit" class="btn btn-primary" disabled={savingAuth}>
          {savingAuth ? 'Применение...' : 'Обновить пароль'}
        </button>
      </form>
    </div>
  </div>
</div>
