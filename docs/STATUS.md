# Статус проекта QUICTT

**Текущий этап:** Этап 3 (Встроенный Web UI на Svelte в `webui/` + HTTP/WebSocket API в `server/api/`, порт `2223`) — **ЗАВЕРШЁН**  
**Следующий шаг:** Этап 4 (Собственное Android-приложение в `android/` + `gomobile` мост в `core/mobile/` + доработка Автопилота)

---

## Прогресс по этапам

| Этап | Название | Статус | Заметки |
| :--- | :--- | :--- | :--- |
| **Этап 0** | Архитектура, протокол, дорожная карта и память | **ГОТОВО** | Созданы `AGENTS.md`, `README.md`, `ARCHITECTURE.md`, `PROTOCOL.md`, `ROADMAP.md`, `.gitignore`, `LICENSE`. |
| **Этап 1** | Ядро протокола (`core/`) | **ГОТОВО** | Реализованы `obfs`, `protocol`, `liveness`, `transport`, `ClientEngine`; 19 тестов + E2E + кросс-сборка (`arm64`, `mipsle`) пройдены. |
| **Этап 2** | Сервер для Netcraze Entware / VPS (`server/` + `scripts/`) | **ГОТОВО** | Реализованы `DualConn`, `config`, `ndms` RCI (`OpkgTun` тег `QUICTT`), `tun` без CGO, `daemon`, CLI и скрипты Entware (`install.sh`, `S99quictt`, netfilter-хук); 4 целевые сборки проверены. |
| **Этап 3** | Встроенный Web UI на Svelte (`webui/` + `server/api/`) | **ГОТОВО** | Реализованы REST + WebSocket API (`/api/ws`), bcrypt-авторизация, кольцо логов, Svelte + Vite фронтенд (`go:embed`, тёмная/светлая тема, SVG-график, QR-коды), проверка обновлений, `webui.yml` в CI и live smoke-тест. |
| **Этап 4** | Собственное Android-приложение (`android/`) + доработка Автопилота | В очереди | Kotlin + Compose + `gomobile` `.aar`, ручной/авто режим, stateless `0x04` probes. |
| **Этап 5** | GitHub CI/CD и боевое развёртывание | В очереди | Автосборка `.apk` и бинарников в GitHub Releases, полевые проверки на роутере. |

---

## Готовность окружения на ПК (проверено 2026-12-05)

- `Node.js` (v26.14.0) + `npm` — **Установлены** (готово для Web UI на Этапе 3).
- `Git` (2.56.1) — **Установлен** (`user.name=EndlessAstro`, `noreply` email настроен).
- `Go` (1.27.4) — **Установлен** (зависимости `quic-go v0.66.0`, `pion/turn/v5 v5.1.4`, `x/crypto` подключены).
- `Java / Android Studio` — **Не обязательны на ПК**, если сборка `.apk` идёт в облаке через GitHub Actions (Этап 5).

---

## Журнал ключевых решений (Decision Log)

1. **Стек:** Go (`quic-go` + `pion/turn`) для ядра и сервера, Svelte + Vite (`go:embed`) для Web UI, Kotlin + Compose + `gomobile` для Android.
2. **Транспорт:** L3 `TUN` поверх **QUIC RFC 9221 Datagrams** + `Stream 0` (JSON), отказ от схемы WG/DTLS и десятков неконтролируемых потоков в пользу пула 4–8 RTT-рейтингуемых потоков с BBR и 5-tuple flow pinning.
3. **Защита от зависаний:** двусторонние дейтаграммы liveness `0x02`/`0x03` + защита от глубокого сна ОС (`freezeGap > 5s`).
4. **Режимы подключения:** ручной переключатель (`direct` / `turn`) + отключаемый `auto` (детальная логика автоперехода и stateless `0x04` эхо-проб вынесена на Этап 4).
5. **Интеграция с роутерами NDMS / Entware и Linux VPS:** порт Web UI `2223`, UDP `56000`, автопоиск свободного `OpkgTunX` через RCI с настраиваемым тегом **`QUICTT`**, `ip tcp adjust-mss pmtu` и поддержка DDNS-доменов в `quictt://`.
6. **Чистая граница провайдеров:** `TurnCredentialsProvider` изолирует ядро и клиент от закрытых API; стандартный `turn://` (RFC 5766) работает из коробки, внешние GPLv3-провайдеры подключаются отдельно без загрязнения ядра.
7. **CI/CD и стандартизация документации (обновлено после Этапа 2):** развёрнуты 4 независимых GitHub Actions workflow (`Guard`, `Checking & Tests`, `Build Entware & VPS Binaries`, `Security & Vulncheck`), исправлены предупреждения ShellCheck и настроено принудительное хранение LF через `.gitattributes`; публичная документация (`README.md`, `ARCHITECTURE.md`, `PROTOCOL.md`) обобщена и приведена к техническому стилю. По итогам архитектурного обзора `amurcanov/csqtt` (без заимствования кода ввиду лицензии PolyForm Noncommercial) в план Этапа 4 добавлены модульные policy-компоненты для Android (`WifiAutoPausePolicy`, `PhysicalNetworkTracker`, `TunRecoveryPolicy`, `WorkerRecoveryPolicy`) и stateless эхо-пробирование `0x04` прямого пути в `DualConn`.
