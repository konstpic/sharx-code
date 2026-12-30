# 20. Примеры Xray для подписки

[← Первая подписка](./19-proverka.md) · [Оглавление](./README.md) · [Интерфейсы и прокси →](./21-interfejsy.md)

## Как выбрать подключение

| Что нужно пользователю | Что выбрать в SharX | Что передать |
|---|---|---|
| Подключить телефон напрямую к ноде с TCP | VLESS, TCP, REALITY | Профиль VLESS с открытым ключом и Short ID |
| Использовать свой HTTPS-домен за обратным прокси | VLESS, XHTTP, TLS | Xray JSON или ссылку с сохранёнными параметрами XHTTP |
| Сохранить работающий клиент VMess | VMess, WebSocket, TLS | Профиль с прежним UUID при переносе той же учётной записи |
| Подключить приложение с поддержкой Trojan | Trojan, TCP, TLS | Имя сервера и персональный пароль в профиле |
| Использовать приложение Shadowsocks | Shadowsocks | Совместимый метод и ключи в ссылке `ss://` |
| Сравнить TCP с подключением по UDP | Hysteria 2 | Профиль Hysteria 2 с TLS |
| Нужны SOCKS5, HTTP, проброс порта, TUN, MASQUE или WireGuard | [Интерфейсы и прокси Xray](./21-interfejsy.md) | Формат зависит от задачи |
| Подключить устройство через AmneziaWG | [AmneziaWG](./22-amneziawg.md) | Персональный файл `.conf` |
| Проксировать только Telegram | [Telemt](./23-telemt.md) | Ссылка Telegram |

## Как читать пары примеров

1. В **Подключениях** добавьте подключение, выберите сценарий или задайте протокол вручную. Перенесите в форму значения из серверного блока. Для теста возьмите отдельный свободный порт. Примеры независимы, несколько из них используют 443.
2. Создайте тестового клиента. Привяжите подключение к нужной ноде, проверьте публичный адрес хоста, включите хост в пакет и назначьте пакет клиенту. Порядок проверки описан в [первой подписке](./19-proverka.md).
3. Обновите подписку на устройстве. Сравните результат с клиентским блоком. Самостоятельно собирать второй профиль в панели для этого не нужно.
4. Сделайте запрос с устройства и проверьте изменение счётчиков именно на тестовом подключении. Если профиль отсутствует, сначала проверьте доступ к хосту и формат подписки.

Блоки ниже — отдельные объекты `inbounds[]` сервера и `outbounds[]` клиента для Xray 26.12.22. В поле `settings` вставляют только одноимённый вложенный объект. Замена всего шаблона этими фрагментами удалит другие настройки. В управляемом подключении пользователей создаёт SharX. В разных версиях можно встретить `clients` вместо `users`. Используйте один массив. Здесь для исходящих подключений адрес и учётные данные лежат прямо в `settings`. В старых клиентах встречаются вложенные `vnext` и `servers`. Проверяйте версию ядра **на обоих концах**.

| Поле | Что оно меняет |
|---|---|
| `tag` | Локальное имя для маршрутизации и журналов. На разных устройствах имена могут отличаться |
| `protocol` | Способ обмена между клиентом и сервером |
| `listen`, `port` | Локальный адрес и порт процесса. Без `listen` сетевой вход может слушать все интерфейсы. Ограничьте доступ файрволом |
| `address`, `port` на клиенте | Публичная точка входа. За NAT или прокси внешний порт может отличаться от внутреннего |
| `settings`, `email` | Параметры протокола и метка пользователя для учёта. В MASQUE метка также служит логином |
| `streamSettings.network`, `security` | Транспорт и защита канала. `raw` соответствует обычному TCP в форме |
| `tlsSettings.certificates` | Пути к цепочке сертификатов и закрытому ключу **на ноде**. В контейнере проверьте точки монтирования и чтение файлов процессом Xray |
| `serverName`, `alpn` | Имя для TLS и согласуемый прикладной протокол. Для обычного TLS имя должно входить в сертификат |

Замените домены `example.org`, адреса и пути. Каждое `<UUID>` сгенерируйте в панели, каждое `<PASSWORD>` замените случайным паролем. Внутри пары значения совпадают, разным людям выдавайте разные данные. Ссылки подписок, приватные ключи и пароли не публикуйте.

