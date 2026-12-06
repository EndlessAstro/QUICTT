# QUICTT Implementation Plan (Roadmap)

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:subagent-driven-development` (recommended) or `superpowers:executing-plans` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. Also read `AGENTS.md` and `docs/STATUS.md` before starting any phase.

**Goal:** Построить полностью рабочий, отказоустойчивый open-source VPN-стек **QUICTT** на базе **QUIC (RFC 9221 Datagrams)** и **TURN**, включающий общее Go-ядро (`core/`), сервер под **Netcraze Ultra NC-1812 (Entware)** и VPS (`server/`), встроенный Web UI на Svelte (`webui/`), собственное Android-приложение (`android/`), а также автосборку в **GitHub Actions** и однострочный установщик (`scripts/`).

**Architecture:** Трёхуровневая архитектура: 1) общее Go-ядро (`core/`) с обфускацией, QUIC-датаграммами, двусторонним шумовым liveness и RTT-пулом из 4–8 потоков поверх абстракции `TurnCredentialsProvider`; 2) сервер (`server/` + `webui/`) с авторегистрацией `OpkgTunX` (тег `QUICTT`) в Netcraze RCI для перехвата в `firc` и устойчивостью к перезаписи `netfilter`; 3) нативный Android-клиент (Kotlin + Compose + `gomobile` `.aar`) с ручным переключением режимов (`direct` / `turn`) и отключаемым `Автопилотом`.

**Tech Stack:** Go 1.24+, `github.com/quic-go/quic-go`, `github.com/pion/turn`, Svelte + Vite (`go:embed`), Kotlin + Jetpack Compose (Material 3) + `gomobile`, GitHub Actions, Entware `opkg` / BusyBox `sh`.

**Spec:** [`docs/ARCHITECTURE.md`](ARCHITECTURE.md), [`docs/PROTOCOL.md`](PROTOCOL.md)

---

## Global Constraints

- Версия языка Go: `1.24+` (единый `go.mod` в корне или мультимодульная структура с `core/` и `server/`).
- Порты по умолчанию: UDP туннель `56000`, Web UI `2223` (не пересекается с `awg-manager` на `2222` и `firc` на `666`).
- Подсеть туннеля по умолчанию: `10.77.0.0/24` (сервер `10.77.0.1`, клиенты с `10.77.0.2`), TUN MTU по умолчанию `1280` (диапазон `1180..1400`).
- Системный тег интерфейса в Netcraze по умолчанию: `QUICTT` (настраивается в Web UI; слот `OpkgTunX` определяется динамически).
- Кросс-компиляция сервера: `linux/arm64` (Netcraze NC-1812), `linux/armv7`, `linux/mipsel` (`GOMIPS=softfloat`), `linux/amd64` (VPS), с поддержкой `GOMEMLIMIT`.
- Изоляция провайдеров: `TurnCredentialsProvider` в `core/` и Android не содержит хардкода закрытых API или обходов капч; поддерживаются стандартный `turn://` (RFC 5766) и внешние GPLv3-провайдеры.
- Приватность: в коде, тестах и примерах запрещены реальные IP, домены, MAC-адреса, пароли и серийные номера (использовать `203.0.113.10`, `myrouter.netcraze.pro`).

---

## Review Focus

1. **Пробуждение Android из Doze (> 5 сек между тиками):** без защиты `freezeGap` все потоки ошибочно считаются мёртвыми и массово переподключаются; ожидается выдача `livenessWakeWindow = 5s` и мгновенная отправка `0x02` probe (тест в Task 1.3).
2. **Перезапись правил файрвола прошивкой Netcraze при переподключении WAN:** без хука `/opt/etc/ndm/netfilter.d/` интерфейс перестаёт пропускать трафик в `firc`; ожидается идемпотентное восстановление цепочек `QUICTT_` (тест в Task 2.3).
3. **Активное сканирование порта `56000` (DPI / сканеры РКН):** пакеты с неверным `obfs_key` или мусорные UDP-пакеты обязаны отбрасываться с **0 байтами ответа** (тест в Task 1.1).
4. **Конфликт индексов `OpkgTun` с `awg-manager`:** если `OpkgTun0` уже занят, сервер обязан выбрать первый свободный слот и не перезаписать чужой интерфейс (тест в Task 2.2).
5. **Деградация 1 из N TURN-потоков (причина зависания фото/ГС Telegram и YouTube):** при росте потерь/RTT на одном потоке закреплённые 5-tuple соединения обязаны мгновенно мигрировать на лучший здоровый поток без обрыва VPN (тест в Task 1.4).

---

## Phase 1: Ядро протокола QUICTT (`core/`)

