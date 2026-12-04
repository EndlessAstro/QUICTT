# Changelog

Все значимые изменения проекта **QUICTT** фиксируются в этом файле (формат [Keep a Changelog](https://keepachangelog.com/)).

## [Unreleased]

### Added — Этап 3 (Встроенный Web UI и HTTP/WebSocket API)
- **REST + WebSocket API (`server/api/`):** панель управления на порту `2223` (`-webui`), опциональная bcrypt-авторизация с сессиями в HttpOnly cookie / Bearer-токене, CRUD клиентов и генерация `quictt://`, обновление сети и живая смена тега `OpkgTun` в NDMS RCI, проверка релизов GitHub и WebSocket-телеметрия (`/api/ws`).
- **Встроенный фронтенд (`webui/`, `go:embed`):** приложение на Svelte 5 + Vite с переключением тёмной/светлой темы, 4 вкладками (**Дашборд** с живым SVG-графиком скорости RX/TX, **Клиенты** с генерацией SVG QR-кодов, **Сеть и тег**, **Логи и обновления**) и режимом локальной отладки `-memory-tun`.
- **CI и сборка:** добавлен workflow `WebUI Build & Check` (`webui.yml`), сборка фронтенда интегрирована в `build-entware.yml`, `build-server.sh` и `build-server.ps1`.

### Added — Этап 2 (Сервер роутера и Entware)
- **Универсальный приёмник `DualConn` (`core/obfs/dual.go`):** один UDP-порт (`56000`) одновременно принимает клиентов `Direct Stealth` (AEAD) и `TURN RTP`, отбрасывая мусор и сканеры с `0` байтами ответа.
- **Конфигурация и учёт клиентов (`server/config/`):** хранение настроек, автогенерация самоподписанного ECDSA-сертификата и `cert_pin`, выдача IP в подсети `10.77.0.0/24`, генерация ссылок `quictt://` с поддержкой доменов CrazeDNS/DDNS.
- **Интегратор Netcraze / Keenetic RCI (`server/ndms/`):** автоматический выбор свободного слота `OpkgTunX` (без конфликтов с `awg-manager`), присвоение настраиваемого тега `QUICTT` для перехвата в `firc`, `ip tcp adjust-mss pmtu` и `permit-all` ACL после поднятия интерфейса.
- **Серверный TUN-демон и CLI (`server/tun/`, `server/daemon/`, `cmd/quictt-server/`):** чистый Go `/dev/net/tun` без CGO, проверка анти-спуфинга source IP, симметричная маршрутизация downlink по 5-tuple, поддержка обычных Linux VPS (`-no-ndms`).
- **Скрипты Entware (`scripts/entware/`):** `install.sh`, `uninstall.sh`, `S99quictt` (с автолимитом `GOMEMLIMIT=28MiB` для слабых роутеров `< 256 МБ` RAM) и идемпотентный хук `/opt/etc/ndm/netfilter.d/100-quictt.sh`.
- **GitHub Actions:** раздельные пайплайны `Checking & Tests` (`go vet`, `go test -race`, `shellcheck`) и `Build Entware & VPS Binaries` (кросс-сборка `arm64`, `armv7`, `mipsel-softfloat`, `amd64`).

### Added — Этап 1 (Ядро протокола `core/`)
- Протокол **QUICTT v1** на базе `quic-go` (TLS 1.3 ALPN `quictt/1`, `cert_pin`, RFC 9221 Unreliable Datagrams).
- Слои обфускации `DirectConn` (`ChaCha20-Poly1305` + стартовый jitter junk + anti-probing) и `RTPConn` (RTP v2 + ChaCha20 XOR).
- Двусторонний планировщик «комфортного шума» (`0x02`/`0x03`) с защитой от Android Doze (`freezeGap`) и оценкой EWMA RTT.
- Многопоточный TURN-пул (`pion/turn/v5`) с 5-tuple flow pinning, мгновенным фейловером и изолированным интерфейсом `TurnCredentialsProvider`.
- Менеджер режимов с жёстким ручным переключением (`direct` / `turn`) и отключаемым `Автопилотом`.
