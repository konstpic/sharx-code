package service

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/konstpic/sharx-code/v2/database"
)

// Only panel-authored facts are rendered as observed state. The model selects what to inspect.
type assistantRead struct {
	BalancerID int    `json:"balancerId,omitempty"`
	Resource   string `json:"resource"`
	ID         int    `json:"id,omitempty"`
	Search     string `json:"search,omitempty"`
	Live       bool   `json:"live,omitempty"`
}
type assistantObservation struct {
	ID       int `json:"id"`
	Observed any `json:"observed"`
}

type assistantEvidence struct {
	BalancerID int                    `json:"balancerId,omitempty"`
	ID         int                    `json:"id,omitempty"`
	Search     string                 `json:"search,omitempty"`
	Resource   string                 `json:"resource"`
	Count      int64                  `json:"count"`
	Rows       []assistantResource    `json:"rows,omitempty"`
	Details    []assistantObservation `json:"details,omitempty"`
}

var assistantGuide = map[string][2]string{
	"nodes":     {"Нода запускает ядра и принимает конфигурацию панели. Чтобы подключить новую машину, откройте «Ноды» и пройдите регистрацию. Проверка ноды обращается к её API.", "A node runs cores and receives configuration from the panel. Enroll a new machine on the Nodes page. A live node check contacts its API."},
	"inbounds":  {"Подключение задаёт протокол, порт и транспорт. В режиме нескольких нод важно выбрать ноду размещения. Доступ выдаётся клиенту напрямую или через пакет.", "An inbound defines a protocol, port and transport. In multi-node mode choose the node that will host it. A client gets access directly or through a bundle."},
	"hosts":     {"Хост задаёт адрес, который попадёт в подписку клиента. В режиме пакетов адресный хост связан с одним подключением. DNS настраивается отдельно.", "A host supplies the address advertised in a subscription. In bundle mode an address host belongs to one inbound. Configure DNS separately."},
	"bundles":   {"Пакет объединяет хосты в заданном порядке. Клиенту назначают пакет, и он получает доступ к подключениям через его хосты. Включение режима пакетов выполняется в панели.", "A bundle contains ordered hosts. Assigning a bundle grants the client access to the inbounds behind those hosts. Enable bundle mode in the panel."},
	"balancers": {"Балансировщик принимает соединения на порту пула и распределяет их между нодами. После изменения пула конфигурацию нужно применить и проверить статус агента.", "A balancer listens on a pool port and forwards connections to member nodes. Apply the pool configuration and check the agent status."},
	"pools":     {"Пул принадлежит балансировщику и одному подключению. При автоматическом составе участники берутся из нод, на которых размещено это подключение.", "A pool belongs to a balancer and an inbound. Automatic membership uses the nodes hosting that inbound."},
	"clients":   {"Клиент получает учётные данные и подписку в разделе «Клиенты». Проверка трафика запускает клиент Xray с его реальными параметрами и выполняет HTTPS-запрос.", "A client gets credentials and a subscription on the Clients page. The traffic check starts an Xray client with the saved credentials and makes an HTTPS request."},
}

func assistantReadPanel(ctx context.Context, owner int, read assistantRead) (assistantEvidence, error) {
	v := assistantEvidence{Resource: read.Resource, ID: read.ID, Search: read.Search, BalancerID: read.BalancerID}
	if assistantNodeResource(read.Resource) {
		on, err := (&SettingService{}).GetMultiNodeMode()
		if err != nil {
			return v, err
		}
		if !on {
			return v, errAssistantNodeMode
		}
	}
	spec, ok := assistantResources[read.Resource]
	if !ok || read.ID < 0 || len(read.Search) > 100 {
		return v, fmt.Errorf("Invalid panel lookup")
	}
	q := database.GetDB().WithContext(ctx).Model(spec.model)
	if spec.owned {
		q = q.Where("user_id = ?", owner)
	}
	if read.BalancerID != 0 {
		if read.Resource != "pools" || read.BalancerID < 0 {
			return v, fmt.Errorf("Balancer filter applies to pools")
		}
		q = q.Where("balancer_id = ?", read.BalancerID)
	}
	if read.ID > 0 {
		q = q.Where("id = ?", read.ID)
	}
	if read.Search != "" {
		column := "name"
		if read.Resource == "inbounds" {
			column = "remark"
		}
		if read.Resource == "pools" {
			return v, fmt.Errorf("Select a pool by ID")
		}
		switch read.Resource {
		case "outbounds":
			q = q.Where("(strpos(lower(remark), lower(?)) > 0 OR strpos(lower(tag), lower(?)) > 0)", read.Search, read.Search)
		case "geofiles":
			q = q.Where("(strpos(lower(display_name), lower(?)) > 0 OR lower(file_type) = lower(?))", read.Search, read.Search)
		default:
			q = q.Where("strpos(lower("+column+"), lower(?)) > 0", read.Search)
		}
	}
	if err := q.Count(&v.Count).Error; err != nil {
		return v, err
	}
	if err := q.Select(spec.columns).Order("id").Limit(24).Scan(&v.Rows).Error; err != nil {
		return v, err
	}
	for i, r := range v.Rows {
		// Live network probes are explicit, bounded and only use registered objects.
		if i >= 4 {
			break
		}
		if !(read.Live || read.ID > 0 || read.Resource == "bundles" || read.Resource == "hosts" || read.Resource == "pools" || read.Resource == "geofiles" || read.Resource == "outbounds") {
			continue
		}
		if !read.Live && (read.Resource == "nodes" || read.Resource == "balancers") {
			continue
		}
		facts, e := assistantInspect(owner, read.Resource, r.ID)
		if e == nil && read.Resource == "pools" && read.Live {
			meta := facts.(map[string]any)
			var live *AgentStatus
			live, e = (&BalancerService{}).Refresh(meta["balancerId"].(int))
			if e == nil && live != nil {
				meta["verified"] = false
				for _, pool := range live.Pools {
					if pool.ID == r.ID {
						meta["listening"] = pool.Listening
						meta["port"] = pool.Port
						meta["members"] = len(pool.Members)
						meta["verified"] = true
						break
					}
				}
			}
		}
		if e != nil {
			facts = map[string]any{"verified": false, "error": "Live check unavailable"}
		}
		v.Details = append(v.Details, assistantObservation{r.ID, facts})
	}
	return v, nil
}

