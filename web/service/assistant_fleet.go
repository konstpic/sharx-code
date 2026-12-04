package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
	"github.com/konstpic/sharx-code/v2/database/model"
	"gorm.io/gorm"
)

var fleetOverview = regexp.MustCompile(`(?i)^(?:(?:покажи|какая|какова|какой|текущая|текущий|сейчас|what is|show|current|the)\s+)*(статистик[ау] (?:нод|узлов)|географи[яю] (?:нод|узлов)|(?:статус|состояние) (?:mesh|меш)|(?:node|worker) (?:traffic|statistics|geography)|mesh status)[?!. ]*$`)

func assistantFleetQuestion(q string) string {
	m := fleetOverview.FindStringSubmatch(strings.TrimSpace(q))
	if m == nil {
		return ""
	}
	topic := strings.ToLower(m[1])
	switch {
	case strings.Contains(topic, "mesh") || strings.Contains(topic, "меш"):
		return "nodes/mesh"
	case strings.Contains(topic, "географ") || strings.Contains(topic, "geography"):
		return "nodes/geography"
	default:
		return "nodes/statistics"
	}
}

func assistantFleetReport(ctx context.Context, lang, page string) (AssistantReply, error) {
	on, err := (&SettingService{}).GetMultiNodeMode()
	if err != nil {
		return AssistantReply{}, err
	}
	if !on {
		return assistantNodeModeReply(lang), nil
	}
	reply := AssistantReply{Page: page}
	if page == "nodes/mesh" {
		ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		raw, err := MeshAction(ctx, "status", nil)
		if err != nil {
			return reply, err
		}
		state, ok := raw.(map[string]any)
		cfg, known := state["settings"].(MeshSettings)
		if !ok || !known {
			return reply, errors.New("Mesh status unavailable")
		}
		running, _ := state["running"].(bool)
		reply.Text = fmt.Sprintf(assistantText(lang, "Mesh включён · %s\nКонтроллер запущен · %s\nИнтервал проверок · %d с\nПортов проверок · %d\nЦелевых проверок · %d", "Mesh enabled · %s\nController running · %s\nProbe interval · %d s\nProbe ports · %d\nProbe targets · %d"), settingDisplay(lang, strconv.FormatBool(cfg.Enabled)), settingDisplay(lang, strconv.FormatBool(running)), cfg.Interval, len(cfg.ProbePorts), len(cfg.Probes))
		if message, _ := state["error"].(string); message != "" {
			reply.Text += "\n" + assistantText(lang, "Контроллер не вернул текущую топологию.", "Controller topology unavailable.")
		}
		return reply, nil
	}
	db := database.GetDB().WithContext(ctx).Model(&model.Node{})
	if page == "nodes/geography" {
		var counts struct{ Nodes, Located int64 }
		if err := db.Select("count(*) AS nodes, count(*) FILTER (WHERE geo_lat IS NOT NULL AND geo_lng IS NOT NULL) AS located").Scan(&counts).Error; err != nil {
			return reply, err
		}
		panel, err := (&SettingService{}).GetPanelGeography()
		if err != nil {
			return reply, err
		}
		reply.Text = fmt.Sprintf(assistantText(lang, "География · %d из %d нод имеют координаты\nКоординаты панели сохранены · %s", "Geography · %d of %d nodes have coordinates\nPanel coordinates saved · %s"), counts.Located, counts.Nodes, settingDisplay(lang, strconv.FormatBool(panel != nil)))
		return reply, nil
	}
	var totals struct {
		Nodes                      int64
		Upload, Download, Lifetime string
	}
	if err := db.Select("count(*) AS nodes, coalesce(sum(up),0)::text AS upload, coalesce(sum(down),0)::text AS download, coalesce(sum(all_time),0)::text AS lifetime").Scan(&totals).Error; err != nil {
		return reply, err
	}
	reply.Text = fmt.Sprintf(assistantText(lang, "Сохранённые счётчики · нод %d\nОтправлено · %s Б\nПолучено · %s Б\nЗа всё время · %s Б", "Recorded counters · %d nodes\nUpload · %s B\nDownload · %s B\nAll time · %s B"), totals.Nodes, totals.Upload, totals.Download, totals.Lifetime)
	return reply, nil
}

func meshInterval(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 15 || n > 300 {
		return 0, errors.New("Mesh probe interval must be 15–300 seconds")
	}
	return n, nil
}

func applyAssistantMeshInterval(step AssistantStep) (int, string, error) {
	interval, err := meshInterval(step.Value)
	if err != nil {
		return 0, "", err
	}
	meshOperationsMu.Lock()
	defer meshOperationsMu.Unlock()
	c, err := MeshConfig()
	if err != nil {
		return 0, "", err
	}
	if strconv.Itoa(c.Interval) != step.Before {
		return 0, "", errors.New("Mesh interval changed since review")
	}
	c.Interval = interval
	if err := saveMeshConfigLocked(c); err != nil {
		return 0, "", err
	}
	got, err := MeshConfig()
	if err != nil {
		return 0, "", err
	}
	if got.Interval != interval {
		return 0, "", errors.New("Mesh interval could not be verified")
	}
	return 0, fmt.Sprintf("%d s", interval), nil
}

func prepareAssistantNodeName(s *AssistantStep) error {
	if s.NodeID <= 0 || strings.TrimSpace(s.Name) != s.Name || len(s.Name) == 0 || len(s.Name) > 50 {
		return errors.New("Choose an existing node and a name of 1–50 bytes")
	}
	var node model.Node
	if err := database.GetDB().Select("name").First(&node, s.NodeID).Error; err != nil {
		return err
	}
	s.Before = node.Name
	return nil
}

// A node label and the automatic placement labels it supplies change together.
// Customized and address hosts keep their names. No worker or core is reconfigured.
func applyAssistantNodeName(ctx context.Context, s AssistantStep) (int, string, error) {
	db := database.GetDB().WithContext(ctx)
	err := db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.Node{}).Where("id = ? AND name = ?", s.NodeID, s.Before).Update("name", s.Name)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("Node name changed since review")
		}
		if err := tx.Model(&model.Host{}).Where("node_id = ? AND kind = ? AND customized = false", s.NodeID, model.HostKindPlacement).Update("name", s.Name).Error; err != nil {
			return err
		}
		var node model.Node
		if err := tx.Select("name").First(&node, s.NodeID).Error; err != nil {
			return err
		}
		if node.Name != s.Name {
			return errors.New("Could not verify the node name")
		}
		return nil
	})
	if err != nil {
		return 0, "", err
	}
	return s.NodeID, s.Name, nil
}
