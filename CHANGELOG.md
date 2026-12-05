# Changelog

Все значимые изменения в проекте QUICTT фиксируются в этом файле в формате [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/).

## [0.2.3] - 2026-12-05

### Added
- **Единое умное поле источника TURN в Android (`TurnSourceParser`, `SettingsTab`, `TurnProviderImpl`):** три отдельных поля заменены одним универсальным полем с кнопками **«Вставить»** и **«Очистить»** и живым автоопределением формата:
  - прямые URI `turn://` / `turns://` / `turn:` и сокращённый формат `host:port:user:pass` (`-> turn://user:pass@host:port`);
  - готовый вставленный WebRTC JSON (`{ "iceServers": [...] }`, `[...]` или `{ "urls": [...] }`);
  - `http://` / `https://` JSON-эндпоинты (с автоматическим `GET -> POST {"ttl":3600}` fallback при HTTP `405` для Cloudflare Calls TURN);
  - внешний `ContentProvider` (`content://<authority>/credentials`);
  - полная обратная совместимость с сохранёнными ранее настройками через `AppSettings.effectiveTurnSource()`.

## [0.2.2] - 2026-12-05

### Added
- **DNS до подключения (Bootstrap DNS для белых списков):** в `core/transport/net_protect.go` (`ResolveProtectedUDPAddrWithDNS`), `ClientEngine`, `core/mobile/` (`SetBootstrapDNS`) и Android-настройках добавлен выбор DNS-сервера до запуска VPN (`Системный`, `Яндекс DNS 77.88.8.8`, `Cloudflare 1.1.1.1`, `Google 8.8.8.8`) для резолва домена роутера/VPS и TURN-реле в сетях с жёсткими ограничениями; выбранный DNS также передаётся внешнему `ContentProvider` через `extras["bootstrap_dns"]`.
- **Документация и шаблоны TURN-провайдеров ([`docs/TURN_PROVIDERS.md`](docs/TURN_PROVIDERS.md)):** описана интеграция собственного `coturn` (Docker Compose), Cloudflare Calls TURN, HTTP/HTTPS WebRTC JSON-брокера (с готовым шаблоном на Python) и внешнего Android `ContentProvider` в рамках чистой границы `TurnCredentialsProvider`.
- **Сквозная диагностика пакетов в журналах:** сервер и Android-клиент логируют первый прошедший uplink/downlink IP-пакет (`[TUN] first uplink/downlink pkt`) и выводят rate-limited ошибки записи в TUN / `SendDatagram`.

### Fixed
- **Сквозная передача трафика после установки QUIC-сессии (3 исправления одновременно):**
  1. **Схема NDMS RCI `OpkgTun` и порядок инициализации (`server/ndms/rci.go`, `cmd/quictt-server/main.go`, `server/tun/tun_linux.go`):** исправлен формат JSON-команд RCI (`interface.<OpkgTunX>.security-level.private=true`, `ip.address`, `up=true`), `Activate()` вызывается до открытия `/dev/net/tun` (правило F569), `postRCI()` теперь проверяет `status="error"` в JSON-ответах с HTTP 200 OK, а `tun_linux.go` гарантирует поднятие интерфейса и маршрута `10.77.0.0/24` через `ip`.
  2. **DNS-чёрная дыра в Netfilter (`scripts/entware/netfilter-hook.sh`, `server/config/store.go`):** удалено глобальное правило `REDIRECT --to-ports 53`, ломавшее все внешние DNS (`1.1.1.1`, `8.8.8.8`, `77.88.8.8`), с автоматической очисткой старых правил и точечным `DNAT` только для `10.77.0.1:53 -> br0:53`; добавлено отключение `rp_filter=0` для `opkgtun*`/`all`; DNS по умолчанию для клиентов изменён на `["1.1.1.1", "8.8.8.8"]`.
  3. **Размер QUIC-дейтаграмм RFC 9221 (`core/transport/quic_conn.go`):** установлен `InitialPacketSize: 1350`, чтобы IPv4-пакеты MTU `1280` проходили через `SendDatagram` с первого пакета без скрытой ошибки `DatagramTooLargeError`.

## [0.2.1] - 2026-12-05

