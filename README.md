<div align="center">

# QUICTT

**L3 VPN-туннель поверх QUIC (RFC 9000 / RFC 9221) с поддержкой прямого обфусцированного UDP и многопоточных TURN-релеев**

<sub>Linux · Entware / NDMS · Android (в разработке)</sub>

<br/>

[![Guard](https://github.com/EndlessAstro/QUICTT/actions/workflows/guard.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/guard.yml)
[![Checking & Tests](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml)
[![WebUI Build & Check](https://github.com/EndlessAstro/QUICTT/actions/workflows/webui.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/webui.yml)
[![Build Entware & VPS Binaries](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-entware.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-entware.yml)
[![Security & Vulncheck](https://github.com/EndlessAstro/QUICTT/actions/workflows/security.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/security.yml)
[![Go](https://img.shields.io/badge/Go-1.24%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](LICENSE)

<p>
  <a href="#обзор-и-архитектура">Обзор и архитектура</a> ·
  <a href="#технические-возможности">Технические возможности</a> ·
  <a href="#поддерживаемые-платформы">Платформы</a> ·
  <a href="#установка-и-запуск">Установка и запуск</a> ·
  <a href="#сборка-и-тестирование-из-исходников">Сборка и тесты</a> ·
  <a href="#структура-репозитория-и-документация">Документация</a>
</p>

</div>

---

## Обзор и архитектура

**QUICTT** (*QUIC + TURN Tunnel*) — L3 IP-туннель на Go, инкапсулирующий трафик сетевого интерфейса `TUN` в ненадёжные дейтаграммы **QUIC RFC 9221** поверх единого зашифрованного канала TLS 1.3 (ALPN `quictt/1`) с надёжным управляющим потоком `Stream 0`.

```text
+-----------------------------------------------------------------------+
| Клиент (Go ClientEngine / мобильный TUN)                              |
|  - L3 TUN -> 1-байтный заголовок кадра (0x01 IP, 0x02/0x03 Liveness)   |
|  - Режим direct: ChaCha20-Poly1305 AEAD + стартовый jitter-padding     |
|  - Режим turn:   пул 4-8 потоков TURN (RFC 5766) + RTP v2 XOR-обёртка  |
+-------------------+-----------------------------------+---------------+
                    |                                   |
        [Прямой канал UDP]                 [TURN-реле (RFC 5766)]
                    |                                   |
                    +-----------------+-----------------+
                                      |
                                      v
+-----------------------------------------------------------------------+
| Сервер QUICTT (UDP :56000, DualConn)                                  |
|  - Одновременный приём direct AEAD и TURN-RTP на одном сокете         |
|  - Тихий отброс неаутентифицированных/искажённых дейтаграмм (0 байт)  |
|  - Мультиплексирование клиентов по IP подсети (по умолчанию 10.77.0.0/24)
+-------------------------------------+---------------------------------+
                                      |
                                      v
+-----------------------------------------------------------------------+
| Системный интерфейс уровня L3                                         |
|  - Linux VPS:  TUN-интерфейс (quictt0, без CGO, netlink/ioctl)        |
|  - NDMS/Entware: автопоиск свободного OpkgTunX, тег описания (QUICTT) |
|  -> Таблица маршрутизации / NAT / политики маршрутизации / netfilter  |
+-----------------------------------------------------------------------+
```

### Выбор транспортной модели

1. **QUIC RFC 9221 Datagrams вместо TCP-туннелей:** внутренние TCP-соединения не попадают в двойное управление окном перегрузки и head-of-line blocking на уровне транспортного потока, сохраняя контроль перегрузки BBR/CUBIC и аутентифицированное шифрование TLS 1.3.
2. **Прямой L3-туннель внутри QUIC вместо WireGuard-over-DTLS:** исключается двойное шифрование полезной нагрузки и дублирование state-машин keepalive; при `MTU = 1280` итоговый внешний UDP-пакет с учётом 28-байтного AEAD-оверхеда (~1370 байт) укладывается в стандартный Ethernet PMTU 1500 без IP-фрагментации.
3. **Разделение плоскостей управления и данных:** авторизация, выдача конфигурации интерфейса (`10.77.0.x`, DNS, MTU) и диагностические запросы выполняются по надёжному потоку `Stream 0`, а пересылка IP-пакетов и зондов живости — через QUIC Datagrams.

---

## Технические возможности

- **Единый UDP-приёмник (`DualConn`, порт `56000` по умолчанию):** сервер одновременно обслуживает прямое соединение (`direct`, ключ `K_obfs`, выводимый через HKDF-SHA256 + `ChaCha20-Poly1305`) и TURN-инкапсуляцию (12-байтный заголовок RTP v2 с динамическим XOR-маскированием QUIC-заголовков). Пакеты, не прошедшие проверку ключа или минимальной длины, отбрасываются без отправки ответа (anti-probing).
- **Двусторонний планировщик живости (`0x02` / `0x03`) и защита от сна ОС:** клиент с настраиваемым джиттером (`8–14 с` в активном состоянии, `20–30 с` в фоне) отправляет дейтаграмму `FRAME_NOISE_PING`, сервер обязан ответить `FRAME_NOISE_PONG`. При обнаружении скачка системных часов (`freezeGap > 5 с`, характерно для Android Doze) таймеры простоя обнуляются и потокам выдаётся окно `5 с` на восстановление без ложного разрыва сессии.
- **Оптимизированный пул TURN-аллокаций (`4–8` потоков) с 5-tuple flow pinning:** вместо распыления пакетов по десяткам неуправляемых сокетов каждый TCP/UDP-поток из `TUN` привязывается по 5-tuple к каналу с минимальным рейтингом `ewma_rtt_ms + consecutive_misses * 500`. При деградации потока затронутые соединения переносятся на здоровый канал без сброса виртуального IP и пересоздания `TUN`. Аллокации TURN ограничены глобальным интервалом (`allocateGate >= 200 мс`).
- **Аутентификация по SHA-256 пину сертификата (`cert_pin`):** клиент проверяет отпечаток самоподписанного ECDSA-сертификата сервера из профиля `quictt://` без обращения к внешним УЦ и без раскрытия целевого домена в открытом SNI.
- **Управляемый выбор транспорта:** детерминированные ручные режимы `direct` и `turn`, а также опциональный отключаемый режим `auto` (`ModeAuto`).
- **Интеграция с роутерами NDMS (Entware) и Linux VPS:** при отсутствии флага `-no-ndms` сервер обращается к локальному RCI (`http://127.0.0.1:79/rci/`), находит первый свободный индекс `OpkgTunX`, задаёт ему настраиваемый тег (`description`, по умолчанию `QUICTT`), настраивает IP-адрес, `ip tcp adjust-mss pmtu` и firewall ACL. Идемпотентный хук `/opt/etc/ndm/netfilter.d/100-quictt.sh` восстанавливает правила NAT/FORWARD после переинициализации таблиц прошивкой.
- **Изолированная граница провайдеров TURN (`TurnCredentialsProvider`):** ядро и сервер поддерживают стандартный RFC 5766 URI (`turn://`) и предоставляют чёткий интерфейс для подключения внешних источников временных учётных данных без включения проприетарных или недокументированных API-клиентов в состав проекта.

---

## Поддерживаемые платформы

| Целевая среда | Архитектура | Артефакт / компонент | Статус |
| :--- | :--- | :--- | :--- |
| **Linux / Entware ARM64** (NDMS 5.2+ и одноплатники) | `linux/arm64` | `quictt-server-linux-arm64` + RCI `OpkgTun` | Поддерживается |
| **Linux / Entware ARMv7** | `linux/armv7` | `quictt-server-linux-armv7` | Поддерживается |
| **Linux / Entware MIPS (softfloat)** | `linux/mipsel` | `quictt-server-linux-mipsel-softfloat` (`GOMEMLIMIT=28MiB`) | Поддерживается |
| **Linux VPS / серверы x86_64** | `linux/amd64` | `quictt-server-linux-amd64` (`-no-ndms`) | Поддерживается |
| **Встроенный Web UI роутера (порт `2223`)** | Svelte + Vite (`go:embed`) | Встроен в `quictt-server` | Поддерживается |
| **Android-клиент** | Kotlin + Jetpack Compose + `gomobile` `.aar` | APK (ARM64 / ARMv7 / Universal) | В разработке (Этап 4) |

---

## Установка и запуск

### На роутер (Entware / NDMS)

Автоматическая установка с определением архитектуры (`aarch64`, `mipsel`, `armv7`, `x86_64`), проверкой `SHA256SUMS.txt`, регистрацией службы `/opt/etc/init.d/S99quictt` и netfilter-хука:

```sh
wget -qO- https://raw.githubusercontent.com/EndlessAstro/QUICTT/main/scripts/entware/install.sh | sh
```

Для офлайн-установки поместите собранный бинарник `quictt-server-linux-<arch>` и (опционально) `SHA256SUMS.txt` рядом с `install.sh` и запустите скрипт локально.

При использовании системы на базе **NDMS** созданный интерфейс `OpkgTunX` регистрируется с тегом **`QUICTT`** (параметр `-ndms-tag`), что позволяет привязывать к нему стандартные политики маршрутизации роутера или правила внешних модулей policy routing / netfilter.

### На обычный Linux VPS

Скачайте бинарник `quictt-server-linux-amd64` из [GitHub Releases](https://github.com/EndlessAstro/QUICTT/releases) (или соберите из исходников) и запустите сервер в режиме чистого Linux `TUN`:

```sh
# 1. Инициализация конфигурации и добавление первого клиента
sudo ./quictt-server -config-dir /etc/quictt -no-ndms -host 203.0.113.10 -add-client "Device1"

# 2. Запуск демона туннеля и Web UI (порт 2223; для отключения панели передайте -webui off)
sudo ./quictt-server -config-dir /etc/quictt -no-ndms -host 203.0.113.10
```

Для локальной отладки интерфейса и API без прав `root`/создания системного TUN доступен флаг `-memory-tun`.

### Управление профилями через CLI

```sh
# Добавить клиента и вывести URI профиля quictt://...
quictt-server -config-dir /opt/etc/quictt -host myrouter.example.org -add-client "Laptop"

# Список клиентов и счётчики RX/TX
quictt-server -config-dir /opt/etc/quictt -list-clients

# Повторно вывести URI для существующего клиента по ID
quictt-server -config-dir /opt/etc/quictt -show-uri "<client-id>"
```

*(Примечание: примеры адреса `203.0.113.10` и домена `myrouter.example.org` приведены в соответствии с RFC 5737 / RFC 2606.)*

---

## Сборка и тестирование из исходников

Требуется **Go 1.24+**:

```sh
# Статический анализ и полный прогон тестов (включая E2E и тесты failover)
go vet ./...
go test -race -v -count=1 ./...

# Кросс-компиляция серверных бинарников для всех архитектур + SHA256SUMS.txt
bash scripts/build-server.sh
```

На Windows для кросс-компиляции используйте PowerShell-скрипт:

```powershell
powershell -ExecutionPolicy Bypass -File scripts/build-server.ps1
```

Готовые артефакты помещаются в каталог `dist/`.

---

## Структура репозитория и документация

```text
QUICTT/
├── core/               # Ядро протокола (obfs, protocol, liveness, transport, ClientEngine)
├── server/             # Серверные пакеты (config, ndms RCI, tun без CGO, daemon, Web UI API)
├── webui/              # Фронтенд Svelte + Vite (встраивается в бинарник через go:embed)
├── cmd/quictt-server/  # CLI и точка входа серверного демона
├── scripts/            # Скрипты установки Entware (install.sh, S99quictt, netfilter-hook.sh) и сборки
├── .github/workflows/  # CI/CD: Guard, Checking & Tests, WebUI, Build Entware & VPS, Security
└── docs/               # Технические спецификации и статус разработки
```

Подробная техническая документация:
- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) — компонентная архитектура, подсистемы и модели маршрутизации трафика
- [`docs/PROTOCOL.md`](docs/PROTOCOL.md) — спецификация протокола QUICTT v1 (форматы кадров, AEAD/RTP обёртки, URI `quictt://`)
- [`docs/ROADMAP.md`](docs/ROADMAP.md) — план разработки по этапам и критерии верификации
- [`docs/STATUS.md`](docs/STATUS.md) — текущий прогресс и журнал архитектурных решений
- [`CHANGELOG.md`](CHANGELOG.md) · [`CONTRIBUTING.md`](CONTRIBUTING.md)

---

## Лицензия

Проект распространяется под свободной лицензией **GNU General Public License v3.0** — подробности в файле [`LICENSE`](LICENSE).
