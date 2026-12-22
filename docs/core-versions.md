# Ядра в сборке SharX

Сверка от 22 декабря 2026 года для SharX v2.17.0. В таблице приведены версии сборки из репозитория. Закреплённая администратором версия работающей ноды может отличаться.

| Компонент | Версия | Изменения |
| --- | --- | --- |
| Telemt | 3.5.17 | Каталог из 446 записей включает справочник релиза и три дополнительных ключа из загрузчика TOML. В редакторе доступны web.carrier_method (post, put), web.conveyor и web.vhosts.decoy.resolve (never, startup для http_upstream). Учитывается минимальная версия ноды. [Релиз](https://github.com/telemt/telemt/releases/tag/3.5.17) |
| Xray-core | v26.12.22 | В редакторе инбаундов доступны MASQUE и TUN. Поддерживается передача заголовков XHTTP в ссылках по выбору администратора. [Релиз](https://github.com/XTLS/Xray-core/releases/tag/v26.12.22) |
| amneziawg-go | v3.1.20261221 | Панель и нода собирают userspace-ядро из тега. Формат существующих профилей сохраняется. SharX не включает Relay Path. [Изменения ядра](https://github.com/amnezia-vpn/amneziawg-go/compare/v3.1.20261116...v3.1.20261221) |
| awg | v3.1.20260812 | Отдельный тег инструментов для чтения и применения .conf. Профили поддерживают PersistentKeepalive с интервалом или диапазоном, параметры AWG 3.1 RandomTrailers и DisableCookies. [Релиз инструментов](https://github.com/amnezia-vpn/amneziawg-tools/releases/tag/v3.1.20260812) |

## Telemt

Между 3.5.7 и 3.5.17 добавлены base_path, HTTP-метод и conveyor для WEB, разрешение DNS для decoy, wildcard/multiple hosts, лимиты WEB и jitter повторных запросов. SharX хранит параметры подключения и генерирует конфигурацию для соответствующей версии ноды. В 3.5.17 локальный Control API ядра также предоставляет capabilities, schema, проверку изменений без записи, desired/effective state, управление DNS overrides, access policy и настройками наблюдаемости. Эти HTTP-ресурсы доступны на control-порту Telemt. [Описание API 3.5.17](https://github.com/telemt/telemt/blob/3.5.17/docs/Architecture/API/API.md)

Для включённых инбаундов панель проверяет сгенерированный TOML до сохранения. Локальный Telemt от 3.4.10 проверяет конфигурацию через healthcheck с отключённым API и тестовым пользователем. Если бинарник отсутствует или версия не подходит, остаются проверки панели. Проверка не охватывает DNS, привязку портов и индивидуальные настройки нод.

## Совместимость с Xray v26.11.9

Панель преобразует старые vnext и servers с одним сервером и максимум одним пользователем при генерации конфигурации. Для VMess и VLESS учитываются mux и settings.multiplex, для Freedom — finalRules и firewall. Записи с несколькими серверами или пользователями нужно разделить. Проверьте шифрование для публичных VLESS и защиту транспорта Trojan до обновления. [Изменения ядра](https://github.com/XTLS/Xray-core/compare/v26.11.9...v26.12.22)

## Примечания

- Telemt main dac7aeee расширяет серверную конфигурацию параметром client_mss_prefix и меняет повторные попытки получения TLS-профиля. [Сравнение с релизом](https://github.com/telemt/telemt/compare/3.5.17...dac7aeeeda55)
- При сборке из Git через `make` версия берётся из тега. Проверьте её командой `/app/bin/amneziawg-go --version`. Если в постоянном томе ноды уже есть исполняемый файл, запуск нового образа сохраняет его. [Сборка ядра](https://github.com/amnezia-vpn/amneziawg-go/blob/v3.1.20261221/Makefile)