**File Map:**
- `go.mod`, `core/protocol/frames.go`, `core/protocol/uri.go`
- `core/obfs/direct.go`, `core/obfs/rtp.go`
- `core/liveness/planner.go`
- `core/transport/quic_conn.go`, `core/transport/pool.go`, `core/transport/turn_provider.go`, `core/transport/mode_manager.go`
- `core/engine.go`

### Task 1.1: Обфускация пакетов и защита от активного зондирования
**Files:**
- Create: `go.mod`, `core/obfs/direct.go`, `core/obfs/rtp.go`
- Test: `core/obfs/obfs_test.go`

**Interfaces:**
- Produces: `WrapDirectPacketConn(pc net.PacketConn, obfsKey []byte) net.PacketConn`, `WrapRTPPacketConn(pc net.PacketConn, ssrc uint32, pt uint8, obfsKey []byte) net.PacketConn`

- [x] **Step 1: Write failing tests** — `TestDirectObfsRoundTrip`, `TestDirectObfsSilentDropOnGarbageAndWrongKey` (проверяет, что битый пакет / чужой ключ отбрасывается внутри `ReadFrom` и не отправляет ни одного байта в ответ на `WriteTo`), `TestRTPObfsHeaderFormat` (проверяет `V=2`, `PT=111`, монотонный `Seq` и `SSRC`).
- [x] **Step 2: Run test to verify failure** — `go test ./core/obfs/...` -> FAIL (packages not defined).
- [x] **Step 3: Implement `core/obfs/direct.go` and `core/obfs/rtp.go`** — HKDF-SHA256 вывод `K_obfs`, `ChaCha20-Poly1305` с 12-байтным nonce для `direct`, 12-байтный RTP-заголовок + быстрый XOR-стрим для `turn`, отправка 2–4 junk-пакетов при старте `direct`.
- [x] **Step 4: Run tests and verify pass** — `go test -v ./core/obfs/...` -> PASS.
- [x] **Step 5: Commit** — `git commit -m "feat(core): add direct stealth and RTP packet obfuscation"`

### Task 1.2: Кодек протокола, RFC 9221 дейтаграммы и `quictt://` URI
**Files:**
- Create: `core/protocol/frames.go`, `core/protocol/uri.go`
- Test: `core/protocol/protocol_test.go`

**Interfaces:**
- Produces: `Profile`, `EncodeURI(Profile) (string, error)`, `DecodeURI(string) (Profile, error)`, `WriteControlFrame(io.Writer, any) error`, `ReadControlFrame(io.Reader, any) error`, константы `FrameIPPacket = 0x01`, `FrameNoisePing = 0x02`, `FrameNoisePong = 0x03`, `FramePathProbe = 0x04`.

- [x] **Step 1: Write failing tests** — round-trip для `quictt://` (с доменом `myrouter.netcraze.pro` и IP `203.0.113.10`), валидация `MTU` (`1180..1400`), проверка сериализации JSON-кадров `Stream 0` с 4-байтной длиной и ограничением `64 KiB`.
- [x] **Step 2: Run test to verify failure** — `go test ./core/protocol/...` -> FAIL.
- [x] **Step 3: Implement `frames.go` and `uri.go`** — структуры `AuthRequest`, `AuthResponse`, `DeniedResponse`, `PingMessage`, `PongMessage`, `Profile` и кодирование/декодирование `quictt://`.
- [x] **Step 4: Run tests and verify pass** — `go test -v ./core/protocol/...` -> PASS.
- [x] **Step 5: Commit** — `git commit -m "feat(core): define QUICTT v1 control frames and profile URI codec"`

### Task 1.3: Планировщик «комфортного шума» и защита от Doze
**Files:**
- Create: `core/liveness/planner.go`
- Test: `core/liveness/planner_test.go`

**Interfaces:**
- Produces: `Planner` с методом `Step(now time.Time, screenOff bool) Decision{SendNoise bool, Dead bool, Woke bool}`, `NoteRx(now time.Time)`, `NotePong(now time.Time, rtt time.Duration)`.

- [x] **Step 1: Write failing tests** — проверка интервалов шума (`8..14s` при активном экране, `20..30s` в сне), порога смерти (`15s` / `45s`) и **Review Focus #1**: скачок времени на `+120s` (Doze) не должен сразу убивать поток, а должен ставить `Woke=true`, `SendNoise=true` и давать окно `5s` на ответ `0x03`.
- [x] **Step 2: Run test to verify failure** — `go test ./core/liveness/...` -> FAIL.
- [x] **Step 3: Implement `core/liveness/planner.go`** — детерминированная машина состояний с инжектируемым `rand`/`clock` для 100% воспроизводимых тестов.
- [x] **Step 4: Run tests and verify pass** — `go test -v ./core/liveness/...` -> PASS.
- [x] **Step 5: Commit** — `git commit -m "feat(core): add Doze-aware comfort-noise liveness planner"`

