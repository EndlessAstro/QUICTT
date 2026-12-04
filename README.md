# QUICTT

[![CI](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](LICENSE)

**QUICTT** (*QUIC + TURN Tunnel*) — открытый VPN-туннель на базе **QUIC (TLS 1.3 + RFC 9221 Datagrams)**, созданный для стабильной работы в нестабильных мобильных сетях и условиях жёсткой фильтрации («белые списки», DPI) с упором на размещение сервера на роутерах **Netcraze / Keenetic (Entware)**.

---

## Ключевые особенности

- **Без замираний и перезапусков:** двусторонняя проверка живости «комфортным шумом» (`0x02`/`0x03`) и защита от сна Android Doze — канал не умирает при простое и не шлёт трафик в «чёрную дыру».
- **Стабильность на плохих сетях:** управление перегрузкой **BBR**, миграция соединений по `Connection ID`, компактный пул потоков (4–8 вместо 32) с живым рейтингом задержек (EWMA RTT) и привязкой соединений (5-tuple flow pinning).
- **Управляемые режимы:**
  - **Прямой скрытый QUIC** (поддержка IP и доменов вроде CrazeDNS) с ключевой обфускацией и защитой от активного сканирования портов — не держит TURN-звонок зря, когда БС нет.
  - **TURN-пул** поверх стандартного `pion/turn` и модульного интерфейса `TurnCredentialsProvider`.
  - **Автопилот** (опциональный, включается/отключается пользователем).
- **Дружба с Netcraze / Keenetic и `firc`:** автоматический подбор свободного `OpkgTunX` через RCI, присвоение настраиваемого тега **`QUICTT`**, настройка `ip tcp adjust-mss pmtu`, автовосстановление правил `netfilter` при переподключении интернета.
- **Красивый встроенный Web UI (порт `2223`):** единый бинарник со встроенным интерфейсом на Svelte (дашборд скорости, клиенты, QR-коды `quictt://`, настройки тега и логи).
- **Собственное Android-приложение:** Kotlin + Jetpack Compose (Material 3) поверх того же Go-ядра через `gomobile`.

---

## Архитектура репозитория

```text
QUICTT/
├── core/       # Общее Go-ядро протокола (обфускация, QUIC, liveness, TURN-пул)
├── server/     # Сервер Entware / VPS (TUN, Netcraze RCI, API, база клиентов)
├── webui/      # Фронтенд Web UI (Svelte + Vite, вшивается через go:embed)
├── android/    # Android-приложение (Kotlin + Jetpack Compose + gomobile)
├── scripts/    # Скрипты установки Entware (install.sh, S99quictt, netfilter-хук)
└── docs/       # Документация и план разработки
```

---

## Документация проекта

- [`docs/STATUS.md`](docs/STATUS.md) — текущий этап, статус готовности и журнал решений.
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) — подробная архитектура, схемы работы с `firc` и выбор подходов.
- [`docs/PROTOCOL.md`](docs/PROTOCOL.md) — спецификация пакетов, обфускации, liveness и формата `quictt://`.
- [`docs/ROADMAP.md`](docs/ROADMAP.md) — поэтапный план реализации и критерии проверки.
- [`AGENTS.md`](AGENTS.md) — постоянный контекст для AI-ассистентов.

---

## Планируемая установка на роутер (Entware, после релиза Этапа 2 / 5)

```sh
wget -qO- https://raw.githubusercontent.com/EndlessAstro/QUICTT/main/scripts/entware/install.sh | sh
```
*(Поддерживается также `curl -fsSL` и офлайн-установка из архива с проверкой `SHA256SUMS.txt`.)*

---

## Лицензия

Проект распространяется под свободной лицензией **GNU General Public License v3.0** — подробности в файле [`LICENSE`](LICENSE).
