# Статус проекта QUICTT

**Статус:** Phase 6 + 6.1 + 6.2 + 6.3 + 6.4 + 6.5 + 6.6 + 6.7 + 6.8 + 6.9 + 6.10 + 6.11 реализованы, релиз [`v0.4.1`](https://github.com/EndlessAstro/QUICTT/releases/tag/v0.4.1) (удаление анонимных звонков VK, watchdog файрвола для UDP и Web UI, spray-диспетчер пула и скорость фазы 1, прозрачная диагностика TURN, VK Teams по умолчанию для профилей из Web UI, доступная из LAN панель)
**Последний этап:** Этап 6.11 (доступность Web UI из LAN: TCP-правило панели, watchdog, хук NDMS, диагностика), релиз `v0.4.1`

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
| **Этап 6** | Нативная интеграция VK Calls TURN (обход белых списков) | **ГОТОВО (код), ждёт боевой проверки** | `core/turnvk` (hash/token flow, несколько звонков с ротацией и cooldown, мульти-креды на пул, gate/flood), SRTP-маскировка (32-битные сборки исправлены), Android WebView-логин + `EncryptedSharedPreferences`, `vk` в `quictt://`/QR, CLI `-vk-link` (повторяемый), документация и CHANGELOG `0.3.0`. |
| **Этап 6.1** | VK Teams (анонимный гость) + исправления Android/WebUI | **ГОТОВО, релиз `v0.3.1`** | `core/turnvk/teams.go` (гость VK Teams → свой звонок → TURN-учётки), маркер `vkteams`, исправлен импорт `vk` из QR, кнопка «Сохранить VK-настройки», логин VK в `VkLoginActivity`. |
| **Этап 6.2** | Автопереход `error 960` → VK Teams | **ГОТОВО, релиз `v0.3.2`** | VK отключил анонимные звонки (`error 960`). Провайдер распознаёт ошибку, пропускает мёртвые хеши на 30 минут и сам получает учётки через VK Teams; Web UI подставляет маркер `vkteams` вместо нерабочего хеша. |
| **Этап 6.3** | Параллельный дозвон пула + диагностика TURN | **ГОТОВО, релиз `v0.3.3`** | Потоки дозваниваются параллельно (один медленный релей больше не отменяет остальные `context canceled`), добавлены логи `TURN allocate`/`TURN allocated`, handshake 15 с, бюджет подключения 45 с, ошибка подсказывает про UDP-порт/фаервол/CGNAT; исправлен вход в VK (`display=page`). |
| **Этап 6.4** | Возврат генерации VK-хеша + тест TURN+SRTP | **ГОТОВО, релиз `v0.3.4`** | В Web UI снова есть кнопка «Сгенерировать VK-хеш» (`POST /api/vk/teams/call?mint=1` → `join_link`), рядом с «Включить VK Teams (авто)». Добавлен `TestTURNSRTPThroughRelayConnects`, подтверждающий, что сервер принимает SRTP-пакеты через релей. |
| **Этап 6.5** | Автооткрытие UDP-порта и диагностика ingress | **ГОТОВО, релиз `v0.3.5`** | `server/firewall` применяет `INPUT udp/<port> ACCEPT` через `iptables`/`ufw`/`firewalld`/`nftables` (флаг `-no-firewall`), `DualConn.ReceivedPackets` + `[DIAG]`-лог раз в 30 с, счётчик «Получено UDP» в Web UI; netfilter-хук ищет `/opt/sbin/iptables` и пишет лог. |
| **Этап 6.6** | `quictt-diagnose` и исправление входа в VK | **ГОТОВО, релиз `v0.3.6`** | Read-only `scripts/entware/diagnose.sh` → `/opt/bin/quictt-diagnose` (в `.ipk`), вход в VK через `oauth.vk.com/authorize?display=mobile&scope=messages` без самодельного UA, `iptables -w 5` с fallback. |
| **Этап 6.7** | Preflight-проба через TURN-релей | **ГОТОВО, релиз `v0.3.7`** | После `TURN allocated` клиент отправляет `0x04` эхо через релей до сервера: `TURN preflight OK` подтверждает доступность сервера и совпадение obfs-ключа; иначе — быстрая ошибка вместо 15-секундного таймаута. |
| **Этап 6.8** | Удаление анонимных звонков VK + watchdog файрвола | **ГОТОВО, релиз `v0.4.0`** | Hash-режим вырезан из `core/turnvk`, `protocol`, CLI, Android и Web UI (`error 960`); поле `vk` принимает только `vkteams`. Сервер каждые 10 с проверяет `INPUT udp/<port> ACCEPT` и восстанавливает правило; `S99quictt stop` без `killall`. |
| **Этап 6.9** | Скорость фазы 1 | **ГОТОВО, релиз `v0.4.0`** | Spray-диспетчер в `core/transport/pool.go` (крупные пакеты round-robin, мелкие и первые 64 пакета — на лучшем релее), round-robin даунлинка на сервере, сокетные буферы 4 МБ, MTU 1360, 9 потоков, развязанный Android TUN-loop. |
| **Этап 6.10** | Диагностика и удобство `v0.4.0` | **ГОТОВО, релиз `v0.4.0`** | Ошибки конфигурации TURN помечаются `errTurnProfile` и не притворяются сетевыми; профиль без VK-маркера и профиль с `vkteams` работают через VK Teams, а `quictt://` из Web UI получает `mode=turn`; Web UI не делает лишний вызов `/api/vk/teams/call`; убраны BOM из скриптов, доков и webui-компонентов. |
| **Этап 6.11** | Доступность Web UI из LAN | **ГОТОВО, релиз `v0.4.1`** | Сервер открывает `tcp/<web_ui_port>`, держит правило watchdog-ом и восстанавливает его хуком `50-quictt-webui.sh` после пересборки `INPUT` роутером; `normalizeWebUIAddr` дополняет адрес без порта; `quictt-diagnose` и вкладка «Сеть» показывают состояние правила. |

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
8. **VK Calls как отдельный отключаемый провайдер (Phase 6):** `core/turnvk` реализует `MultiTurnCredentialsProvider` и выдаёт отдельный набор TURN-учёток на каждый поток пула. Изначально было два режима: анонимный `hash` (ссылка/хеш звонка) и `token` (OAuth-токен пользователя через WebView + создание приватного звонка); hash-режим удалён в `v0.3.9` (см. п.16). Капча решается только человеком, автосолверов нет; токен хранится в `EncryptedSharedPreferences` и не попадает в `quictt://`, QR или логи. Серверный профиль принимает только хеши/ссылки (`vk`), CLI — повторяемый `-vk-link`.
9. **SRTP-маскировка вместо RTP v2 XOR:** `core/obfs/srtp.go` формирует SRTP-подобный пакет (16-байтный RTP-заголовок с per-packet CSRC, AES-CTR, HMAC-SHA1-80, случайный padding), режимы `audio`/`video`/`unified`. `DualConn` принимает оба формата и отвечает в формате собеседника, поэтому старые клиенты не ломаются.
10. **Проверка перед релизом:** на Windows недоступны `-race` (нет cgo) и Android SDK; финальные `go test -race ./...` и сборка APK выполняются в GitHub Actions. VK API проверяется только на аккаунте/сети пользователя.
11. **VK Teams как основной режим (Phase 6.1):** добавлен анонимный гостевой поток `auth/guest → startSession → getAuthToken → auth.anonymLogin → vchat.startConversation`, который не требует аккаунта VK, токена или ссылки на звонок. Один гость/звонок обслуживает 9 потоков, учётки кэшируются на 2 часа, действует бюджет 20 регистраций/10 мин. Режим кодируется маркером `vkteams` в поле `vk` (обратная совместимость схемы). Серверный `POST /api/vk/teams/call` создаёт звонок и отдаёт только его хеш для QR; TURN-учётки не сохраняются и не покидают сервер.
12. **Параллельный дозвон пула (Phase 6.3):** все потоки TURN дозваниваются одновременно; ошибка выбирается по первой реальной причине (не `context canceled`), сессии сортируются по `ID`, учётки каждого потока сохраняются для переподключения. В лог добавлены `TURN allocate`/`TURN allocated`, handshake 15 с, бюджет подключения 45 с; при нуле сессий ошибка подсказывает проверить UDP-порт/фаервол/CGNAT.
13. **Сервер сам открывает UDP-порт (Phase 6.5):** `server/firewall` best-effort применяет `INPUT udp/<port> ACCEPT` через `iptables`, `ufw`, `firewalld` или `nftables`. Облачные security groups изнутри хоста недоступны, поэтому при отсутствии локального правила сервер пишет явную подсказку. `DualConn.ReceivedPackets` отличает «пакеты не доходят» (файрвол/CGNAT/неверный IP) от «доходят, но не проходят аутентификацию» (несовпадение профиля/obfs-ключа). Netfilter-хук получил расширенный PATH и лог `/opt/var/log/quictt-netfilter.log`, потому что NDMS не включает `/opt/sbin` в PATH.
14. **Диагностика и вход в VK (Phase 6.6):** `quictt-diagnose` — read-only проверка листенера, файрвола и процесса, устанавливается в `/opt/bin` и входит в `.ipk`. Вход в VK приведён к схеме рабочего клиента: `oauth.vk.com/authorize?client_id=6287487&display=mobile&redirect_uri=.../blank.html&response_type=token&scope=messages&state=quictt&v=5.199`, без самодельного User-Agent; `iptables` вызывается с `-w 5` и fallback без флага.
15. **Preflight через TURN (Phase 6.7):** после аллокации клиент отправляет stateless `0x04` эхо через тот же TURN-релей до сервера и ждёт `0x05` (две попытки по 1.5 с). Это отделяет «сервер недоступен/ключ не совпал» от «сервер доступен, но SRTP/QUIC не проходит». Проба идёт до обёртки SRTP, поэтому не конкурирует с QUIC за чтение сокета; deadline сокета сбрасывается перед QUIC.
16. **Анонимные звонки VK удалены (Phase 6.8):** VK отвечает `error 960: anonymous calls are disabled`, поэтому hash-режим вырезан из `core/turnvk`, `protocol`, CLI, Android и Web UI. Остались **VK Teams (авто)** по умолчанию и **токен VK**; поле `vk` в профиле принимает только маркер `vkteams`. Ссылки/хеши/токены отклоняются на этапе разбора профиля, ссылка в старом профиле даёт понятную ошибку.
17. **Watchdog файрвола (Phase 6.8):** сервер каждые 10 секунд проверяет `INPUT udp/<port> ACCEPT` и переустанавливает правило, если NDMS или `awg-manager` пересобрали цепочку (`firewall.RulePresent`/`EnsurePort`, `/opt/sbin/iptables` в приоритете). `S99quictt stop` больше не использует `killall` и ждёт завершения по pid; `install.sh` гасит осиротевший процесс перед заменой бинарника.
18. **Скорость фазы 1 (Phase 6.9):** главной причиной низкой скорости был flow pinning — один TCP-поток был заперт на одном TURN-рееле на 2 минуты. Теперь `core/transport/pool.go` использует spray-диспетчер: крупные пакеты (> 128 Б) идут round-robin по всем здоровым релеям, мелкие (TCP ACK, DNS) и первые 64 пакета потока остаются на лучшем релее. Сервер раздаёт даунлинк так же (`clientSlot.downlinkIdx`, sticky только для пакетов ≤ 128 Б). Добавлены сокетные буферы 4 МБ (`TunePacketBuffers`, `SetReadBuffer`/`SetWriteBuffer`), MTU по умолчанию 1360, `InitialPacketSize` 1400, 9 потоков по умолчанию, а Android TUN-loop развязан с `SendUplink` через очередь на 512 пакетов. Если замер всё ещё покажет 3–5 Мбит/с на поток, следующий шаг — фаза 2 (QUIC-стримы вместо датаграмм или raw SRTP без внешнего congestion control).

19. **Доступность Web UI из LAN (Phase 6.11):** файрвол открывался только для UDP-порта туннеля, поэтому `INPUT tcp/2223` отсутствовал и панель отвечала лишь на `127.0.0.1`. Теперь `firewall.EnsureTCPPort`/`RulePresentTCP` (обобщённые `openPort`/`rulePresentProto`) ставят TCP-правило, `Server.StartWebFirewallWatch` держит его с тем же интервалом 10 с, а хук `/opt/etc/ndm/netfilter.d/50-quictt-webui.sh` восстанавливает правило сразу после пересборки `INPUT` роутером. `normalizeWebUIAddr` дополняет адрес без порта до `:2223`. Состояние отдаётся в `/api/status` как `web_firewall_rule_*`.

---

## Последняя локальная проверка (2026-12-06, релиз 0.4.1)

- `gofmt -l .` — чисто, `go build ./...`, `go vet ./...`, `go test -count=1 ./...` — PASS (включая `TestStoreNormalizesWebUIAddr`, тесты `errTurnProfile`, режим `quictt://` для `vkteams` и тесты spray-пула).
- Кросс-сборки `linux/amd64`, `linux/arm64`, `linux/mipsle` (softfloat), `linux/armv7` — PASS; `GOOS=android GOARCH=arm64 go build ./core/mobile/` — PASS.
- `npm.cmd run build` в `webui/` — PASS (Svelte-бандл собран в `server/api/dist`).
- Android-сборка и `go test -race` выполняются в GitHub Actions (локально нет Android SDK и cgo).
- Персональные данные не добавлены: примеры только `203.0.113.10` / `myrouter.netcraze.pro`; токены VK в профили/QR/логи не попадают.

## CI и релиз

- GitHub Actions на `v0.3.7`: **Release** (Verify Go Test Suite + Build Entware + Build Android APK), **Guard**, **WebUI Build & Check**, **Security & Vulncheck**, **Checking & Tests**, **Build Entware packages**, **Build Android Client** — все зелёные; Kotlin unit-тесты и APK собраны.
- Релиз [`v0.3.7`](https://github.com/EndlessAstro/QUICTT/releases/tag/v0.3.7) опубликован: подписанный APK, IPK для `aarch64-3.10`/`armv7-3.2`/`mipsel-3.4`/`x64-3.2`, бинарники `linux/arm64|armv7|mipsel-softfloat|amd64`, `install.sh` (устанавливает `quictt-diagnose`), `SHA256SUMS.txt`.
- Добавлен [`docs/TROUBLESHOOTING.md`](TROUBLESHOOTING.md) — дерево диагностики «сервер не отвечает» (preflight → файрвол хоста → security group → CGNAT → `tcpdump`).
- Релиз `v0.4.0` (2026-12-06): удаление анонимных звонков VK, watchdog файрвола, спрей-диспетчер и скорость фазы 1, прозрачные ошибки TURN и `mode=turn` по умолчанию для `vkteams`-профилей.
- Осталось: боевой замер скорости на роутере пользователя (6 параллельных TCP через TURN). Если агрегат ≈ N × 3 Мбит/с — виноват pinning (исправлено), если ≈ 3–5 Мбит/с — шейпинг на стороне VK, нужна фаза 2.