### Task 1.4: QUIC-сессия, TURN-пул (`pion/turn`), 5-tuple flow pinning и RTT-рейтинг
**Files:**
- Create: `core/transport/turn_provider.go`, `core/transport/quic_conn.go`, `core/transport/pool.go`
- Test: `core/transport/pool_test.go`

**Interfaces:**
- Consumes: `core/obfs`, `core/protocol`, `core/liveness`
- Produces: `TurnCredentials`, `TurnCredentialsProvider` interface (`GetCredentials(ctx context.Context) (TurnCredentials, error)`), `StandardTurnProvider` (`turn://`), `StreamPool`, `FlowKey` 5-tuple парсер IPv4/IPv6.

- [x] **Step 1: Write failing tests** — выбор лучшего потока по EWMA RTT, привязка 5-tuple к одному потоку при стабильной работе и **Review Focus #5**: мгновенная миграция flow на запасной поток при переходе текущего потока в `DEGRADED`/`DEAD`, а также глобальный лимит `allocateGate >= 200ms`.
- [x] **Step 2: Run test to verify failure** — `go test ./core/transport/...` -> FAIL.
- [x] **Step 3: Implement `turn_provider.go`, `quic_conn.go`, `pool.go`** — `quic.Transport` с `EnableDatagrams: true`, ALPN `quictt/1`, проверкой `cert_pin`, пулом из 4–8 потоков и горутиной шумовых `0x02`/`0x03` дейтаграмм.
- [x] **Step 4: Run tests and verify pass** — `go test -v ./core/transport/...` -> PASS.
- [x] **Step 5: Commit** — `git commit -m "feat(core): implement QUIC datagram transport and RTT-scored TURN pool"`

### Task 1.5: Менеджер режимов (`direct`, `turn`, `auto`) и сквозной интеграционный тест
**Files:**
- Create: `core/transport/mode_manager.go`, `core/engine.go`
- Test: `core/engine_e2e_test.go`

**Interfaces:**
- Consumes: `core/transport`, `core/protocol`
- Produces: `ClientEngine`, `ModeDirect`, `ModeTurn`, `ModeAuto` (опция автопилота, по умолчанию выключена — выбирается пользователем).

- [x] **Step 1: Write failing e2e test** — локальный loopback-сервер + клиент обмениваются IP-пакетами через `direct` и через mock TURN-релей, проверяется ручное переключение режимов и падение 1 потока в пуле без потери передаваемых данных.
- [x] **Step 2: Run test to verify failure** — `go test -v ./core -run TestEngineE2E` -> FAIL.
- [x] **Step 3: Implement `mode_manager.go` and `engine.go`** — жизненный цикл клиента, статистика RX/TX и состояние потоков для Android/CLI.
- [x] **Step 4: Run full `core/` test suite** — `go test -race ./core/...` -> PASS.
- [x] **Step 5: Commit** — `git commit -m "feat(core): add mode manager and end-to-end QUICTT engine tests"`

---

## Phase 2: Сервер под Netcraze / Entware и VPS (`server/` + `scripts/`)

**File Map:**
- `cmd/quictt-server/main.go`
- `server/config/store.go`, `server/tun/tun_linux.go`, `server/ndms/rci.go`, `server/daemon/server.go`
- `scripts/entware/install.sh`, `scripts/entware/uninstall.sh`, `scripts/entware/S99quictt`, `scripts/entware/netfilter-hook.sh`

### Task 2.1: Многопользовательский TUN-сервер, база клиентов и счётчики трафика
**Files:**
- Create: `server/config/store.go`, `server/tun/tun_linux.go`, `server/daemon/server.go`, `cmd/quictt-server/main.go`
- Test: `server/config/store_test.go`, `server/daemon/auth_test.go`

- [x] **Step 1: Write failing tests** — автогенерация самоподписанного сертификата и `cert_pin`, выдача уникальных IP из `10.77.0.0/24`, отказ при неверном токене/истечении срока/отключении клиента (`DENIED`), ответ `0x03` на `0x02` (`FRAME_NOISE_PING`) и роутинг по `Connection ID`.
- [x] **Step 2: Implement server core, JSON config store и TUN-роутинг**.
- [x] **Step 3: Run tests** — `go test ./server/...` -> PASS.
- [x] **Step 4: Commit** — `git commit -m "feat(server): implement multi-user QUICTT TUN server"`

### Task 2.2: Интегратор Netcraze RCI (`OpkgTunX`, тег `QUICTT`, `adjust-mss`, совместимость с `firc`)
**Files:**
- Create: `server/ndms/rci.go`
- Test: `server/ndms/rci_test.go`

