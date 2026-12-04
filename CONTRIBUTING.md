# Руководство контрибьютора (Contributing Guide)

Спасибо за интерес к развитию **QUICTT**! Проект открыт под лицензией **GNU GPLv3**.

---

## Быстрый старт для разработчика

1. **Требования:** Go `1.24+`, Git, опционально Node.js `20+` (для Web UI).
2. **Клонирование и проверка тестов:**
   ```sh
   git clone https://github.com/EndlessAstro/QUICTT.git
   cd QUICTT
   go vet ./...
   go test -v -count=1 ./...
   ```
3. **Кросс-сборка серверных бинарников:**
   - Windows (PowerShell): `./scripts/build-server.ps1`
   - Linux / macOS: `./scripts/build-server.sh`

---

## Архитектурные правила и границы

1. **Никаких персональных данных:** в коде, тестах, примерах и коммитах запрещено оставлять реальные IP-адреса, домены CrazeDNS, MAC-адреса, пароли или серийные номера устройств. Для примеров используйте только `203.0.113.10` (RFC 5737) и `myrouter.netcraze.pro`.
2. **Чистая граница `TurnCredentialsProvider`:** ядро `core/` и сервер `server/` не должны содержать скрейперов закрытых API, подделки `client_id` сторонних сервисов или обходов капч. Все сторонние провайдеры TURN подключаются исключительно через интерфейс `transport.TurnCredentialsProvider`.
3. **Совместимость с роутерами Entware:** код под Linux TUN не должен требовать CGO (`CGO_ENABLED=0`), чтобы стабильно собираться под `arm64`, `armv7` и `mipsel-softfloat`.
4. **Стиль коммитов:** используйте формат Conventional Commits (`feat(core): ...`, `fix(server): ...`, `docs: ...`).
5. **Обязательная проверка:** перед Pull Request убедитесь, что `go vet ./...` и `go test -race ./...` проходят без ошибок.
