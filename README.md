<div align="center">

# QUICTT

<strong>L3 VPN-туннель поверх QUIC (RFC 9000 / RFC 9221) с прямым обфусцированным UDP и пулом TURN-релеев.</strong>
<br/>
<sub>Entware (aarch64, mipsel, armv7, x64) · Linux VPS · Android</sub>

<br/>

[![Guard](https://github.com/EndlessAstro/QUICTT/actions/workflows/guard.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/guard.yml)
[![Checking & Tests](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/ci.yml)
[![WebUI Build & Check](https://github.com/EndlessAstro/QUICTT/actions/workflows/webui.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/webui.yml)
[![Build Entware packages](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-entware.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-entware.yml)
[![Build Android Client](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-android.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/build-android.yml)
[![Security & Vulncheck](https://github.com/EndlessAstro/QUICTT/actions/workflows/security.yml/badge.svg)](https://github.com/EndlessAstro/QUICTT/actions/workflows/security.yml)
[![License: GPL v3](https://img.shields.io/badge/License-GPLv3-blue.svg)](LICENSE)

<p>
  <a href="#как-это-работает">Как это работает</a> ·
  <a href="#возможности">Возможности</a> ·
  <a href="#установка-в-entware">Установка в Entware</a> ·
  <a href="#установка-на-linux-vps">Linux VPS</a> ·
  <a href="#android-клиент">Android-клиент</a> ·
  <a href="#сборка-из-исходников">Сборка</a> ·
  <a href="#ссылки-и-лицензия">Документация</a>
</p>

</div>

> [!CAUTION]
> **АРХИВ / НЕ ДО КОНЦА РАБОЧИЙ ЭКСПЕРИМЕНТАЛЬНЫЙ ПРОЕКТ:** Разработка и поддержка QUICTT полностью прекращены, репозиторий архивирован. Представленный код и сборки являются незаконченными экспериментальными наработками и могут работать нестабильно, частично или не работать вовсе.
>
> **Отказ от ответственности (Disclaimer):** Автор не несёт никакой ответственности за распространение, модификацию, использование, неработоспособность или любые последствия применения данного ПО, его исходного кода и сборок. Всё содержимое репозитория предоставляется **«КАК ЕСТЬ» (AS IS)** без каких-либо гарантий (см. разделы 15–16 лицензии [GNU GPL v3.0](LICENSE)). Исходный код оставлен исключительно в ознакомительных и справочных целях.

**QUICTT** (*QUIC + TURN Tunnel*) — открытый L3 IP-туннель на Go, инкапсулирующий сетевой трафик уровня `TUN` в ненадёжные дейтаграммы **QUIC RFC 9221** поверх единого канала TLS 1.3 (ALPN `quictt/1`) со встроенным веб-интерфейсом на роутере (порт `2223`) и нативным Android-клиентом (Kotlin + Jetpack Compose + `gomobile`). На роутерах проект устанавливается **исключительно пакетом или скриптом в среду Entware (`/opt`)**.

---

## Как это работает

```text
+-----------------------------------------------------------------------+
| Android-клиент (Kotlin + Compose + core/mobile gomobile .aar)         |
|  - VpnService TUN -> 1-байтный кадр (0x01 IP, 0x02/0x03 Liveness)     |
|  - direct: ChaCha20-Poly1305 AEAD + handshake jitter padding          |
|  - turn:   пул 4-8 потоков TURN (RFC 5766) + SRTP-маскировка            |
|  - auto:   автопереключение + stateless эхо-проба 0x04 прямого канала |
+-------------------+-----------------------------------+---------------+
                    |                                   |
        [Прямой канал UDP]                 [TURN-реле (RFC 5766)]
                    |                                   |
                    +-----------------+-----------------+
                                      |
                                      v
+-----------------------------------------------------------------------+
| Сервер quictt-server (UDP :56000 DualConn + Web UI :2223)             |
|  - Приём direct AEAD, TURN-SRTP и 0x04 эхо-проб на одном сокете       |
|  - Тихий отброс неаутентифицированных/искажённых UDP-пакетов (0 байт) |
|  - Мультиплексирование клиентов в виртуальной подсети 10.77.0.0/24    |
+-------------------------------------+---------------------------------+
                                      |
                                      v
+-----------------------------------------------------------------------+
| Системный интерфейс уровня L3                                         |
|  - Entware на роутере: автопоиск свободного OpkgTunX через RCI (79),  |
|    присвоение тега (по умолчанию QUICTT), MSS clamping и netfilter.d  |
|  - Linux VPS: чистый TUN-интерфейс (quictt0, netlink/ioctl без CGO)   |
+-----------------------------------------------------------------------+
```

1. **QUIC RFC 9221 Datagrams без TCP-over-TCP:** внутренние соединения не попадают в двойное управление окном перегрузки и head-of-line blocking на уровне транспортного потока, сохраняя контроль перегрузки BBR/CUBIC и аутентифицированное шифрование TLS 1.3.
2. **Один криптографический слой вместо WireGuard-over-DTLS:** при `TUN MTU = 1280` внешний AEAD-пакет (~1370 байт с учётом 28-байтного оверхеда `ChaCha20-Poly1305`) гарантированно укладывается в Ethernet PMTU 1500 без IP-фрагментации.
3. **Разделение плоскостей управления и данных:** авторизация, выдача IP/DNS/MTU и диагностические запросы идут по надёжному потоку `Stream 0`, а L3-пакеты и зонды живости — в ненадёжных QUIC-дейтаграммах.

---

## Возможности

- **Единый UDP-приёмник (`DualConn`, порт `56000`):** сервер одновременно обслуживает прямое подключение (`direct`, `HKDF-SHA256` + `ChaCha20-Poly1305`), SRTP-маскировку через TURN (`turn`: RTP-заголовок + AES-CTR + HMAC-SHA1-80, с обратной совместимостью со старым RTP-форматом) и безсессионные эхо-пробы прямого пути (`0x04`/`0x05`). Неаутентифицированные пакеты отбрасываются с `0` байтами ответа (anti-probing).
- **Двусторонний планировщик живости (`0x02`/`0x03`) и защита от Android Doze:** интервалы проверки `8–14 с` (экран включён) и `20–30 с` (экран выключен). При скачке системных часов (`freezeGap > 5 с`) счётчики простоя сбрасываются и потокам выдаётся 5-секундное окно восстановления без ложного разрыва сессии.
- **Пул TURN-потоков (по умолчанию `9`) со spray-диспетчером:** крупные пакеты (> 128 байт) и потоки после первых 64 пакетов раздаются round-robin по всем здоровым каналам, мелкие (TCP ACK, DNS) и handshake остаются на канале с лучшим рейтингом `ewma_rtt_ms + consecutive_misses * 500`. Один TCP-поток больше не заперт на одном релее — это была главная причина низкой скорости. Сокетные буферы 4 МБ, MTU 1360 и развязанный TUN-loop на Android. При деградации канала соединения мгновенно переносятся на здоровый путь без пересоздания `TUN`. Параллельные аллокации ограничиваются `allocateGate >= 200 мс`.
- **Ручной выбор и настраиваемый `Автопилот`:** явная фиксация режимов `direct` и `turn`, а также отключаемый `auto` с гистерезисом переключения, cooldown-интервалом, фильтрацией отсутствия физической сети и фоновой проверкой возврата на прямой путь пакетами `0x04`.
- **Работа внутри Entware на роутере и на Linux VPS:** в Entware (`/opt`) демон через локальный RCI роутера (`http://127.0.0.1:79/rci/`) выделяет первый свободный интерфейс `OpkgTunX`, задаёт ему настраиваемый тег описания (`-tag`, по умолчанию **`QUICTT`**), настраивает адрес, `ip tcp adjust-mss pmtu` и правила доступа, чтобы интерфейс можно было выбирать в системных политиках маршрутизации и внешних модулях policy routing.
- **Встроенный Web UI (порт `2223`):** панель на Svelte + Vite вшита в бинарник `quictt-server` через `go:embed` — живой график трафика, список активных сессий, генерация ссылок `quictt://` и QR-кодов (с кнопкой «Включить VK Teams (авто)» вместо полей VK-ссылок), изменение тега интерфейса и проверка обновлений на GitHub Releases.
- **Чистая граница провайдеров TURN (`TurnCredentialsProvider` / `MultiTurnCredentialsProvider`):** стандартный RFC 5766 `turn://` / `turns://` работает из коробки; на Android дополнительно предусмотрен внешний слот `ContentProvider`. Отдельный отключаемый модуль **`core/turnvk`** получает TURN-учётки VK Calls двумя способами: **VK Teams** (анонимный гость — без аккаунта, токена и ссылок, режим по умолчанию) или по токену пользователя — по одному набору на каждый поток пула, без автоматического решения капчи. Вход по чужой ссылке/хешу звонка удалён: VK отвечает `error 960` (анонимные звонки отключены).
- **Самовосстанавливающийся файрвол:** сервер каждые 10 секунд проверяет правило `INPUT udp/<port> ACCEPT` и переустанавливает его, если NDMS или соседние менеджеры пересобрали цепочку; состояние видно в `/api/status` (`firewall_rule_present`).

---

## Установка в Entware

Требуется установленный **Entware** (`/opt`) и архитектура `aarch64`, `mipsel`, `armv7` или `x64`. На маломощных роутерах скрипт автозапуска `/opt/etc/init.d/S99quictt` автоматически включает `GOMEMLIMIT=28MiB` при объёме ОЗУ `< 256 МБ`.

### Вариант 1: пакет `.ipk` через `opkg` (рекомендуется)

Скачайте `.ipk` для вашей архитектуры из [GitHub Releases](https://github.com/EndlessAstro/QUICTT/releases) и установите пакет в Entware:

```sh
curl -L -O https://github.com/EndlessAstro/QUICTT/releases/download/<версия>/quictt_<версия>_<архитектура>.ipk
opkg install ./quictt_<версия>_<архитектура>.ipk
```

Доступные цели `.ipk`: `aarch64-3.10`, `mipsel-3.4`, `armv7-3.2`, `x64-3.2`.

> **Важно:** флаг `-L` при скачивании через `curl` обязателен, так как GitHub Releases отдаёт архивы через HTTP-перенаправление.

### Вариант 2: установочный скрипт

Автоматически определяет архитектуру через `opkg print-architecture`, проверяет контрольную сумму `SHA256SUMS.txt`, регистрирует службу `/opt/etc/init.d/S99quictt` и netfilter-хук `/opt/etc/ndm/netfilter.d/100-quictt.sh`:

```sh
wget -qO- https://raw.githubusercontent.com/EndlessAstro/QUICTT/main/scripts/entware/install.sh | sh
```

Для офлайн-установки поместите бинарник `quictt-server-linux-<arch>` и (опционально) `SHA256SUMS.txt` рядом со скриптом `install.sh` и запустите его локально.

После установки веб-интерфейс доступен по адресу роутера на порту **`2223`** (`http://<router-ip>:2223`), а созданный интерфейс `OpkgTunX` регистрируется в RCI роутера с тегом **`QUICTT`** (переопределяется в Web UI или флагом `-tag`).

### Удаление из Entware

```sh
# При установке из .ipk:
opkg remove quictt

# Либо при установке через install.sh:
sh -c "$(wget -qO- https://raw.githubusercontent.com/EndlessAstro/QUICTT/main/scripts/entware/uninstall.sh)"
```

---

## Установка на Linux VPS

Скачайте бинарник `quictt-server-linux-amd64` из [GitHub Releases](https://github.com/EndlessAstro/QUICTT/releases) (или соберите из исходников) и запустите сервер в режиме чистого Linux `TUN`:

```sh
# 1. Инициализация конфигурации и добавление первого клиента
sudo ./quictt-server -config-dir /etc/quictt -no-ndms -host 203.0.113.10 -add-client "Device1"

# 2. Запуск демона туннеля и Web UI (порт 2223; для отключения панели передайте -webui off)
sudo ./quictt-server -config-dir /etc/quictt -no-ndms -host 203.0.113.10
```

Доступные CLI-команды управления профилями:

```sh
quictt-server -config-dir /opt/etc/quictt -host myrouter.example.org -add-client "Laptop"
quictt-server -config-dir /opt/etc/quictt -list-clients
quictt-server -config-dir /opt/etc/quictt -show-uri "<client-id>"

# Профиль с режимом VK Teams (клиент сам создаст звонок и получит TURN-учётки)
# Флаг -vk-link принимает только маркер vkteams: ссылки, хеши и токены отклоняются.
quictt-server -config-dir /opt/etc/quictt -add-client "Phone-VK" -vk-link vkteams
```

> **VK Calls TURN:** основной режим — **VK Teams** (анонимный гость: клиент сам создаёт звонок и получает TURN-учётки, без аккаунта и токена). В `quictt://` и QR он кодируется маркером `vkteams`. Старые ссылки/хеши звонков больше не работают (VK отключил анонимные звонки, `error 960`), но клиент автоматически переходит на VK Teams. Токен VK вводится на устройстве (WebView или вручную) и хранится в защищённом хранилище Android. Подробности и предупреждения о ToS/flood-control — в [`docs/TURN_PROVIDERS.md`](docs/TURN_PROVIDERS.md).

Для локальной отладки Web UI и API без прав `root` и создания системного TUN доступен флаг `-memory-tun`. *(Адреса `203.0.113.10` и `myrouter.example.org` приведены в качестве примеров согласно RFC 5737 / RFC 2606.)*

---

## Android-клиент

Исходный код клиента находится в [`android/`](android/) и использует скомпилированное в `.aar` Go-ядро [`core/mobile/`](core/mobile/) через `gomobile`:

- **Вкладка «Туннель»:** выбор профиля `quictt://`, переключение режима `Прямой QUIC` / `TURN-пул`, тумблер отключаемого `Автопилота`, счётчики TX/RX и быстрый тайл в шторке Android (`QuickSettings`).
- **Вкладка «Профили»:** импорт ссылок `quictt://` из текста/буфера обмена/deep-link, сканирование QR-кода с изображения или снимка камеры, просмотр QR-кода профиля.
- **Вкладка «Каналы»:** таблица здоровья потоков пула (EWMA RTT, подряд идущие потери, рейтинг) и ручной тест `0x04` прямого UDP-пути без разрыва TURN-сессии.
- **Вкладка «Обход»:** исключение выбранных приложений из VPN (`VpnService.Builder.addDisallowedApplication`).
- **Вкладка «Настройки»:** RFC 5766 `turn://` серверы, слот внешнего `ContentProvider`, автопауза на доверенных Wi-Fi SSID (чтобы не замыкать домашний трафик через роутер) и живой журнал ядра.

Готовые `.apk` собираются автоматически в GitHub Actions ([`build-android.yml`](.github/workflows/build-android.yml) и [`release.yml`](.github/workflows/release.yml)).

---

## Сборка из исходников

Требуется **Go 1.24+** (и **Node.js 22+** для пересборки Web UI):

```sh
# Статический анализ и полный прогон тестов
go vet ./...
go test -race -v -count=1 ./...

# Кросс-компиляция бинарников (arm64, armv7, mipsel-softfloat, amd64)
bash scripts/build-server.sh

# Сборка Entware .ipk пакетов в dist/
bash scripts/entware/build-ipk.sh
```

На Windows для сборки серверных бинарников используйте `powershell -ExecutionPolicy Bypass -File scripts/build-server.ps1`. Для сборки Android `.aar` требуется `gomobile` и Android NDK (`bash scripts/build-android-aar.sh`).

---

## Ссылки и лицензия

```text
QUICTT/
├── core/               # Go-ядро протокола (obfs, protocol, liveness, transport, engine, mobile)
├── server/             # Демон, config, RCI-аллокатор OpkgTun, pure-Go TUN и Web UI API
├── webui/              # Фронтенд Svelte + Vite (go:embed в server/api)
├── android/            # Android-клиент на Kotlin + Jetpack Compose Material 3
├── cmd/quictt-server/  # CLI и точка входа сервера
├── scripts/            # Скрипты Entware (build-ipk.sh, install.sh, S99quictt, netfilter-hook.sh) и сборки
├── .github/workflows/  # CI/CD: Guard, Tests, WebUI, Entware .ipk, Android APK, Security, Release
└── docs/               # Спецификации протокола и архитектуры
```

- [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md) — компонентная архитектура и потоки данных
- [`docs/PROTOCOL.md`](docs/PROTOCOL.md) — спецификация протокола QUICTT v1 и формата `quictt://`
- [`docs/TURN_PROVIDERS.md`](docs/TURN_PROVIDERS.md) — подключение TURN-провайдеров (`coturn`, Cloudflare, HTTP JSON, `ContentProvider`) и режимы VK Calls TURN (`VK Teams` / `token`), производительность пула
- [`docs/TROUBLESHOOTING.md`](docs/TROUBLESHOOTING.md) — пошаговая диагностика «сервер не отвечает»: preflight-проба, файрвол хоста, облачная security group, CGNAT, `tcpdump` и `quictt-diagnose`
- [`docs/ROADMAP.md`](docs/ROADMAP.md) — план этапов разработки и критерии проверки
- [`docs/STATUS.md`](docs/STATUS.md) — текущий прогресс и журнал решений
- [`CHANGELOG.md`](CHANGELOG.md) · [`CONTRIBUTING.md`](CONTRIBUTING.md)

Проект распространяется под свободной лицензией **GNU General Public License v3.0** — подробности в файле [`LICENSE`](LICENSE).