- [x] **Step 1: Write failing tests (Review Focus #4)** — на замоканном RCI-сервере проверяем: 1) если `OpkgTun0` и `OpkgTun1` уже заняты (`awg-manager`), выбирается `OpkgTun2`; 2) выставляются `description: "QUICTT"`, `ip address 10.77.0.1 255.255.255.0`, `ip tcp adjust-mss pmtu`, `permit-all` ACL и `up`.
- [x] **Step 2: Implement `server/ndms/rci.go`** — HTTP-клиент к `127.0.0.1:79/rci/` с мягким фолбэком для обычных Linux VPS (где RCI отсутствует).
- [x] **Step 3: Run tests** — `go test -v ./server/ndms/...` -> PASS.
- [x] **Step 4: Commit** — `git commit -m "feat(server): add Netcraze RCI OpkgTun auto-allocator with QUICTT tag"`

### Task 2.3: Скрипты Entware (`install.sh`, `S99quictt`, netfilter-хук) и матрица кросс-компиляции
**Files:**
- Create: `scripts/entware/install.sh`, `scripts/entware/uninstall.sh`, `scripts/entware/S99quictt`, `scripts/entware/netfilter-hook.sh`, `scripts/build-server.ps1`, `scripts/build-server.sh`

- [x] **Step 1: Implement netfilter hook (`/opt/etc/ndm/netfilter.d/100-quictt.sh`)** — идемпотентно проверяет и восстанавливает правила `QUICTT_` NAT/FORWARD (Review Focus #2) и подстраивает MTU/MSS.
- [x] **Step 2: Implement `scripts/entware/install.sh`** — определение архитектуры через `opkg print-architecture` и `uname -m` (`aarch64` -> `arm64`, `mipsel`, `armv7`, `x86_64`), скачивание бинарника с GitHub Releases, проверка `SHA256SUMS.txt`, поддержка локальной офлайн-установки рядом со скриптом, регистрация автозапуска `/opt/etc/init.d/S99quictt`.
- [x] **Step 3: Verify cross-compilation locally** — `GOOS=linux GOARCH=arm64 go build ./cmd/quictt-server` и проверка `mipsel` (`GOMIPS=softfloat`).
- [x] **Step 4: Commit** — `git commit -m "feat(entware): add installer, init script, netfilter hook, and cross-build scripts"`

---

## Phase 3: Встроенный Web UI роутера (`webui/`)

**File Map:**
- `server/api/router.go`, `server/api/ws.go`, `server/api/embed.go`
- `webui/package.json`, `webui/src/App.svelte`, `webui/src/routes/...`

### Task 3.1: REST + WebSocket API на сервере (порт `2223`)
- [x] **Step 1:** Написать тесты API (`api_test.go`): авторизация в панели, CRUD клиентов, генерация ссылки `quictt://` с учётом домена CrazeDNS, чтение/смена тега `OpkgTun`, поток телеметрии по WebSocket.
- [x] **Step 2:** Реализовать HTTP API и WebSocket-хаб логов/графиков.
- [x] **Step 3:** Проверить `go test ./server/api/...` -> PASS и закоммитить.

### Task 3.2: Фронтенд Svelte + Vite + `go:embed` и проверка обновлений
- [x] **Step 1:** Инициализировать `webui/` (Svelte + Vite), сверстать 4 вкладки в чистой тёмной/светлой теме: **Дашборд** (живой график RX/TX, CPU/RAM, статус `OpkgTun` и сетевых параметров), **Клиенты** (карточки устройств, QR-код, копирование `quictt://`), **Сеть и тег** (порт `56000`, внешний хост/домен, тег `QUICTT`, MTU, DNS, пароль панели), **Логи и Обновление** (живые логи + проверка свежих релизов на GitHub).
- [x] **Step 2:** Собрать `npm run build` и подключить через `//go:embed` в единый бинарник `quictt-server`.
- [x] **Step 3:** Запустить сервер локально и проверить открытие Web UI в браузере -> PASS, commit.

---

## Phase 4: Собственное Android-приложение (`android/`) и доработка Автопилота

**File Map:**
- `core/mobile/bridge.go` (точка входа для `gomobile bind`)
- `android/settings.gradle.kts`, `android/app/build.gradle.kts`, `android/app/src/main/java/com/quictt/...`

### Task 4.1: Мост `gomobile` и интерфейс провайдера TURN
- [x] **Step 1:** Создать `core/mobile/bridge.go`, оборачивающий `ClientEngine` в простые типы для `gomobile` (`Connect`, `AttachTun`, `Stop`, `SetMode`, `SetScreenOff`, `SetNetworkState`, `ProbeDirect`, `StatsJson`, `DiagnosticsJson`) с чистыми интерфейсами `SocketProtector`, `TurnProvider`, `EventListener`.
- [x] **Step 2:** Подготовить скрипт `scripts/build-android-aar.sh` и шаг облачной сборки `.aar` через `gomobile bind -target=android` в CI.

### Task 4.2: Android UI (Kotlin + Jetpack Compose Material 3) + `VpnService`
- [x] **Step 1:** Реализовать `QuicttVpnService` (`VpnService`, передача `tunFd` через `unix.Dup` в Go-ядро, маршрутизация DNS `10.77.0.1`, защита сокетов `protect(fd)` от петли VPN, `QuicttTileService`, уведомление состояния) и вынести модульные, изолированно тестируемые компоненты: `WifiAutoPausePolicy`, `PhysicalNetworkTracker`, `TunRecoveryPolicy`, `WorkerRecoveryPolicy`.
- [x] **Step 2:** Реализовать 5 вкладок Compose Material 3: **Туннель** (выбор профиля, ручной тумблер `Прямой` / `TURN` + отключаемый `Автопилот`, кнопка подключения, скорость), **Профили** (QR-сканер из галереи/камеры и импорт `quictt://`), **Каналы** (здоровье и пинг каждого потока пула, тест `0x04`), **Обход** (split tunneling по приложениям), **Настройки** (`turn://` + внешний `ContentProvider`, Wi-Fi автопауза и логи).

### Task 4.3: Детальная проработка Автопилота и stateless эхо-проб (`0x04` / `0x05`)
- [x] **Step 1:** Доработать алгоритм `core/transport/mode_manager.go` и добавить в `DualConn` обработку stateless эхо-запросов `0x04` -> `0x05` (проверка восстановления прямого UDP-пути без нарушения активной TURN-сессии): гистерезис, `SwitchCooldown`, `ProbeInterval`/`FastVerifyInterval`, фильтрация отсутствия сети.
- [x] **Step 2:** Покрыть тестами сценарии флаппинга сети, смены Wi-Fi/LTE, probe-восстановления (`TestEngineAutopilotFallbackAndDirectProbeRecovery`) и ручного принудительного оверрайда.

---

## Phase 5: GitHub CI/CD и боевое развёртывание в Entware

**File Map:**
- `.github/workflows/ci.yml`, `.github/workflows/build-entware.yml`, `.github/workflows/build-android.yml`, `.github/workflows/release.yml`

### Task 5.1: Облачная сборка в GitHub Actions и GitHub Releases
- [x] **Step 1:** Настроить CI-проверки (`Guard`, `Checking & Tests`, `WebUI Build & Check`, `Security & Vulncheck`, `Build Entware packages`, `Build Android Client`).
- [x] **Step 2:** Настроить `scripts/entware/build-ipk.sh` (`.ipk` пакеты под Entware) и `.github/workflows/release.yml` (при создании тега `v*` облако собирает `.aar` через `gomobile`, `.apk` Android, `.ipk` пакеты для Entware, бинарники под `arm64`, `armv7`, `mipsel`, `amd64`, генерирует `SHA256SUMS.txt` и публикует всё в GitHub Releases вместе с `install.sh`).

### Task 5.2: Установка на `Netcraze Ultra NC-1812`, связка с `firc` и боевые проверки
- [ ] **Step 1:** Запустить однострочный `install.sh` по SSH на `NC-1812`, убедиться, что Web UI открылся на `http://192.168.1.1:2223`, а в интерфейсах Netcraze и настройках `firc` появился тег **`QUICTT`**.
- [ ] **Step 2:** Выбрать **`QUICTT`** в `firc` -> `Netfilter` -> `Интерфейсы LAN`, создать профиль `quictt://` с доменом CrazeDNS и отсканировать на телефоне.
- [ ] **Step 3:** Боевая проверка: 1) простой телефона с выключенным экраном 15+ минут и мгновенный отклик без перезапуска; 2) отправка фото и голосовых в Telegram; 3) загрузка 1080p/4K видео на YouTube через VLESS-правила `firc`; 4) переключение режимов `Прямой` <-> `TURN` и проверка `Автопилота`.

