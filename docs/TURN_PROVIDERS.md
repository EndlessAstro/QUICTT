# Подключение внешних TURN-провайдеров (RFC 5766 / WebRTC)

> **Принцип архитектуры QUICTT (`AGENTS.md`, правило №2):** ядро, сервер, Web UI и Android-клиент **не содержат** встроенных скрейперов закрытых API (включая сторонние мессенджеры/видеосервисы), подмены `client_id` или обходов CAPTCHA. Вместо этого доступ к TURN-ретрансляторам изолирован за открытым интерфейсом **`TurnCredentialsProvider`** и стандартными контрактами (RFC 5766, WebRTC `iceServers` JSON, внешний Android `ContentProvider`).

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
