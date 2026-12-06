# Подключение внешних TURN-провайдеров (RFC 5766 / WebRTC)

> **Принцип архитектуры QUICTT (`AGENTS.md`, правило №2):** доступ к TURN-ретрансляторам изолирован за открытыми интерфейсами **`TurnCredentialsProvider`** / **`MultiTurnCredentialsProvider`** и стандартными контрактами (RFC 5766, WebRTC `iceServers` JSON, внешний Android `ContentProvider`). Отдельный **отключаемый** модуль `core/turnvk` использует только публичный `client_id` официального клиента, **собственный токен или ссылку на звонок пользователя** и **не содержит автоматического решения капчи** — капчу решает человек в WebView. Автоматические решатели капчи, подделка чужих учётных данных и скрейпинг закрытых API запрещены.

---

## Способ 1: Свой TURN-сервер (`coturn`) на VPS (рекомендуется)

Подходит, если у вас есть недорогой VPS с «белым» IP или доступным хостом, а роутер находится за строгой фильтрацией мобильного оператора.

1. Создайте `docker-compose.yml` на VPS (замените `203.0.113.10`, `quictt_user` и `strong_password`):

```yaml
services:
  coturn:
    image: coturn/coturn:4.6-alpine
    restart: unless-stopped
    network_mode: host
    command:
      - -n
      - --listening-port=3478
      - --fingerprint
      - --lt-cred-mech
      - --realm=quictt.example.org
      - --user=quictt_user:strong_password
      - --external-ip=203.0.113.10
      - --no-multicast-peers
      - --no-loopback-peers
```

2. Запустите контейнер (`docker compose up -d`) и откройте UDP/TCP порт `3478` в фаерволе VPS.
3. В Android-приложении QUICTT перейдите в **Настройки -> Нажать «Свой coturn / VPS» -> вставить `turn://quictt_user:strong_password@203.0.113.10:3478`**.
4. При необходимости переключите **Транспорт до TURN-реле** в **TCP** (если мобильный оператор режет UDP до порта `3478`).

---

## Способ 2: Cloudflare Calls TURN

1. В панели Cloudflare (`Calls -> TURN`) создайте ключ TURN и скопируйте **Key ID** и **API Token**.
2. В Android-приложении в разделе **Настройки** нажмите шаблон **Cloudflare TURN**, подставьте ваш `Key ID` в URL и токен в поле **Bearer-токен**.
3. Нажмите **Проверить TURN-провайдер** и затем **Сохранить**.

---

## Способ 3: Свой HTTP/HTTPS JSON-брокер (WebRTC `iceServers`)

QUICTT умеет забирать временные TURN-учётки по любому HTTP/HTTPS GET-запросу (с опциональным `Authorization: Bearer <токен>`). Поддерживаются два формата ответа:

### Формат A (стандарт WebRTC `iceServers`)

```json
{
  "iceServers": [
    {
      "urls": [
        "turn:relay1.example.org:3478?transport=udp",
        "turn:relay2.example.org:3478?transport=tcp"
      ],
      "username": "temp_user",
      "credential": "temp_password"
    }
  ],
  "ttl": 3600
}
```

### Формат B (плоский JSON)

```json
{
  "urls": [
    "turn:203.0.113.10:3478",
    "turn:203.0.113.11:3478"
  ],
  "username": "temp_user",
  "password": "temp_password",
  "ttl_sec": 3600
}
```

### Шаблон минимального локального/VPS HTTP-адаптера (Python stdlib)

Если вы получаете динамические TURN-параметры из собственного авторизованного источника (или выдаёте HMAC-учётки от `coturn` с `--use-auth-secret`), вы можете поднять лёгкий адаптер без сторонних зависимостей:

```python
#!/usr/bin/env python3
"""Minimal RFC 5766 HMAC / WebRTC JSON TURN broker for QUICTT."""
import base64, hashlib, hmac, json, os, time
from http.server import BaseHTTPRequestHandler, HTTPServer

TURN_HOST = os.environ.get("TURN_HOST", "203.0.113.10:3478")
TURN_SECRET = os.environ.get("TURN_AUTH_SECRET", "change-me")
BEARER_TOKEN = os.environ.get("BROKER_TOKEN", "my-secret-token")
TTL_SEC = 3600

def issue_hmac_creds():
    expiry = int(time.time()) + TTL_SEC
    username = f"{expiry}:quictt"
    digest = hmac.new(TURN_SECRET.encode(), username.encode(), hashlib.sha1).digest()
    credential = base64.b64encode(digest).decode()
    return {
        "iceServers": [{
            "urls": [f"turn:{TURN_HOST}?transport=udp", f"turn:{TURN_HOST}?transport=tcp"],
            "username": username,
            "credential": credential,
        }],
        "ttl": TTL_SEC,
    }

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        if BEARER_TOKEN and self.headers.get("Authorization") != f"Bearer {BEARER_TOKEN}":
            self.send_response(401)
            self.end_headers()
            return
        body = json.dumps(issue_hmac_creds()).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

if __name__ == "__main__":
    HTTPServer(("0.0.0.0", 8089), Handler).serve_forever()
```

---

## Способ 4: Внешний Android-плагин (`ContentProvider`)

Стороннее GPLv3-совместимое приложение-провайдер может поставлять временные TURN-учётки напрямую в QUICTT без передачи сетевых ключей в сам клиент:

- **URI / Authority:** `content://<authority>/credentials`
- **Метод `call(...)`:** `method = "get_credentials"`
  - В `extras: Bundle?` QUICTT передаёт ключ `"bootstrap_dns"` (например `"77.88.8.8"`), если пользователь выбрал пресет **DNS до подключения (для белых списков)**.
  - Ответный `Bundle` должен содержать строку `"credentials_json"` в формате Формата A (`iceServers`) или Формата B (`urls` + `username` + `password`).
- **Резервный `query(...)`:** первая строка курсора с колонкой `"credentials_json"` или `"turn_uri"`.

---

## Способ 5: VK Calls TURN (обход «белых списков»)

Отдельный отключаемый модуль **`core/turnvk`** превращает VK Calls в источник TURN-релеев: клиент ходит на TURN-серверы VK, поэтому фильтр видит только разрешённые адреса VK. Совместимость по проводу с qWDTT/csqtt не требуется — используется собственный протокол QUICTT поверх TURN. Начиная с `v0.3.9` поддерживаются два режима: **VK Teams (авто)** и **токен VK**; вход по чужой ссылке удалён (VK вернул `error 960`).

### Анонимный вход по чужой ссылке удалён (error 960)

VK отвечает на `messages.getCallPreview` ошибкой **`error 960: Call requires auth: anonymous calls are disabled`**. Режим `hash` (вход по чужой ссылке/хешу звонка) больше не работает ни в QUICTT, ни в qWDTT, поэтому в `v0.3.9` он **удалён из кода целиком**:

- `core/turnvk` не содержит ни `CallLink`, ни `CallLinks`, ни `NormalizeCallLink`; попытка передать ссылку возвращает `turnvk.ErrAnonymousCallsRemoved`;
- `protocol.ValidateVKLink` принимает в поле `vk` **только** маркер `vkteams` — ссылки, хеши и токены отклоняются на этапе разбора профиля;
- Android `VkSpecCodec` и `ProfileUriParser` понимают только `vkteams` и `{"vk_access_token":"stored"}`; чип «Ссылка / хеш звонка» удалён из UI;
- Web UI (QR, «Клиенты») больше не подставляет хеши: вместо поля ввода — кнопка «Включить VK Teams (авто)»;
- CLI `-vk-link` принимает только `vkteams`.

Старые профили со ссылками не ломаются молча: клиент показывает понятную ошибку «VK отключил анонимные звонки, отсканируйте профиль заново».

### Режим `token` (вход в VK, клиент создаёт звонок)

1. Android: **Настройки → VK Calls → «Токен VK» → «Войти в VK»**. Откроется обычный WebView OAuth; капчу и подтверждения решает человек.
2. `access_token` сохраняется в `EncryptedSharedPreferences` (Android Keystore) и **никогда** не попадает в `quictt://`, QR-код, логи или телеметрию.
3. Клиент создаёт приватный звонок (`messages.getCallToken → vchat.startConversation`) и на каждый поток пула делает отдельный `auth.anonymLogin + vchat.getConversationParams`, получая независимый набор TURN-учёток.

Альтернатива без WebView — вставить токен вручную (например, полученный вами в официальном клиенте/браузере).