func assistantText(lang string, ru, en string) string {
	if strings.HasPrefix(lang, "ru") {
		return ru
	}
	return en
}

// An explicit object number is authoritative even when a model emits an unfiltered lookup.
// Only fill an unambiguous single-resource read. A contradictory decision must not query another object.
var assistantNumber = regexp.MustCompile(`(?i)(?:[#№]\s*|(?:номер(?:ом)?|number|id)\s*[:=]?\s*)([0-9]+)\b`)

func assistantReadTargets(message string, reads []assistantRead) ([]assistantRead, error) {
	if len(reads) != 1 {
		return reads, nil
	}
	matches := assistantNumber.FindAllStringSubmatch(message, 2)
	if len(matches) != 1 {
		return reads, nil
	}
	id, err := strconv.Atoi(matches[0][1])
	if err != nil || id <= 0 {
		return nil, fmt.Errorf("Invalid object number")
	}
	if reads[0].ID != 0 && reads[0].ID != id {
		return nil, fmt.Errorf("Selected object #%d differs from requested #%d", reads[0].ID, id)
	}
	reads[0].ID = id
	return reads, nil
}

func assistantReportText(lang string, e assistantEvidence) string {
	names := map[string][2]string{"groups": {"Группы", "Groups"}, "profiles": {"Профили Xray", "Xray profiles"}, "geofiles": {"Геофайлы", "Geo files"}, "outbounds": {"Исходящие подключения", "Outbounds"}, "nodes": {"Ноды", "Nodes"}, "clients": {"Клиенты", "Clients"}, "balancers": {"Балансировщики", "Balancers"}, "inbounds": {"Подключения", "Inbounds"}, "hosts": {"Хосты", "Hosts"}, "bundles": {"Пакеты", "Bundles"}, "pools": {"Пулы", "Pools"}}
	n := names[e.Resource]
	title := assistantText(lang, n[0], n[1])
	filter := ""
	if e.ID > 0 {
		filter = fmt.Sprintf(" #%d", e.ID)
	} else if e.Search != "" {
		filter = " «" + e.Search + "»"
	}
	if e.Count == 0 {
		return fmt.Sprintf(assistantText(lang, "%s%s. В панели совпадений нет.", "%s%s. No matching records in the panel."), title, filter)
	}
	if len(e.Rows) == 1 && len(e.Details) == 1 {
		r := e.Rows[0]
		label := fmt.Sprintf("%s · %s (#%d)", title, r.Name, r.ID)
		if r.Name == "" {
			label = fmt.Sprintf("%s #%d", title, r.ID)
		}
		d := e.Details[0]
		switch facts := d.Observed.(type) {
		case *NodePublicHealth:
			if facts.Service != "" {
				return label + assistantText(lang, ". Агент ответил на запрос проверки.", ". The node agent responded to the live check.")
			}
		case map[string]any:
			if verified, ok := facts["verified"].(bool); ok && !verified {
				return label + assistantText(lang, ". Проверка не удалась. Текущее состояние неизвестно.", ". The check failed. Current status is unknown.")
			}
			if run, ok := facts["running"].(bool); ok {
				if run {
					return label + assistantText(lang, ". Агент подтвердил, что балансировщик запущен.", ". The agent confirmed that the balancer is running.")
				}
				return label + assistantText(lang, ". Агент сообщил, что балансировщик остановлен.", ". The agent reported that the balancer is stopped.")
			}
			if ids, ok := facts["hostIds"].([]int); ok {
				return fmt.Sprintf(assistantText(lang, "%s. Хостов в пакете — %d.", "%s. Hosts in this bundle: %d."), label, len(ids))
			}
		}
	}
	return fmt.Sprintf(assistantText(lang, "%s%s. Записей в панели — %d.", "%s%s. Matching panel records: %d."), title, filter, e.Count)
}
