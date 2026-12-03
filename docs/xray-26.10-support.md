# Поддержка Xray-core 26.11.9 в SharX

## Версия ядра

Панель и нода собирают Xray из исходников v26.11.9 (коммит 676eaf6) с зависимостями из go.mod SharX. Версии, выбранные администратором, хранятся в xrayPinnedVersion и Node.XrayPinnedVersion. [Релиз Xray](https://github.com/XTLS/Xray-core/releases/tag/v26.11.9)

## XDRIVE

В форме подключения выберите VLESS → XDRIVE и создайте ключи VLESS Encryption. Укажите хранилище, каталог и данные доступа. Для S3 доступны endpoint, bucket, region, pathStyle и временный session token. Для template операции put, get, list и delete поддерживают двухэтапные запросы через hrefPath и hrefMethod. Для local клиенту и серверу нужен доступ к одному каталогу. Параметры xmux управляют соединениями к хранилищу. Клиенту дополнительно нужен VLESS mux. SharX включает его в JSON-профиле подписки.

В обычной подписке SharX передаёт xdriveSettings в поле extra ссылки vless://. Prizrak-Core понимает этот формат. Если клиент запрашивает Clash YAML по User-Agent, параметр ?format=base64 выбирает список ссылок. Ссылка и JSON-профиль содержат данные доступа к выбранному хранилищу. [Формат Prizrak-Core](https://core.prizrak.app/ru/config/proxies/xdrive/) · [Обсуждение поддержки в v2rayN](https://github.com/2dust/v2rayN/pull/10546)

## Остальные изменения с 26.9.9

Проверены поля конфигурации infra/conf в обоих тегах. К новым полям относятся MASQUE и WARP, xmux для MASQUE, DNS servers[].id, скрипты DNS, routing и UDP noise, XDNS domains/resolvers, включая worker, tlsConfig, quicConfig и extraPoll, фильтр исходного IP для TCP и UDP, TLS useSystemCA, XHTTP h2Params, TUN autoSystemDnsToGateway и autoSystemWfpBlockLeak, настройка задержки и уровня журнала Freedom finalRules. Некоторые настройки доступны через JSON в редакторе конфигурации. [Изменения между релизами](https://github.com/XTLS/Xray-core/compare/v26.9.9...v26.11.9)

Версия работающего ядра панели доступна как `status.xray.version`; на фронтенде её отдаёт хук `useXrayCoreVersion`.
Минимальные версии функций описаны в `panel/lib/xrayVersionFeatures.ts` (чистые функции, тесты рядом). Если версия
неизвестна, ничего не блокируется. Ноды могут работать на другой версии: подсказки относятся к ядру самой панели.

## Что поддерживается

| Функция | Мин. версия | Где в панели |
|---|---|---|
| MASQUE outbound (CONNECT-IP, RFC 9484, HTTP/2 Extended CONNECT) | 26.9.30 | Xray → Outbounds: протокол `masque`, форма (адрес, порт, `remoteDNS`, `masqueSettings`, WARP, TLS) |
| MASQUE inbound | 26.9.30 | Только JSON шаблона ядра (схема, подсказки, сниппет `inbound:masque`, проверка) |
| WARP-профиль MASQUE, `warp.publicKey` обязателен | 26.10.10 | Форма outbound и проверка; на 26.9.30 ключ не требуется |
| Транспорт XDRIVE | 26.9.30 | Редакторы входящих и исходящих VLESS, JSON и ссылки для совместимых клиентов |
| Noise finalmask `type: "exp"` | 26.9.30 | JSON-схема, сниппет, проверка версии |
| XDNS finalmask: `domains[].names`, `resolvers[].addrs` | 26.10.10 | JSON-схема, сниппет, проверка (старые имена при ядре ≥ 26.10.10 — ошибка) |
| Lua `script` для `dns` и `routing` | 26.10.10 | JSON-схема (разделы `dns`, `routing`, полный шаблон), сниппет, предупреждение о версии; формы DNS и маршрутизации ключ сохраняют |
| WireGuard outbound: удалены `remoteDNS: ["local"]` и `domainStrategy` | 26.9.30 | Проверка конфигурации: ошибка и предупреждение при ядре ≥ 26.9.30 |

Проверки выполняются на вкладке настроек Xray (`lintXrayConfig`) и показываются рядом с разделом: обязательные поля
MASQUE (`address`, `port`, пользователи `email`/`pass`, префиксы `address`, `mtu` 1280–65535, запрещённые заголовки
`Host`/`Capsule-Protocol`, несовместимость с `mux`, `warp` + `user`/`pass`), транспорт `masque` только у протокола
`masque`, три секрета для Google Drive, обязательные операции и `namesRegex` с одной группой для `template`.

### Формат полей (проверен по исходникам)

- outbound `masque`: `settings` = `{address, port, remoteDNS[]}`; `streamSettings.network = "masque"`,
  `masqueSettings` = `{host, path, user, pass, headers, warp: {privateKey, publicKey, address[]}}`. Путь по умолчанию
  `/.well-known/masque/ip/*/*/`; для `warp` пустые `host`/`path` заменяются адресом Cloudflare.
- inbound `masque`: `settings` = `{users|clients: [{email, pass, level}], address: [префикс], mtu}`; не более одного
  префикса IPv4 и одного IPv6.
- `xdriveSettings`: `remoteFolder`, `service` (`Google Drive` — `secrets` = ClientID, ClientSecret, RefreshToken;
  `template` — объект `template`; `local`), `segmentBytes`, `flushIntervalMs`, `pollIntervalMs`, `maxPollIntervalMs`,
  `sessionTtlSeconds`, `concurrency`, `eagerWindowMs`, `holeTimeoutMs`.
- XDNS в 26.9.30 использовал `domains[].name` и `resolvers[].type`/`settings.addr`, до этого — строки; с 26.10.10 —
  `names` и `addrs`.

## Что намеренно не поддерживается

- **Inbound MASQUE** задаётся в JSON шаблона ядра через settings.users с полями email и pass. Панель проверяет шаблон и предлагает сниппет inbound:masque.
- **Редактор Lua.** Панель только проверяет и подсказывает поле `script`; файл скрипта нужно положить рядом с ядром
  вручную, панель его не загружает и не проверяет.
- **TUN-инбаунд** (`autoSystemDnsToGateway`, `autoSystemWfpBlockLeak`): клиентская функция устройства, на серверной
  панели не используется. Обратите внимание: `autoSystemDNS` был переименован в `autoSystemDnsToGateway` в 26.10.10.
- **TLS-изменения** (встроенные RootCAs по умолчанию, ECH `verifyPeerCertByName: "fromMitm"`), FakeDNS (пул IPv6
  `2001:2::/48` по умолчанию), `xray api adu` для Hysteria, рефакторинг SS2022, заголовки HTTPUpgrade — работают в
  ядре без изменений конфигурации, UI не нужен.
- **Автоматическая миграция** конфигураций WireGuard и XDNS: панель только предупреждает, поля не переписываются.

## Ограничения

- Проверка версии использует ядро панели; ноды с другим ядром в предупреждениях не учитываются.
- Для WARP на 26.10.10 нужны оба ключа (`privateKey`, `publicKey`); профиль старого формата без `publicKey` не
  запустится после обновления ядра.
- Если ядро ниже 26.9.30, outbound `masque` и сеть `xdrive` не загрузятся: Xray ответит `unknown transport protocol`
  или `unknown protocol`.