### Режим `VK Teams` (анонимный гость, без аккаунта и без хешей)

Самый простой и устойчивый режим (в qWDTT 1.5.x он же основной). Модуль регистрирует **анонимного гостя VK Teams (VK WorkSpace)**, от его имени создаёт собственный звонок в OK Calls и берёт `turn_server` из ответа:

```
auth/guest              -> token, sn
aim/startSession        -> aimsid
okcalls/getAuthToken    -> auth_token
auth.anonymLogin        -> session_key
vchat.startConversation -> join_link + turn_server {urls, username, credential}
```

- Не нужны ни аккаунт VK, ни токен, ни ссылка на звонок, ни капча.
- Учётки живут около 8 часов (срок берётся из `username`), кэшируются на 2 часа и обновляются автоматически.
- Один гость/звонок обслуживает до 9 потоков пула; следующие 9 создают новый звонок.
- Защита от злоупотреблений: 1 регистрация в секунду, 3 попытки, пауза 1 минута после rate limit, не больше 20 регистраций за 10 минут.
- В Android: **Настройки → VK Calls → «VK Teams (авто)»**.
- В профиле и QR этот режим кодируется маркером `vkteams` в поле `vk` (совместимо с существующей схемой).

### VK Teams — режим по умолчанию

`core/turnvk` включает VK Teams всегда, когда не задан токен: это единственный режим, который не зависит от отключённых VK анонимных звонков. Токен (`token`), если он есть, имеет приоритет.

### Подготовка QR в Web UI

1. Откройте Web UI (`:2223`) → **Клиенты**.
2. Нажмите **«Включить VK Teams (авто)»** — в профиль попадёт только маркер `vkteams`. Это не хеш и не ссылка: клиент сам зарегистрируется как анонимный гость VK Teams, создаст звонок и получит TURN-учётки при подключении.
3. Создайте профиль/QR как обычно. TURN-учётки, ссылки на звонки и токены на сервере не сохраняются и в профиль не попадают.

Тот же переключатель есть в окне QR уже существующего клиента.

### Производительность пула (`v0.3.9`)

Один TURN-релей VK упирается в собственный лимит задолго до 50 Мбит/с, поэтому распределение трафика по пулу переработано:

- **spray-диспетчер** в `core/transport/pool.go`: крупные пакеты (> 128 байт) раздаются round-robin по всем здоровым релеям; мелкие (TCP ACK, DNS) и первые 64 пакета потока остаются на лучшем релее, чтобы не ломать handshake и RTT;
- **сервер** раздаёт обратное направление так же: мелкие пакеты держат sticky-соединение, крупные идут round-robin по всем соединениям клиента (`clientSlot.downlinkIdx`);
- **сокетные буферы** 4 МБ на сервере и на клиенте (ядро ограничивает значением `net.core.rmem_max`/`wmem_max`);
- **MTU 1360** по умолчанию и `InitialPacketSize` 1400 — меньше пакетов на те же мегабиты;
- **TUN-loop Android** развязан с отправкой: чтение TUN и `SendUplink` работают в разных горутинах с очередью 512 пакетов, чтобы не блокироваться на 32-датаграммной очереди quic-go;
- **9 потоков** по умолчанию (как в qWDTT).

Если после этого скорость всё ещё упирается в 3–5 Мбит/с на поток, следующий шаг — фаза 2 (QUIC-стримы вместо датаграмм или raw SRTP без внешнего QUIC congestion control).

### Ограничения и предупреждения

- **ToS VK:** использование TURN-серверов VK регулируется условиями сервиса. Ответственность за использование собственного аккаунта лежит на пользователе; проект не подделывает чужие учётные данные.
- **Flood-control:** VK отвечает ошибками `6/9/29` при слишком частых запросах. Провайдер сериализует запросы глобальным gate `250 мс` и типизирует лимиты (`IsFlood`); при flood-control остальные звонки не пробуются (лимит глобальный), а клиент получает понятную ошибку с просьбой повторить позже. Не ставьте больше 8–10 потоков.
- **Нестабильность API:** эндпоинты и `client_id` публичного клиента могут измениться без предупреждения. Модуль изолирован, его можно отключить, не затрагивая стандартный RFC 5766 TURN.
- **Проверка:** работоспособность конкретного звонка/аккаунта проверяется только на вашем устройстве и вашей сети.