### Added
- **Автообновление сервера прямо из Web UI (`POST /api/updates/apply`):** во вкладке «Логи и обновления» при выходе новой версии появляется кнопка **«Установить vX.Y.Z»** — сервер скачивает `.ipk` под свою архитектуру Entware, проверяет SHA-256 и выполняет `opkg install --force-reinstall`.
- **Постоянная подпись Android APK и монотонный `versionCode`:** настроена единая подпись через постоянный PKCS12 keystore в GitHub Secrets и расчёт `versionCode = major*10000 + minor*100 + patch`, чтобы обновления поверх прошлых сборок ставились без ошибки конфликта пакета.
- **Расширенные настройки TURN и DNS на Android:** поддержка TURN over TCP (`turn.NewSTUNConn`) и TURN over UDP, выбор RTP-маскировки (Аудио Opus `111` / Видео H.264 `96`), ползунок количества потоков (`1..12`), готовые шаблоны провайдеров TURN (`coturn / VPS`, `Cloudflare TURN`, `HTTP WebRTC JSON`, `ContentProvider`), а также пресеты DNS с кнопкой живой проверки `UDP :53` («Проверить DNS»).
- **Схема версионирования `x.y.z[-label]`** зафиксирована в [CONTRIBUTING.md](CONTRIBUTING.md); ранние `v0.1.0` и `v0.2.0` помечены в GitHub Releases как `Pre-release` (устаревшие).

### Fixed
- **Явная привязка IPv4 UDP (`udp4`):** при IPv4 адресе прослушивания (`0.0.0.0:56000`) демон принудительно открывает `udp4` вместо dual-stack `[::]:56000` для стабильной работы с Netfilter/IPv4 на роутерах Entware и вывода явной подсказки при занятости порта.
- **Hardening Live CameraX QR-сканера:** добавлен фокус по нажатию (`FocusMeteringAction`), инверсный поиск (`ALSO_INVERTED`), резервный `GlobalHistogramBinarizer` и безопасное выделение Y-буфера для разных драйверов Camera2.

## [0.2.0] - 2026-12-05

### Added
- **Автоопределение внешнего адреса роутера (`server/ndms`, `server/api`, Web UI):** автоматическое определение публичного IPv4 или DDNS-домена из RCI (`/show/interface`, `/show/sc/ip/http`) и fallback через HTTPS IP-echo эндпоинты, кнопка автоопределения в Web UI (`POST /api/network/detect`) и автоинициализация при первом старте сервера.
- **QR-сканер реального времени в Android (`android/`):** интеграция CameraX (`PreviewView` + `ImageAnalysis` + `ZXing`) для мгновенного распознавания QR-кодов профилей `quictt://` камерой с подсветкой и резервным выбором из галереи.
- **Гибкое подключение TURN-провайдеров на Android (`TurnProviderImpl`):** поддержка прямых `turn://` / `turn:host:port?transport=udp` URI (RFC 7065), произвольного HTTP/HTTPS JSON-эндпоинта (включая стандарт WebRTC `iceServers` с опциональным Bearer-токеном), внешнего `ContentProvider` и кнопки живой проверки провайдера в Настройках.

### Fixed
- **Сетевой стек Entware / роутера (`netfilter-hook.sh`, `cmd/quictt-server`):** открытие входного WAN UDP-порта `56000` в `INPUT`, приоритетная вставка `MASQUERADE` (`-I POSTROUTING 1`), разрешение входящего трафика/форвардинга на `opkgtun+`/`quictt+`, перенаправление DNS 53, принудительное применение netfilter-хука сразу после инициализации `OpkgTun` в RCI и добавление `1.1.1.1` резервным DNS-сервером клиентов.
- **Копирование ссылок в HTTP Web UI:** добавлен надёжный кросс-браузерный fallback (`execCommand('copy')`) к `navigator.clipboard`, работающий по обычному `http://<router>:2223` в локальной сети.
- **Единый профиль на 1 ключ:** удалена привязка режима транспорта при создании/просмотре профилей в Web UI и дедупликация по `(host, port, token)` на Android — режим (`Прямой` / `TURN` / `Автопилот`) выбирается только на клиенте и не перетирается сменой профиля.
- **TURN-клиент (`core/transport`) и Android VPN (`QuicttVpnService`):** нормализация RFC 7065 `turn:` URI и IPv4 `peerAddr` в `CreatePermission`, постоянное исключение собственного пакета в `VpnService` даже при включённом split tunneling, исправлена вложенная прокрутка на вкладке настроек и переполнение вёрстки.

## [0.1.0] - 2026-12-05

### Added
- Базовая реализация Go-ядра (`core/`, `0x04`/`0x05` эхо-пробы, Автопилот), Entware `.ipk` пакетов, встроенного Web UI на Svelte + Vite (порт `2223`), моста `core/mobile/` и Android-приложения.
