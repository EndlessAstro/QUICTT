<script>
  import { apiPost } from '../lib/api.js';

  export let onSuccess = async () => {};

  let password = '';
  let loading = false;
  let error = '';

  async function submit() {
    loading = true;
    error = '';
    try {
      await apiPost('/api/auth/login', { password });
      password = '';
      await onSuccess();
    } catch (e) {
      error = e.message;
    } finally {
      loading = false;
    }
  }
</script>

<div style="min-height:100vh;display:flex;align-items:center;justify-content:center;padding:1rem;">
  <div class="card" style="max-width:380px;width:100%;padding:1.5rem;">
    <div style="margin-bottom:1rem;">
      <h1 style="margin:0 0 0.25rem;font-size:1.15rem;">QUICTT — Авторизация</h1>
      <p style="margin:0;color:var(--text-muted);font-size:0.85rem;">Введите пароль панели управления сервером.</p>
    </div>

    {#if error}
      <div class="alert alert-error">{error}</div>
    {/if}

    <form on:submit|preventDefault={submit}>
      <div class="field">
        <label for="login-pw">Пароль</label>
        <input id="login-pw" class="input" type="password" bind:value={password} autocomplete="current-password" required />
      </div>
      <button type="submit" class="btn btn-primary" style="width:100%;" disabled={loading}>
        {loading ? 'Проверка...' : 'Войти'}
      </button>
    </form>
  </div>
</div>