---

## Phase 6: Нативная интеграция VK Calls TURN (обход белых списков)

**Цель:** клиент QUICTT получает TURN-учётки VK Calls и ходит через них, сохраняя собственный протокол (QUIC поверх TURN). Совместимость по проводу с qWDTT/csqtt не требуется — развиваем свою пару клиент + сервер.

**Architecture:** `core/turnvk` реализует `transport.MultiTurnCredentialsProvider`: на каждый поток пула выдаёт отдельный набор учёток (VK ограничивает параллельные аллокации). Два режима: `hash` (пользователь вставляет одну или несколько ссылок/хешей звонков VK, вход анонимный; потоки распределяются по звонкам, капчёвый/мёртвый звонок временно пропускается) и `token` (пользователь логинится в VK через WebView, клиент сам создаёт звонок). Капча не решается автоматически — только человеком в WebView; при требовании капчи провайдер возвращает типизированную ошибку.

**File Map:** `core/turnvk/turnvk.go`, `core/turnvk/turnvk_test.go`, `core/transport/turn_provider.go`, `core/engine.go`, `core/mobile/bridge.go`, `android/app/src/main/java/com/endlessastro/quictt/vk/*.kt`, `android/.../ui/SettingsTab.kt`, `webui/src/...`, `docs/TURN_PROVIDERS.md`