### Как читать логи подключения (TURN)

В логах Android/клиента теперь видно каждый этап:

```
[STREAM #1] TURN allocate: relay=<relay-ip>:19302 proto=udp server=203.0.113.10:56000
[STREAM #1] TURN allocated: local=... server=203.0.113.10:56000
[STREAM #1] TURN preflight OK: server reachable, obfs key matches
```

- **Нет строки `TURN allocated`** — проблема на стороне VK: не выдались учётки, релей недоступен или сработал flood-control. Подождите и повторите, либо выберите «VK Teams (авто)».
- **`TURN preflight OK` есть, дальше `quic dial: timeout`** — релей до сервера дошёл и obfs-ключ совпал, значит проблема в SRTP/QUIC: чаще всего сервер собран из старой версии (до SRTP) или клиент/сервер из разных веток. Обновите сервер до той же версии, что и клиент.
- **`сервер не ответил на 0x04 эхо через TURN-релей`** — релей не достучался до сервера: `quictt-server` не запущен, UDP-порт (по умолчанию `56000`) закрыт файрволом/облачной группой безопасности, неверный публичный IP или профиль создан другим сервером (несовпадение obfs-ключа). В `v0.3.5+` сервер сам открывает порт; при `[DIAG] received=0` откройте порт в панели провайдера.
- **`context canceled` у всех потоков** — устаревшая сборка с последовательным дозвоном. В `v0.3.3+` потоки дозваниваются параллельно, и один медленный релей не отменяет остальные.

Полный пошаговый разбор «сервер не отвечает» (файрвол хоста, облачная security group, CGNAT, `tcpdump`, `quictt-diagnose`) — в [`docs/TROUBLESHOOTING.md`](TROUBLESHOOTING.md).

#### Что показывает сервер (`v0.3.5+`)

При старте сервер сам пытается открыть UDP-порт (`[FIREWALL] iptables: inserted INPUT accept rule for udp/56000`). Затем раз в 30 секунд он пишет диагностику:

```
[DIAG] no UDP packets received on 0.0.0.0:56000 yet. ... port is blocked ...
[DIAG] udp received=128 dropped=0 junk=0 probe=2 active=1
```

- **`received=0` (или предупреждение «no UDP packets received»)** — пакеты вообще не доходят до хоста. Откройте UDP-порт в панели облачного провайдера (security group / firewall), проверьте, что профиль указывает на реальный публичный IP, и что провайдер не использует CGNAT. Локальный файрвол сервер уже пытается настроить сам.
- **`received` растёт, но `dropped` тоже растёт, а `active=0`** — пакеты доходят, но не проходят аутентификацию/маскировку. Скорее всего, профиль и сервер используют разные obfs-ключи или клиент собран из другой ветки.
- **`active` больше нуля** — туннель поднялся.

В дашборде Web UI есть счётчик **«Получено UDP»** и предупреждение при нуле — это тот же показатель, что и `received` в логе.

### Проверка из CLI

```sh
# Профиль с режимом VK Teams (клиент сам создаст звонок)
quictt-server -add-client "Phone-VK" -vk-link vkteams

# Показать URI существующего клиента с режимом VK Teams
quictt-server -show-uri <client-id> -vk-link vkteams
```

Флаг `-vk-link` принимает только `vkteams`: ссылки, хеши и токены отклоняются при сборке профиля.

### Проверка доступности порта на сервере

```sh
# Входит в .ipk и в install.sh; работает и на роутере, и на VPS
quictt-diagnose 56000
```

Скрипт только читает состояние: показывает UDP-листенер, правила `iptables`/`nftables`/`ufw`/`firewalld`, адреса интерфейсов и процесс `quictt-server`, затем печатает следующие шаги. Если правило отсутствует, сервер добавит его сам при следующем старте (или вручную `iptables -I INPUT 1 -p udp --dport 56000 -j ACCEPT`); если правило есть, а клиенты не подключаются — открывайте порт в панели облачного провайдера.

> В профиль и QR попадает только маркер `vkteams`. Ни ссылка на звонок, ни токен туда не попадают: токен вводится на устройстве и хранится в защищённом хранилище.