## VLESS с REALITY и Vision

Для прямого входа выберите **VLESS → TCP → REALITY**. Сгенерируйте в панели пару ключей и Short ID. В примере `origin.example.org` обозначает доступный с ноды TLS-сервер с поддержкой TLS 1.3, который вы контролируете. Проверьте ответ с нужным SNI и исключите петлю обратно на этот же inbound.


**На сервере**

```json
{
  "tag": "vision-in",
  "protocol": "vless",
  "port": 443,
  "settings": {
    "users": [
      {
        "id": "<UUID>",
        "email": "phone@example.org",
        "flow": "xtls-rprx-vision"
      }
    ],
    "decryption": "none"
  },
  "streamSettings": {
    "network": "raw",
    "security": "reality",
    "realitySettings": {
      "target": "origin.example.org:443",
      "serverNames": ["origin.example.org"],
      "privateKey": "<REALITY_PRIVATE>",
      "shortIds": ["12ab34cd56ef7890"]
    }
  }
}
```

**На клиенте**

```json
{
  "tag": "vision-out",
  "protocol": "vless",
  "settings": {
    "address": "vpn.example.org",
    "port": 443,
    "id": "<UUID>",
    "encryption": "none",
    "flow": "xtls-rprx-vision"
  },
  "streamSettings": {
    "network": "raw",
    "security": "reality",
    "realitySettings": {
      "serverName": "origin.example.org",
      "fingerprint": "chrome",
      "password": "<REALITY_PUBLIC>",
      "shortId": "12ab34cd56ef7890"
    }
  }
}
```

| Параметр | Как заполнить |
|---|---|
| `id` | UUID конкретного клиента |
| `flow` | Для этой пары — `xtls-rprx-vision` с обеих сторон. В примере XHTTP ниже поле пропущено |
| `decryption` и `encryption` | `none` отключает дополнительное шифрование VLESS. Канал этой пары защищает REALITY |
| `target`, ранее `dest` | Куда нода устанавливает соединение для REALITY. Клиент подключается к `address` ноды |
| `serverNames` и `serverName` | Список допустимых имён на сервере и одно из них на клиенте |
| `privateKey` и `password` | Приватный ключ остаётся на ноде. Клиент получает парное **публичное** значение, в ряде приложений поле называется Public Key или `pbk` |
| `shortIds` и `shortId` | Список на сервере и один ID из него у клиента. Используйте чётное количество шестнадцатеричных цифр до 16 включительно |
| `fingerprint` | Профиль TLS клиента. Выберите поддерживаемый приложением вариант |

**После смены ключей перестали работать все устройства.** Проверьте публичное значение и Short ID в заново загруженном профиле. Сверьте время на устройстве и ноде. При переносе только одного клиента достаточно сменить его UUID, ротация ключей всей ноды для этого не нужна.

## VLESS с XHTTP и TLS

Здесь TLS завершается в Xray. Пример подходит для начала проверки до подключения промежуточного HTTP-сервера.


**На сервере**

```json
{
  "tag": "xhttp-in",
  "protocol": "vless",
  "port": 443,
  "settings": {
    "users": [{"id": "<UUID>", "email": "phone@example.org"}],
    "decryption": "none"
  },
  "streamSettings": {
    "network": "xhttp",
    "security": "tls",
    "tlsSettings": {
      "certificates": [
        {
          "certificateFile": "/etc/sharx/fullchain.pem",
          "keyFile": "/etc/sharx/privkey.pem"
        }
      ]
    },
    "xhttpSettings": {"path": "/transport/", "mode": "auto"}
  }
}
```

**На клиенте**

```json
{
  "tag": "xhttp-out",
  "protocol": "vless",
  "settings": {
    "address": "vpn.example.org",
    "port": 443,
    "id": "<UUID>",
    "encryption": "none"
  },
  "streamSettings": {
    "network": "xhttp",
    "security": "tls",
    "tlsSettings": {"serverName": "vpn.example.org"},
    "xhttpSettings": {"path": "/transport/", "mode": "auto"}
  }
}
```