**Review Focus:**
1. **Утечка секретов:** токен VK, `session_key` и `turn_server.credential` не должны попадать в логи, QR-коды и телеметрию; в JSON-ошибках — только коды и обезличенные сообщения.
2. **Flood-control VK (error 9/29):** при лимите — экспоненциальный cooldown, а не долбёжка API; параллельные потоки не должны синхронно бить в API (глобальный gate).
3. **Один набор кред на поток:** если VK отклоняет вторую аллокацию по тем же учёткам, пул обязан получить отдельные наборы, иначе часть потоков молча падает в `dead`.
4. **Истечение TTL:** при `ExpiresAt` в прошлом переподключение обязано запросить свежие креды, а не переиспользовать мёртвые.
5. **Без авто-капчи:** никаких решателей/обходов капчи в коде; только ошибка `ErrCaptcha` с инструкцией открыть WebView.

### Task 6.1: Пакет `core/turnvk` (hash + token flows)
**Files:** Create `core/turnvk/turnvk.go`, `core/turnvk/turnvk_test.go`

- [x] **Step 1:** Тесты на `httptest`-фикстурах: полный hash-flow (`auth.getAnonymToken` -> `getCallPreview` -> `getAnonymCallToken` -> `auth.anonymLogin` -> `vchat.joinConversationByLink`), token-flow (`messages.getCallToken` -> `vchat.startConversation` -> `getConversationParams`), парсинг `turn_server`/`turn_servers`/`iceServers`, нормализация ссылки в хеш, `ErrCaptcha` и flood-control.
- [x] **Step 2:** Реализовать `Provider` с глобальным gate между запросами, кэшем звонка и типизированными ошибками.
- [x] **Step 3:** `go test -race ./core/turnvk/...` -> PASS.

### Task 6.2: Мульти-креды на пул потоков
**Files:** Modify `core/transport/turn_provider.go`, `core/engine.go`

- [x] **Step 1:** Добавить `MultiTurnCredentialsProvider` (`GetCredentialsForStream(ctx, streamID)`).
- [x] **Step 2:** В `connectActiveTransport` запрашивать креды на каждый поток; при переподключении — обновлять при истёкшем `ExpiresAt`.
- [x] **Step 3:** Тест: провайдер-заглушка выдаёт разные учётки, каждый поток получает свою; при ошибке одного потока остальные поднимаются.

### Task 6.3: Android-интеграция VK
**Files:** `android/.../vk/VkLoginDialog.kt`, `vk/VkTokenStore.kt`, `vk/VkSpecCodec.kt`, modify `TurnProviderImpl.kt`, `SettingsTab.kt`, `AppRepository.kt`

- [x] **Step 1:** WebView-логин VK OAuth (`response_type=token`), разбор `access_token` из redirect, хранение в `EncryptedSharedPreferences`; ручной ввод токена как fallback.
- [x] **Step 2:** Поле «Ссылки/хеши звонков VK» + переключатель `хеш` / `токен`; `TurnProviderImpl` возвращает JSON `{"vk_access_token":...}` (hash-вариант удалён в `v0.3.9`, см. Task 6.9).
- [x] **Step 3:** Кнопка «Проверить TURN» с человекочитаемым результатом (кол-во адресов, TTL, без секретов).

### Task 6.4: Усиленная SRTP-маскировка
**Files:** Create `core/obfs/srtp.go`, modify `core/obfs/dual.go`, add tests

- [x] **Step 1:** SRTP-заголовок 16 Б (V=2, P=1, CC=1 + per-packet CSRC nonce) + AES-CTR/HMAC-SHA1-80, режимы `audio`/`video`/`unified` и паддинг до правдоподобных размеров (фиксированный оверхед 28–31 Б).
- [x] **Step 2:** Тесты на формат/round-trip/тихий дроп; `DualConn` принимает и SRTP, и старый RTP, отвечая в формате собеседника.

### Task 6.5: Роутер, WebUI, QR и URI
**Files:** `server/api/*`, `webui/src/*`, `core/protocol/uri.go`

- [x] **Step 1:** Поле `vk` только для хешей/ссылок звонков в профиле `quictt://` и QR; токен в профиль/QR не попадает и отклоняется валидатором. Несколько звонков разделяются переводом строки/запятой/точкой с запятой (до 16, с дедупликацией).
- [x] **Step 2:** `-vk-link` во флагах сервера (можно повторять) и генерация QR для клиента; отдельного флага токена нет намеренно.

