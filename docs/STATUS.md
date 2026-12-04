# Статус проекта QUICTT

**Текущий этап:** Этап 2 (Сервер для Netcraze Ultra NC-1812 / Entware и VPS) — **ЗАВЕРШЁН**  
**Следующий шаг:** Этап 3 (Встроенный Web UI на Svelte в `webui/` + HTTP/WebSocket API в `server/api/`, порт `2223`)

---

## Прогресс по этапам

| Этап | Название | Статус | Заметки |
| :--- | :--- | :--- | :--- |
| **Этап 0** | Архитектура, протокол, дорожная карта и память | **ГОТОВО** | Созданы `AGENTS.md`, `README.md`, `ARCHITECTURE.md`, `PROTOCOL.md`, `ROADMAP.md`, `.gitignore`, `LICENSE`. |
| **Этап 1** | Ядро протокола (`core/`) | **ГОТОВО** | Реализованы `obfs`, `protocol`, `liveness`, `transport`, `ClientEngine`; 19 тестов + E2E + кросс-сборка (`arm64`, `mipsle`) пройдены. |
| **Этап 2** | Сервер для Netcraze Entware / VPS (`server/` + `scripts/`) | **ГОТОВО** | Реализованы `DualConn`, `config`, `ndms` RCI (`OpkgTun` тег `QUICTT`), `tun` без CGO, `daemon`, CLI и скрипты Entware (`install.sh`, `S99quictt`, netfilter-хук); 4 целевые сборки проверены. |
| **Этап 3** | Встроенный Web UI на Svelte (`webui/`) | В очереди | Порт `2223`, `go:embed`, QR-коды и живые графики. |
| **Этап 4** | Собственное Android-приложение (`android/`) + доработка Автопилота | В очереди | Kotlin + Compose + `gomobile` `.aar`, ручной/авто режим. |
| **Этап 5** | GitHub CI/CD и боевое развёртывание на NC-1812 | В очереди | Автосборка `.apk` и бинарников в GitHub Releases, тесты с `firc`. |

---

## Готовность окружения на ПК (проверено 2026-12-05)

- `Node.js` (v26.14.0) + `npm` — **Установлены** (готово для Web UI на Этапе 3).
- `Git` (2.56.1) — **Установлен** (`user.name=EndlessAstro`, `noreply` email настроен).
- `Go` (1.27.4) — **Установлен** (зависимости `quic-go v0.66.0`, `pion/turn/v5 v5.1.4`, `x/crypto` подключены).
- `Java / Android Studio` — **Не обязательны на ПК**, если сборка `.apk` идёт в облаке через GitHub Actions (Этап 5).

---

## Журнал ключевых решений (Decision Log)

1. **Стек:** Go (`quic-go` + `pion/turn`) для ядра и сервера, Svelte + Vite (`go:embed`) для Web UI, Kotlin + Compose + `gomobile` для Android.
2. **Транспорт:** L3 `TUN` поверх **QUIC RFC 9221 Datagrams** + `Stream 0` (JSON), отказ от старой схемы WG/DTLS и от 32 слепых потоков (переход на 4–8 RTT-оцениваемых потоков с BBR и flow pinning для решения проблем медиа Telegram и YouTube).
3. **Защита от зависаний:** двусторонние шумовые пакеты `0x02`/`0x03` + Doze-защита (`freezeGap > 5s`).
4. **Режимы подключения:** ручной переключатель (`Прямой` / `TURN`) + отключаемый `Автопилот` (детальная логика автоперехода вынесена в доработку на Этап 4).
5. **Интеграция с роутером Netcraze Ultra NC-1812:** порт Web UI `2223`, UDP `56000`, автопоиск свободного `OpkgTunX` через RCI с настраиваемым тегом **`QUICTT`**, `ip tcp adjust-mss pmtu` (с учётом маршрутизации в `firc` -> VLESS с MTU 1400–1500), поддержка домена CrazeDNS в `quictt://`.
6. **Чистая граница провайдеров:** `TurnCredentialsProvider` изолирует ядро/приложение от закрытых API; стандартный `turn://` работает из коробки, внешние GPLv3-провайдеры подключаются отдельно без загрязнения ядра.
