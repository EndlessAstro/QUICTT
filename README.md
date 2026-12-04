# QUICTT

[![Checking & Tests](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml)
[![Build Entware & VPS Binaries](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-entware.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-entware.yml)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](LICENSE)

**QUICTT** (*QUIC + TURN Tunnel*) — собственный open-source VPN-протокол и набор инструментов на базе **QUIC (TLS 1.3 + RFC 9221 Datagrams)**, созданный для стабильной работы в нестабильных мобильных сетях и условиях жёсткой фильтрации («белые списки», DPI) с упором на размещение сервера на роутерах **Netcraze / Keenetic (Entware)** и бесшовную связку с **`firc`**.

---

## Как это работает (Архитектура)

```mermaid
flowchart LR
    Phone["📱 Телефон (QUICTT App)"] -->|"Прямой скрытый QUIC (ChaCha20-Poly1305)"| Port56000["🏠 Роутер Netcraze / VPS (:56000 DualConn)"]
    Phone -->|"TURN-пул (4-8 потоков + RTP-обёртка)"| Relay["🌐 TURN-релей"] --> Port56000
    Port56000 -->|"QUIC RFC 9221 + Анти-сон 0x02/0x03"| OpkgTun["🔌 OpkgTunX (тег: QUICTT)"]
    OpkgTun -->|"Перехват в firc (LAN -> FakeIP)"| Firc["🔀 firc"]
    Firc -->|"Заблокированные домены"| VLESS["🌍 VLESS / Внешний туннель"]
    Firc -->|"Обычный трафик"| WAN["📡 Домашний интернет (WAN)"]
```

- **Один UDP-порт (`56000`) для всего (`DualConn`):** сервер одновременно принимает прямой скрытый QUIC (при выключенных белых списках) и TURN-потоки с RTP-маскировкой, отбрасывая любой мусор и активное сканирование портов с **0 байтами ответа**.
- **Никаких тихих зависаний:** двусторонний планировщик «комфортного шума» (`0x02` ↔ `0x03`) с защитой от сна Android Doze (`freezeGap > 5s`).
- **Стабильность на плохих сетях и в медиа (Telegram / YouTube):** компактный пул из 4–8 потоков с оценкой EWMA RTT и привязкой соединений по 5-tuple — деградировавший канал обходится мгновенно без сброса VPN и IP-адреса.
- **Управляемые режимы:** предсказуемый ручной переключатель **`Только Прямой`** / **`Только TURN`** + отключаемый **`Автопилот`**.

---

## Поддерживаемые платформы

| Устройство / Среда | Архитектура | Бинарник / Клиент | Статус |
| :--- | :--- | :--- | :--- |
| **Netcraze Ultra (NC-1812)** / Keenetic ARM64 | `linux/arm64` | `quictt-server-linux-arm64` + RCI `OpkgTun` | ✅ Собирается |
| **Keenetic (ARMv7)** | `linux/armv7` | `quictt-server-linux-armv7` | ✅ Собирается |
| **Keenetic (MIPS softfloat, 128+ МБ ОЗУ)** | `linux/mipsel` | `quictt-server-linux-mipsel-softfloat` (`GOMEMLIMIT=28MiB`) | ✅ Собирается |
| **Обычный Linux VPS (Ubuntu / Debian / Alpine)** | `linux/amd64` | `quictt-server-linux-amd64` (`-no-ndms`) | ✅ Собирается |
| **Встроенный Web UI роутера (порт `2223`)** | Svelte + Vite (`go:embed`) | Внутри `quictt-server` | ⏳ Этап 3 |
| **Android-клиент** | ARM64 / ARMv7 / Universal | Material 3 + `gomobile` `.aar` | ⏳ Этап 4 |

---

## Установка на роутер (Entware) и интеграция с `firc`

> По умолчанию `quictt-server` не конфликтует с `awg-manager` (порт `2222`, чужие `OpkgTun`) и `firc` (порт `666`): он сам находит свободный слот `OpkgTunX`, задаёт ему тег **`QUICTT`**, включает `ip tcp adjust-mss pmtu`, ставит `permit-all` ACL и вешает хук в `/opt/etc/ndm/netfilter.d/100-quictt.sh`.

1. **Установка одной командой по SSH на роутере** *(после публикации релиза Этапа 5 — или с локальной сборкой рядом со скриптом)*:
   ```sh
   wget -qO- https://raw.githubusercontent.com/EndlessAstro/QUICTT/main/scripts/entware/install.sh | sh
   ```
   *(Либо через `curl -fsSL ... | sh`.)*

2. **Подключение перехвата в `firc`:**
   Откройте Web UI `firc` → **`Настройки` → `Netfilter` → `Интерфейсы LAN` → `Добавить`** → выберите тег **`QUICTT`**.

3. **Управление клиентами через CLI (пока пишется Web UI на Этапе 3):**
   ```sh
   /opt/bin/quictt-server -config-dir /opt/etc/quictt -host myrouter.netcraze.pro -add-client "MyPhone"
   ```

---

## Структура репозитория

```text
QUICTT/
├── core/               # Общее Go-ядро (obfs, protocol, liveness, transport, ClientEngine)
├── server/             # Сервер (config, ndms RCI, tun, daemon)
├── cmd/quictt-server/  # Точка входа серверного бинарника
├── scripts/            # Entware install.sh, S99quictt, netfilter-hook.sh и скрипты кросс-сборки
├── .github/workflows/  # CI (Checking & Tests, Build Entware & VPS Binaries)
└── docs/               # ARCHITECTURE.md, PROTOCOL.md, ROADMAP.md, STATUS.md
```

---

## Прогресс разработки

- [x] **Этап 0:** Архитектура, спецификация протокола `QUICTT v1`, дорожная карта
- [x] **Этап 1:** Ядро протокола `core/` (19 тестов + E2E-проверка фейловера и anti-probing)
- [x] **Этап 2:** Сервер под Netcraze / Entware + `DualConn` + `OpkgTun` тег `QUICTT` + `install.sh` + кросс-сборка 4 архитектур
- [ ] **Этап 3:** Встроенный Web UI на Svelte (`webui/`, порт `2223`)
- [ ] **Этап 4:** Собственное Android-приложение (Kotlin + Compose + `gomobile`) и доработка Автопилота
- [ ] **Этап 5:** Релизный GitHub Actions (`.apk` + бинарники в Releases) и боевые тесты на `NC-1812`

Подробности: [`docs/STATUS.md`](docs/STATUS.md) · [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) · [`docs/PROTOCOL.md`](docs/PROTOCOL.md) · [`docs/ROADMAP.md`](docs/ROADMAP.md) · [`CHANGELOG.md`](CHANGELOG.md) · [`CONTRIBUTING.md`](CONTRIBUTING.md)

---

## Лицензия

Проект распространяется под свободной лицензией **GNU General Public License v3.0** — см. [`LICENSE`](LICENSE).