### Task 6.7: Мульти-хеши VK (живучесть пула)
**Files:** `core/turnvk/turnvk.go`, `core/protocol/uri.go`, `core/mobile/bridge.go`, `android/.../vk/VkSpecCodec.kt`, `SettingsTab.kt`, WebUI

- [x] **Step 1:** Провайдер принимает несколько звонков (`Config.CallLinks` + разделители в `CallLink`), распределяет потоки round-robin и временно пропускает звонок с капчей (5 мин) или ошибкой (экспоненциально до 5 мин), не роняя остальные потоки.
- [x] **Step 2:** Глобальный flood-control не тратит попытки на остальные звонки: возвращается типизированная ошибка `IsFlood`.
- [x] **Step 3:** `protocol.ParseVKLinks`/`ValidateVKLink` валидируют каждый элемент отдельно (токен, спрятанный в одной из строк, отклоняется), CLI `-vk-link` повторяемый, WebUI/Android — многострочные поля.
- [x] **Step 4:** Тесты: ротация и fallback, капча-звонок в cooldown, отказ всех звонков без утечки хешей, дедупликация и лимит 16.

### Task 6.8: VK Teams (анонимный гость) и исправления Android/WebUI
**Files:** Create `core/turnvk/teams.go`, `core/turnvk/teams_test.go`, `android/.../vk/VkLoginActivity.kt`; modify `turnvk.go`, `server/api/router.go`, `webui/src/components/{ClientsTab,QrModal}.svelte`, `AppRepository.kt`, `SettingsTab.kt`, `VkSpecCodec.kt`, `TurnProviderImpl.kt`, `AndroidManifest.xml`

- [x] **Step 1:** Гостевой поток VK Teams (`auth/guest -> startSession -> getAuthToken -> anonymLogin -> startConversation`) без аккаунта, токена и хеша; кэш на 2 часа, один гость/звонок на 9 потоков, бюджет 20 регистраций/10 мин и пауза после rate limit.
- [x] **Step 2:** Маркер `vkteams` в поле `vk` профиля/настроек; Android-чип «VK Teams (авто)»; провайдер сам выбирает Teams-режим по маркеру.
- [x] **Step 3:** Серверный `POST /api/vk/teams/call` + кнопка «Сгенерировать VK-хеш (VK Teams)» в Web UI (Клиенты и окно QR) — хеш уходит в QR, учётки не сохраняются.
- [x] **Step 4:** Исправлен импорт профиля: `vk` из `quictt://` теперь переносится в `turnSource` (раньше сканирование QR не включало VK-режим); выбор профиля тоже подхватывает VK-список.
- [x] **Step 5:** В карточку VK добавлена кнопка «Сохранить VK-настройки»; логин VK вынесен в отдельную `VkLoginActivity` (полноэкранный WebView) вместо Compose-диалога.
- [x] **Step 6:** Тесты `core/turnvk` (кэш по группам, отсутствие утечек, join-хеш) и Android (`VkSpecCodec`, `ProfileUriParser`).

### Task 6.9: Отказ от анонимных звонков VK + watchdog файрвола
**Files:** `core/turnvk/turnvk.go`, `core/turnvk/teams.go`, `core/protocol/uri.go`, `core/mobile/bridge.go`, `server/api/router.go`, `server/firewall/*`, `server/daemon/server.go`, `cmd/quictt-server/main.go`, `scripts/entware/*`, Android `vk/*` + `SettingsTab.kt`, `webui/src/components/{QrModal,ClientsTab}.svelte`

- [x] **Step 1:** VK отвечает `error 960` на анонимные звонки — удалить из `core/turnvk` `CallLink`, `CallLinks`, `NormalizeCallLink`, hash-ветку и cooldown; добавить `ErrAnonymousCallsRemoved` и `ExtractJoinHash` (только диагностика).
- [x] **Step 2:** `protocol.ValidateVKLink` принимает только маркер `vkteams`; `MaxVKLinks = 1`; CLI `-vk-link` — только `vkteams`; `POST /api/vk/teams/call` больше не отдаёт хеш.
- [x] **Step 3:** Android `VkSpecCodec` — только токен, `teamsJson()` возвращает `"{}"`; удалить чип «Ссылка / хеш звонка» из «Настроек»; Web UI — кнопка «Включить VK Teams (авто)».
- [x] **Step 4:** `server/firewall`: `RulePresent`, `EnsurePort`, приоритет `/opt/sbin/iptables`; watchdog в `server/daemon` каждые 10 с; состояние в `/api/status`; флаг `-no-firewall`.
- [x] **Step 5:** `S99quictt stop` ждёт завершения по pid вместо `killall`; `install.sh` гасит осиротевший процесс; `diagnose.sh` показывает backend и состояние watchdog.