`path` — общий путь для запросов, `mode` — способ передачи данных XHTTP. Оставьте `auto` для первого теста. `host` в `xhttpSettings` задаёт HTTP-имя виртуального хоста, `serverName` относится к TLS. Если клиенту нужны дополнительные заголовки, укажите, например, `"headers": {"X-Client-Profile": "mobile"}` в клиентском `xhttpSettings`. См. [передачу заголовков в ссылке](./04-podklyucheniya.md#заголовки-xhttp-в-клиентской-ссылке).

**Хочу разместить за обратным прокси.** Сохраните на клиенте внешний домен, TLS и порт 443. Если HTTPS завершает прокси на той же машине, на внутреннем входе Xray можно указать `listen: 127.0.0.1`, отдельный порт, `security: none` и убрать `tlsSettings`. Это подходит для закрытого локального участка. Между разными контейнерами `127.0.0.1` обычно ведёт в сам контейнер. Используйте защищённую внутреннюю сеть. Передавайте весь префикс пути с суффиксами, строку запроса и нужные методы, отключите кэширование и буферизацию потока на этом маршруте.

**TLS успешен, трафика нет.** Сравните один и тот же профиль при прямом доступе и через прокси. Если запрос не доходит до Xray, проверьте правила путей и журналы прокси. При 404 сверьте префикс, при 502 — порт и схему внутреннего соединения. Если после импорта пропали настройки, сравните JSON с тем, что сохранило приложение. Не переносите Vision из предыдущего примера.

## VMess через WebSocket и TLS

При переносе действующего клиента сначала повторите транспорт, затем меняйте домен. В примере WebSocket принимает сам Xray.


**На сервере**

```json
{
  "tag": "vmess-in",
  "protocol": "vmess",
  "port": 8443,
  "settings": {"users": [{"id": "<UUID>", "email": "phone@example.org"}]},
  "streamSettings": {
    "network": "ws",
    "security": "tls",
    "tlsSettings": {
      "certificates": [
        {
          "certificateFile": "/etc/sharx/fullchain.pem",
          "keyFile": "/etc/sharx/privkey.pem"
        }
      ],
      "alpn": ["http/1.1"]
    },
    "wsSettings": {"path": "/socket"}
  }
}
```

**На клиенте**

```json
{
  "tag": "vmess-out",
  "protocol": "vmess",
  "settings": {
    "address": "vpn.example.org",
    "port": 8443,
    "id": "<UUID>",
    "security": "auto"
  },
  "streamSettings": {
    "network": "ws",
    "security": "tls",
    "tlsSettings": {"serverName": "vpn.example.org", "alpn": ["http/1.1"]},
    "wsSettings": {"path": "/socket"}
  }
}
```

`id` идентифицирует клиента. Внутреннее `settings.security` на клиенте выбирает шифр VMess. Внешнее `streamSettings.security` отвечает за TLS. `wsSettings.path` должен совпасть с маршрутом WebSocket. При работе через прокси проверьте поддержку Upgrade и ответ 101 на корректный запрос WebSocket. Если переход на WebSocket прошёл, но авторизация не проходит, проверьте UUID и часы.

## Trojan через TCP и TLS

Подходит, если в приложении уже есть импорт Trojan. Здесь нужен обычный сертификат на домен.


**На сервере**

```json
{
  "tag": "trojan-in",
  "protocol": "trojan",
  "port": 443,
  "settings": {"users": [{"email": "phone@example.org", "password": "<PASSWORD>"}]},
  "streamSettings": {
    "network": "raw",
    "security": "tls",
    "tlsSettings": {
      "certificates": [
        {
          "certificateFile": "/etc/sharx/fullchain.pem",
          "keyFile": "/etc/sharx/privkey.pem"
        }
      ]
    }
  }
}
```

**На клиенте**

```json
{
  "tag": "trojan-out",
  "protocol": "trojan",
  "settings": {"address": "vpn.example.org", "port": 443, "password": "<PASSWORD>"},
  "streamSettings": {
    "network": "raw",
    "security": "tls",
    "tlsSettings": {"serverName": "vpn.example.org"}
  }
}
```

`password` — пароль конкретного пользователя Trojan. При ошибке сертификата проверяйте имя и цепочку до проверки пароля. Если ошибка только на одном телефоне, сравните его профиль с новой выдачей. Не отключайте проверку TLS для всех клиентов.

## Shadowsocks

Для первого теста выберите один и тот же метод на обеих сторонах. Это изолированный пример для одного пользователя.


**На сервере**

```json
{
  "tag": "shadowsocks-in",
  "protocol": "shadowsocks",
  "port": 8388,
  "settings": {"method": "aes-256-gcm", "password": "<PASSWORD>", "network": "tcp,udp"}
}
```

**На клиенте**

```json
{
  "tag": "shadowsocks-out",
  "protocol": "shadowsocks",
  "settings": {
    "address": "vpn.example.org",
    "port": 8388,
    "method": "aes-256-gcm",
    "password": "<PASSWORD>"
  }
}
```

`method` выбирает шифр, `password` задаёт общий для этой пары секрет, `network` в настройках сервера разрешает TCP и UDP. Если браузер работает, а запросы по UDP нет, проверьте поддержку UDP в приложении и доступность порта по UDP.

Для **Shadowsocks 2022** выберите совместимый метод до создания клиентов. Для `2022-blake3-aes-128-gcm` нужен ключ из 16 случайных байт, для `2022-blake3-aes-256-gcm` — из 32. В конфиге они представлены в Base64. В многопользовательской схеме отличаются ключ сервера и ключ клиента. Используйте генератор SharX и готовую ссылку, особенно при смене метода. Обычный текстовый пароль из старого профиля не подходит.

## Hysteria 2 через UDP

Для сравнения с TCP создайте второе подключение и оставьте пользователю оба варианта. Сначала проверьте один UDP-порт.


**На сервере**

```json
{
  "tag": "hysteria-in",
  "protocol": "hysteria",
  "port": 8443,
  "settings": {
    "version": 2,
    "users": [{"email": "phone@example.org", "auth": "<PASSWORD>"}]
  },
  "streamSettings": {
    "network": "hysteria",
    "security": "tls",
    "tlsSettings": {
      "certificates": [
        {
          "certificateFile": "/etc/sharx/fullchain.pem",
          "keyFile": "/etc/sharx/privkey.pem"
        }
      ],
      "alpn": ["h3"]
    },
    "hysteriaSettings": {"version": 2}
  }
}
```

**На клиенте**

```json
{
  "tag": "hysteria-out",
  "protocol": "hysteria",
  "settings": {"address": "vpn.example.org", "port": 8443, "version": 2},
  "streamSettings": {
    "network": "hysteria",
    "security": "tls",
    "tlsSettings": {"serverName": "vpn.example.org", "alpn": ["h3"]},
    "hysteriaSettings": {"version": 2, "auth": "<PASSWORD>"}
  }
}
```

В форме SharX выберите **Hysteria 2**. В Xray имя протокола — `hysteria`, номер версии — `2`. Значение `auth` из серверного пользователя попадает на клиент в `hysteriaSettings`. `h3` согласует HTTP/3 поверх QUIC. Не выбирайте устаревший отдельный транспорт `quic` в качестве замены.

**По Wi-Fi работает, в мобильной сети нет.** Сравните с TCP на том же устройстве. Проверьте именно UDP в сетевых правилах и пробросе NAT, затем SNI, сертификат и `auth`. При смене портов проверьте весь публикуемый диапазон. Если используется дополнительная обработка пакетов, сверьте `streamSettings.finalmask` на обеих сторонах и возможности приложения.

## Где сверить детали

[Входящие протоколы Project X](https://xtls.github.io/ru/config/inbounds/) · [Транспорты](https://xtls.github.io/ru/config/transport.html) · [XHTTP](https://xtls.github.io/ru/config/transports/xhttp.html) · [Примеры XTLS](https://github.com/XTLS/Xray-examples)

Из практики пользователей — [ошибка при переносе Vision в XHTTP](https://github.com/XTLS/Xray-core/issues/5576) и [разбор XHTTP за Nginx](https://github.com/XTLS/Xray-core/discussions/5822). В обсуждениях встречаются конфигурации старых версий.
