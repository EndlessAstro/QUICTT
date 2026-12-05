# Changelog

Все значимые изменения в проекте QUICTT фиксируются в этом файле в формате [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/).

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