### Task 6.10: Скорость фазы 1 (spray + буферы + MTU 1360)
**Files:** `core/transport/pool.go` (+ тесты), `core/transport/net_protect.go`, `core/transport/turn_provider.go`, `core/transport/quic_conn.go`, `core/engine.go`, `core/mobile/bridge.go`, `core/protocol/uri.go`, `server/daemon/server.go`, Android `data/Models.kt`, `policy/ProfileUriParser.kt`

- [x] **Step 1:** Spray-диспетчер в `Pool`: пакеты > 128 Б и потоки после 64 пакетов раздаются round-robin по здоровым релеям; мелкие пакеты и handshake остаются на лучшем релее; failover на degraded/dead сохранён.
- [x] **Step 2:** Серверный даунлинк: sticky `reverseFlows` только для пакетов ≤ 128 Б, остальное — round-robin по `clientSlot.conns` (`downlinkIdx`).
- [x] **Step 3:** Сокетные буферы 4 МБ (`SetReadBuffer`/`SetWriteBuffer`, `TunePacketBuffers`) на сервере, TURN-сокете и direct-сокете.
- [x] **Step 4:** MTU по умолчанию 1360, `InitialPacketSize` 1400, 9 потоков по умолчанию (Go + Android).
- [x] **Step 5:** Android TUN-loop развязан: очередь 512 пакетов между чтением TUN и `SendUplink`.
- [ ] **Step 6 (фаза 2, при необходимости):** QUIC-стримы вместо датаграмм или raw SRTP без внешнего congestion control, если замер покажет 3–5 Мбит/с на поток.

### Task 6.11: Диагностика и удобство `v0.4.0`
**Files:** `core/engine.go` (+ тесты), `server/config/store.go` (+ тест), `android/.../vpn/TurnProviderImpl.kt`, `ui/TunnelTab.kt`, `policy/ProfileUriParser.kt`, `webui/src/components/{QrModal,ClientsTab}.svelte`, `scripts/entware/install.sh`, версионные файлы

- [x] **Step 1:** Ошибки получения TURN-учёток делятся на сетевые и конфигурационные (`errTurnProfile`); подсказка «проверьте UDP-порт/фаервол/CGNAT» показывается только для сетевых.
- [x] **Step 2:** Профиль без VK-маркера и профиль с `vkteams` получают VK Teams; `quictt://` из Web UI для `vkteams` получает `mode=turn` по умолчанию.
- [x] **Step 3:** Web UI ставит маркер VK Teams локально, без `/api/vk/teams/call`; Android не показывает ложное «TURN-реле не заданы» для `vkteams`-профиля.
- [x] **Step 4:** Версия `0.4.0` в `VERSION`, `core/mobile/bridge.go`, `webui/package.json`/`package-lock.json`; BOM убран из скриптов, доков и svelte-компонентов.

### Task 6.12: Доступность Web UI из LAN (`v0.4.1`)
**Files:** `server/firewall/firewall.go` (+ `firewall_linux.go`, `firewall_other.go`), `server/daemon/server.go`, `cmd/quictt-server/main.go`, `server/api/router.go`, `server/config/store.go` (+ тест), `scripts/entware/{netfilter-webui.sh,S99quictt,install.sh,uninstall.sh,diagnose.sh,build-ipk.sh}`, `webui/src/{App.svelte,app.css,components/NetworkTab.svelte}`

- [x] **Step 1:** `firewall.OpenTCP`/`EnsureTCPPort`/`RulePresentTCP` на базе обобщённых `openPort`/`rulePresentProto`; заглушки для не-Linux.
- [x] **Step 2:** `Server.StartWebFirewallWatch` — watchdog TCP-правила панели с тем же интервалом 10 с; состояние в `/api/status` (`web_firewall_rule_*`).
- [x] **Step 3:** Хук `50-quictt-webui.sh` (ставится `install.sh` и в `.ipk`, удаляется `uninstall.sh`, запускается из `S99quictt start`); shellcheck в Guard.
- [x] **Step 4:** `normalizeWebUIAddr` дополняет адрес без порта до `:2223`; `quictt-diagnose` проверяет панель; вкладка «Сеть» показывает состояние правила; версия `0.4.1`.
### Task 6.6: Тесты, документация, релиз
- [x] `go test -race ./...`, `go vet ./...`, сборка WebUI и Android — зелёные в GitHub Actions (на коммите `b24361f`); локально пройдены `gofmt`, `go build/vet/test`, WebUI-сборка и кросс-сборки `arm64`/`armv7`/`mipsel`/`amd64`.
- [x] Обновить `docs/TURN_PROVIDERS.md`, `README.md`, `CHANGELOG.md`; релиз [`v0.3.0`](https://github.com/EndlessAstro/QUICTT/releases/tag/v0.3.0) опубликован (APK, IPK, бинарники, `SHA256SUMS.txt`).
