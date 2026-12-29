import type { PublishedVersion } from "./yearReleases";
export type Milestone = {
  version: PublishedVersion | "v2.18.0";
  ru: string;
  en: string;
};
// Highlights are drawn from the same three chapters as the expanded timeline.
export const milestones: Milestone[][] = [
  [
    {
      version: "v1.0.0",
      ru: "Объединили несколько нод в панели со светлой и тёмной темами",
      en: "One panel managed multiple nodes in light and dark modes",
    },
    {
      version: "v1.0.1",
      ru: "В карточке клиента появился поиск инбаундов по порту и протоколу",
      en: "Client profiles gained inbound search by port and protocol",
    },
    {
      version: "v1.1.0",
      ru: "Перешли на Next.js, добавили шесть тем и превью подписок",
      en: "Moved to Next.js with six themes and subscription previews",
    },
    {
      version: "v1.2.1",
      ru: "Показали скорость каждого клиента и добавили блокировку сессий по IP",
      en: "Individual client speeds and session blocking by IP",
    },
    {
      version: "v1.2.6",
      ru: "Панель стала сохранять тему, язык и настройки виджетов в базе",
      en: "The database now stored themes, language and widget preferences",
    },
    {
      version: "v1.2.8",
      ru: "Страница подписки научилась определять устройство и показывать шаги установки",
      en: "The subscription page detected the platform and showed setup steps",
    },
    {
      version: "v1.3.0",
      ru: "Дали выбирать порядок адресов нод и хостов в подписке",
      en: "Added custom ordering of node and host addresses in subscriptions",
    },
    {
      version: "v1.3.2",
      ru: "Подключили Telemt для управления прокси Telegram на нодах",
      en: "Telemt brought Telegram proxy management to worker nodes",
    },
    {
      version: "v1.3.5",
      ru: "Добавили обновление подключённых нод с Watchtower из панели",
      en: "Enabled updates for Watchtower nodes from the panel",
    },
    {
      version: "v1.3.9",
      ru: "Ввели лимит одновременных IP для каждого клиента",
      en: "Added per-client limits on concurrent IP addresses",
    },
    {
      version: "v1.4.7",
      ru: "Дали выбирать версию Telemt прямо в панели",
      en: "Enabled Telemt version selection in the panel",
    },
    {
      version: "v1.5.0",
      ru: "В теме Star Wars зажглись звёзды и лазеры",
      en: "Stars and lasers lit up the Star Wars theme",
    },
    {
      version: "v1.6.2",
      ru: "Добавили ядро AmneziaWG и светлую тему Vision",
      en: "We added AmneziaWG and the light Vision theme",
    },
    {
      version: "v1.6.8",
      ru: "Панель и ноды стали обновляться одним кликом через Watchtower",
      en: "Watchtower updated the panel and nodes with one click",
    },
    {
      version: "v1.7.10",
      ru: "Добавили параметры AmneziaWG 3.1 и Telemt 3.5.7",
      en: "Added settings for AmneziaWG 3.1 and Telemt 3.5.7",
    },
    {
      version: "v1.7.13",
      ru: "Ноды смогли перезапускаться без связи с панелью",
      en: "Nodes could restart independently of the panel",
    },
    {
      version: "v1.7.14",
      ru: "К темам панели присоединились Hello Kitty и Barbie",
      en: "Hello Kitty and Barbie joined the panel themes",
    },
    {
      version: "v1.7.22",
      ru: "Мастер подключения научился устанавливать ноды по SSH",
      en: "The setup wizard could install nodes over SSH",
    },
    {
      version: "v1.7.25",
      ru: "Переработали визуальный редактор Xray и добавили симулятор маршрутов",
      en: "We redesigned the visual Xray editor and added a routing simulator",
    },
    {
      version: "v1.7.26",
      ru: "Перенесли обновление на сервер, чтобы можно было закрыть вкладку",
      en: "Moved updates to the server so users could close their tab",
    },
    {
      version: "v1.7.34",
      ru: "Для входа в панель добавили одноразовые коды из Telegram",
      en: "Sign-in gained one-time codes delivered through Telegram",
    },
    {
      version: "v1.7.35",
      ru: "Добавили управление активными сеансами и обновили общие настройки",
      en: "Added active session management and redesigned general settings",
    },
    {
      version: "v1.8.0",
      ru: "Открыли галерею шаблонов Xray для обмена настройками",
      en: "The new Xray template gallery let people share configurations",
    },
    {
      version: "v1.9.0",
      ru: "Собрали превью десяти тем панели в галерее",
      en: "Added a gallery previewing ten panel themes",
    },
    {
      version: "v1.10.0",
      ru: "Добавили три вида меню — боковое, карусель и док",
      en: "Added sidebar, carousel and dock navigation",
    },
    {
      version: "v1.10.1",
      ru: "Разрешили менять порядок инбаундов и нод перетаскиванием",
      en: "Drag and drop to reorder inbounds and nodes",
    },
  ],
  [
    {
      version: "v2.0.0",
      ru: "Собрали хосты в бандлы и добавили балансировку HAProxy и NGINX",
      en: "Grouped hosts into bundles and added HAProxy and NGINX balancing",
    },
    {
      version: "v2.1.0",
      ru: "Визуальный конструктор подписки получил 21 шаблон и 12 палитр",
      en: "The visual subscription builder gained 21 templates and 12 palettes",
    },
    {
      version: "v2.2.0",
      ru: "Балансировщик сам меняет веса нод по загрузке канала или задержке",
      en: "Load balancers automatically adjust node weights by link usage or latency",
    },
    {
      version: "v2.3.0",
      ru: "За логотипом SharX спрятали юбилейную мини-игру Netrunner: Deep Dive",
      en: "We hid the anniversary game Netrunner: Deep Dive behind the SharX logo",
    },
    {
      version: "v2.4.0",
      ru: "Теперь доступны 428 параметров Telemt и мониторинг доступности дата-центров Telegram",
      en: "The panel now offers 428 Telemt settings and Telegram data center monitoring",
    },
    {
      version: "v2.4.1",
      ru: "Анимированные схемы в справке заговорили по-русски",
      en: "Animated help diagrams gained Russian voiceovers",
    },
    {
      version: "v2.5.0",
      ru: "Добавили журналы нод и балансировщиков, исправили потерю UDP-сессий в nginx",
      en: "Added node and load balancer logs and fixed dropped UDP sessions in nginx",
    },
    {
      version: "v2.6.0",
      ru: "Роли и права на действия, персональная двухфакторная защита и журнал аудита",
      en: "Roles, action permissions, individual two-factor authentication and an audit log",
    },
    {
      version: "v2.7.0",
      ru: "Появились организации, единый вход, ключи доступа и авторизация по почте",
      en: "Organizations, OIDC and OAuth sign-in, passkeys and email login arrived",
    },
    {
      version: "v2.7.1",
      ru: "Хосты и пакеты можно перетаскивать, а историю трафика смотреть в карточках нод и клиентов",
      en: "Drag to reorder hosts and bundles. Node and client cards show traffic history",
    },
    {
      version: "v2.8.0",
      ru: "Добавили конструктор дашбордов с метриками нод и балансировщиков",
      en: "Added a dashboard builder with node and load balancer metrics",
    },
    {
      version: "v2.8.1",
      ru: "Каталог плиток с живыми превью и свой значок для страницы подписки",
      en: "The tile catalog gained live previews and subscription pages gained custom icons",
    },
    {
      version: "v2.9.0",
      ru: "Вернулись классические дашборды. Добавили 12 готовых макетов и редактор стилей плиток",
      en: "Classic dashboards returned with 12 layout presets and a tile style editor",
    },
    {
      version: "v2.10.0",
      ru: "Защита от подбора пароля, авторизация для метрик Prometheus и обновлённый дашборд Grafana",
      en: "Prometheus metrics now require authentication. Grafana charts and sign-in protection improved",
    },
    {
      version: "v2.11.0",
      ru: "XHTTP получил xmux и лимиты заголовков. Стала доступна сборка Xray от SharX",
      en: "XHTTP gained xmux and header limits. The SharX Xray build became selectable",
    },
    {
      version: "v2.12.0",
      ru: "Маршрутизация подписки для каждого клиента и смена Xray или Telemt на отдельной ноде",
      en: "Per-client subscription routing and independent Xray or Telemt updates on each node",
    },
  ],
  [
    {
      version: "v2.13.0",
      ru: "Связали ноды и балансировщики в сеть Mesh",
      en: "Connected nodes and balancers through Mesh",
    },
    {
      version: "v2.13.1",
      ru: "Добавили уведомления о сбоях ядер и поправили XHTTP для CDN",
      en: "Added core failure alerts and fixed XHTTP exports for CDNs",
    },
    {
      version: "v2.13.4",
      ru: "Показали результаты проверок прямого пути и пути через WireGuard",
      en: "Compared direct and WireGuard paths",
    },
    {
      version: "v2.14.0",
      ru: "Научили ноды повторно передавать статистику без двойного учёта трафика",
      en: "Made node traffic reports safe to retry without double counting",
    },
    {
      version: "v2.14.2",
      ru: "Научили Telemt продлевать доступ без разрыва соединений",
      en: "Extended Telemt access without interrupting connections",
    },
    {
      version: "v2.14.4",
      ru: "Обновили Xray, Telemt и AmneziaWG",
      en: "Updated Xray, Telemt and AmneziaWG",
    },
    {
      version: "v2.15.0",
      ru: "Добавили ИИ-помощника для настройки подключений и диагностики обрывов",
      en: "Introduced an AI assistant for connection setup and troubleshooting",
    },
    {
      version: "v2.16.0",
      ru: "На странице подписки появились фильтр по ОС и удаление устройств",
      en: "Added OS filtering and device removal to subscription pages",
    },
    {
      version: "v2.17.0",
      ru: "Добавили свои приложения и логотипы, MASQUE и TUN. Раскрыли игру в панели",
      en: "Added custom apps, logos, MASQUE and TUN, and revealed the hidden game",
    },
    {
      version: "v2.17.1",
      ru: "На карте сети показали маршруты и трафик в реальном времени",
      en: "Mapped routes and live network traffic",
    },
    {
      version: "v2.17.3",
      ru: "Научили участников Mesh получать новый состав etcd после сбоев",
      en: "Resumed etcd membership sync after interruptions",
    },
    {
      version: "v2.17.7",
      ru: "Добавили автоматическое переключение в JSON-подписках",
      en: "Added failover to JSON subscriptions",
    },
    {
      version: "v2.17.8",
      ru: "Сократили число перезапусков Xray при обновлении инбаундов",
      en: "Reduced Xray restarts when updating inbounds",
    },
    {
      version: "v2.17.9",
      ru: "Добавили проверку нод и балансировщиков по IPv4 и IPv6",
      en: "Added IPv4 and IPv6 checks for nodes and balancers",
    },
    {
      version: "v2.18.0",
      ru: "Собрали мониторинг на главной, добавили историю настроек и тему «Мандарин»",
      en: "Brought monitoring home with settings history and the Mandarin theme",
    },
  ],
];
const featured = new Set<string>([
  "v1.0.0",
  "v1.1.0",
  "v2.0.0",
  "v2.1.0",
  "v2.8.0",
  "v2.13.0",
  "v2.15.0",
  "v2.17.1",
  "v2.18.0",
]);
export const highlights = milestones
  .flat()
  .filter((m) => featured.has(m.version));
