# Changelog

Все значимые изменения в проекте QUICTT фиксируются в этом файле в формате [Keep a Changelog](https://keepachangelog.com/ru/1.1.0/).

## [Unreleased]

### Added
- **Ядро и Автопилот (Этап 4.3):**
  - Внешнее stateless эхо-зондирование прямого пути `0x04` / `0x05` в `DualConn` и `obfs.ProbeDirectPath` (без нарушения активных TURN-потоков и таблицы пиров).
  - Доработанный `ModeManager` с `AutopilotConfig` (гистерезис отключения/возврата, cooldown переключений, фильтрация отсутствия физической сети и немедленный сброс задержки при смене сети).
  - Защита сокетов `SocketProtector` (`VpnService.protect`) и защищённый DNS-резолвинг в `core/transport/net_protect.go`.
- **Android-клиент (Этап 4.1–4.2):**
  - Мост `core/mobile/` для `gomobile bind` (`unix.Dup` владение FD, `AttachTun`, `AttachPacketSink`, `TurnProvider`, `ProbeDirect`).
  - Нативное приложение на Kotlin + Jetpack Compose Material 3: `QuicttVpnService`, `QuicttTileService`, 5 вкладок UI, QR-импорт (`ZXing`), split tunneling по пакетам, автопауза на доверенных Wi-Fi SSID и модульные policy-компоненты с JUnit-тестами.
- **Сборка пакетов и CI/CD (Этап 5.1):**
  - Генератор Entware-пакетов `scripts/entware/build-ipk.sh` (`aarch64-3.10`, `mipsel-3.4`, `armv7-3.2`, `x64-3.2`).
  - Workflow `Build Android Client` (`build-android.yml`) и автоматическая публикация релизов по тегам `v*` (`release.yml`).

### Fixed
- Уточнена документация и интерфейс Web UI: установка на роутеры позиционируется исключительно под среду Entware (`/opt`), исправлена опечатка флага `-ndms-tag` -> `-tag` в `README.md`.

## [0.1.0-alpha] - 2026-12-05

### Added
- **Этап 0–3:** Go-ядро (`obfs`, `protocol`, `liveness`, `transport`, `ClientEngine`), серверный демон (`config`, `ndms` RCI `OpkgTun`, pure-Go `tun`, `daemon`, CLI), скрипты Entware (`install.sh`, `S99quictt`, netfilter-хук), встроенный Web UI на Svelte + Vite (`//go:embed`) на порту `2223` с REST/WebSocket API и базовые GitHub Actions workflows.
