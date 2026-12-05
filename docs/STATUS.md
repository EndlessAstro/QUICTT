# Статус проекта QUICTT

**Текущий этап:** Этап 5.1 (**`v0.2.2`** готов к релизу — исправлена сквозная передача IP-трафика поверх подключённой сессии: схема NDMS RCI `OpkgTun` + порядок F569, удаление DNS `REDIRECT` чёрной дыры + `rp_filter=0`, `InitialPacketSize: 1350` для RFC 9221 `1280`B дейтаграмм, плюс выбор Bootstrap DNS до подключения для «белых списков» и [`docs/TURN_PROVIDERS.md`](TURN_PROVIDERS.md))  
**Следующий шаг:** Этап 5.2 (Боевая проверка `v0.2.2` на роутере в среде Entware и на Android-клиенте)

---

## Прогресс по этапам

| Этап | Название | Статус | Заметки |
| :--- | :--- | :--- | :--- |
| **Этап 0** | Архитектура, протокол, дорожная карта и память | **ГОТОВО** | Созданы `AGENTS.md`, `README.md`, `ARCHITECTURE.md`, `PROTOCOL.md`, `ROADMAP.md`, `.gitignore`, `.gitattributes`, `LICENSE`. |
| **Этап 1** | Ядро протокола (`core/`) | **ГОТОВО** | Реализованы `obfs`, `protocol`, `liveness`, `transport`, `ClientEngine`, тесты и E2E. |
| **Этап 2** | Сервер для Entware и Linux VPS (`server/` + `scripts/`) | **ГОТОВО** | Реализованы `DualConn`, `config`, RCI `OpkgTun` (тег `QUICTT`), pure-Go `tun`, `daemon`, CLI и скрипты Entware (`install.sh`, `S99quictt`, netfilter-хук). |
| **Этап 3** | Встроенный Web UI на Svelte (`webui/` + `server/api/`) | **ГОТОВО** | Реализованы REST + WebSocket API (`/api/ws`), bcrypt-авторизация, кольцо логов, Svelte + Vite фронтенд (`go:embed`, темы, график трафика, QR-коды). |
| **Этап 4** | Android-приложение (`android/`), `gomobile` и Автопилот | **ГОТОВО** | Реализованы `0x04`/`0x05` stateless эхо-проба в `DualConn` + `ProbeDirectPath`, защита сокетов `SocketProtector`, гистерезис/cooldown Автопилота в `ModeManager`, `core/mobile/` мост и Android-клиент (Kotlin + Compose Material 3 + `VpnService` + `TileService` + модульные policy-классы + JUnit-тесты). |
| **Этап 5.1** | Облачная сборка `.ipk`, Android `.apk` и Release CI | **ГОТОВО** | Создан сборщик Entware `.ipk` (`scripts/entware/build-ipk.sh`), CI `Build Android Client` (`.aar` + Gradle тесты + `.apk`) и теговый `release.yml`. |
| **Этап 5.2** | Боевая обкатка на роутере (Entware) и телефоне | Ожидает пользователя | Установка `.ipk` / `install.sh` на роутер и проверка на мобильном устройстве. |

---

## Готовность окружения на ПК

- `Node.js` (v26.14.0) + `npm.cmd` — **Установлены**.
- `Git` (2.56.1) + `GitHub CLI` (`gh.exe`) — **Установлены и авторизованы** (`EndlessAstro`).
- `Go` (1.27.4) — **Установлен**.
- **Android SDK / NDK / `gomobile` / `tar --format=ustar`:** выполняются автоматически в облаке на GitHub Actions (`ubuntu-latest`).

---

## Журнал ключевых решений (Decision Log)

1. **Стек:** Go (`quic-go` + `pion/turn`) для ядра и сервера, Svelte + Vite (`go:embed`) для Web UI, Kotlin + Compose + `gomobile` для Android.
2. **Транспорт:** L3 `TUN` поверх **QUIC RFC 9221 Datagrams** + `Stream 0` (JSON), пул 4–8 RTT-рейтингуемых потоков с BBR и 5-tuple flow pinning.
3. **Защита от зависаний:** двусторонние дейтаграммы liveness `0x02`/`0x03` + защита от Android Doze (`freezeGap > 5s`), плюс stateless эхо-зондирование прямого пути `0x04`/`0x05`.
4. **Режимы подключения:** детерминированный ручной переключатель (`direct` / `turn`) и отключаемый `auto` (`FailThreshold=3`, `RecoverThreshold=2`, cooldown `20s`, учёт физической сети).
5. **Установка и терминология:** сервер устанавливается строго в среду **Entware** (`/opt`, пакеты `.ipk` или `install.sh`); локальный RCI роутера (`127.0.0.1:79/rci/`) используется только для регистрации `OpkgTunX` с тегом **`QUICTT`** (`-tag`) и `ip tcp adjust-mss pmtu`.
6. **Безопасность `gomobile` на Android 10+:** `core/mobile/tun_unix.go` дублирует переданный `VpnService` `fd` через `unix.Dup` во избежание падения `fdsan` при закрытии `ParcelFileDescriptor`, а все исходящие сокеты и DNS-запросы защищаются через `SocketProtector` (`VpnService.protect`).
7. **Чистая граница провайдеров TURN:** `TurnCredentialsProvider` изолирует ядро и Android-клиент от проприетарных API; поддерживаются стандартные `turn://` (RFC 5766) и внешний Android `ContentProvider` (`content://<authority>/credentials`).
