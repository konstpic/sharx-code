# Ядра в сборке SharX

Сверка от 4 декабря 2026 года выполнена для панели и ноды на базе SharX d5acb197. В таблице приведены версии сборки из репозитория. Закреплённая администратором версия работающей ноды может отличаться.

| Компонент | Версия | Изменения |
| --- | --- | --- |
| Telemt | 3.5.17 | Каталог из 446 записей включает справочник релиза и три дополнительных ключа из загрузчика TOML. В редакторе доступны web.carrier_method (post, put), web.conveyor и web.vhosts.decoy.resolve (never, startup для http_upstream). Учитывается минимальная версия ноды. [Релиз](https://github.com/telemt/telemt/releases/tag/3.5.17) |
| Xray-core | v26.11.9 | Поддержка XDRIVE для входящих и исходящих VLESS, расширения MASQUE, finalmask, DNS, TLS, XHTTP и TUN. Подробности и совместимость подписок приведены в [описании интеграции Xray](xray-26.10-support.md). [Релиз](https://github.com/XTLS/Xray-core/releases/tag/v26.11.9) |
| amneziawg-go | v3.1.20261116 | Последний тег userspace-ядра. В этой версии исправлены смена I1–I5 во время handshake, смена S4, обработка таймеров и диапазона Jmin/Jmax. [Изменения ядра](https://github.com/amnezia-vpn/amneziawg-go/compare/v3.1.20260828...v3.1.20261116) |
| awg | v3.1.20260812 | Отдельный тег инструментов для чтения и применения .conf. Профили поддерживают PersistentKeepalive с интервалом или диапазоном, параметры AWG 3.1 RandomTrailers и DisableCookies. [Релиз инструментов](https://github.com/amnezia-vpn/amneziawg-tools/releases/tag/v3.1.20260812) |

## Telemt

Между 3.5.7 и 3.5.17 добавлены base_path, HTTP-метод и conveyor для WEB, разрешение DNS для decoy, wildcard/multiple hosts, лимиты WEB и jitter повторных запросов. SharX хранит параметры подключения и генерирует конфигурацию для соответствующей версии ноды. В 3.5.17 локальный Control API ядра также предоставляет capabilities, schema, проверку изменений без записи, desired/effective state, управление DNS overrides, access policy и настройками наблюдаемости. Эти HTTP-ресурсы доступны на control-порту Telemt. [Описание API 3.5.17](https://github.com/telemt/telemt/blob/3.5.17/docs/Architecture/API/API.md)

## Изменения после релизных тегов

- Xray main 919d0ae8 меняет формат исходящих подключений. Старые вложенные vnext/servers удалены, mux перенесён в settings.multiplex, Freedom finalRules переименован в firewall. Также изменился XMC и появился UDP DNS через udp+local://. Переход на этот формат требует отдельной миграции сохранённых шаблонов и генераторов подписки. [Сравнение с релизом](https://github.com/XTLS/Xray-core/compare/v26.11.9...919d0ae8eb54)
- Telemt main dac7aeee расширяет серверную конфигурацию параметром client_mss_prefix и меняет повторные попытки получения TLS-профиля. [Сравнение с релизом](https://github.com/telemt/telemt/compare/3.5.17...dac7aeeeda55)
- HEAD amneziawg-go и amneziawg-tools при сверке совпадали с выбранными тегами. Бинарник amneziawg-go при запуске с --version выводит встроенное значение WireGuard 0.0.20250522. Точный исходный код определяет тег сборки. [Значение в исходниках](https://github.com/amnezia-vpn/amneziawg-go/blob/v3.1.20261116/version.go)
