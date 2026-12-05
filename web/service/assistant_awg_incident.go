package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/node/amneziawg/probe"
)

const awgEvidenceLifetime = 5 * time.Minute
const awgTrialMTU = 1280

type awgIncidentEvidence struct {
	path     AssistantStep
	measured time.Time
	transfer assistantAWGMeasurement
}
type awgIncidentRepair struct {
	evidence  *awgIncidentEvidence
	candidate *assistantAWGMTUCandidate
}

func inspectAWGTransfer(ctx context.Context, owner int, s AssistantStep, o *incidentObservation) string {
	m, err := measureAssistantAWG(ctx, owner, s)
	if err != nil || len(m.Attempts) == 0 {
		return assistantText(s.measurementLang, "Клиентская проверка файла недоступна. Для неё нужен диагностический ответчик на выбранном пире.", "The client-side file check is unavailable. It requires the diagnostic responder on the selected peer.")
	}
	o.awg = &awgIncidentEvidence{path: s, measured: time.Now(), transfer: m}
	var lines []string
	for _, a := range m.Attempts {
		switch a.Status {
		case "responder_unavailable":
			lines = append(lines, assistantText(s.measurementLang, "Пир не ответил на первый контрольный пакет. Файл не запрашивался. Для проверки запустите диагностический ответчик на устройстве клиента.", "The peer did not answer the first control packet. No file was requested. Start the diagnostic responder on the client device to test it."))
			continue
		case "partial", "verified", "not_verified":
		default:
			lines = append(lines, assistantText(s.measurementLang, "Нода не подтвердила измерение на том же пире. Полученный объём неизвестен.", "The worker could not confirm a measurement for this peer. The received byte count is unknown."))
			continue
		}
		lines = append(lines, fmt.Sprintf(assistantText(s.measurementLang, "Пир клиента #%d: UDP 1200 байт — %s, UDP 1350 байт — %s. Получено %d из %d байт файла.", "Client peer #%d: 1200-byte UDP — %s, 1350-byte UDP — %s. Received %d of %d file bytes."), s.ClientID, awgPacketResult(a.SmallDatagramOK, s.measurementLang), awgPacketResult(a.LargeDatagramOK, s.measurementLang), a.FileBytes, probe.FileBytes))
	}
	if m.supportsMTURepair() {
		lines = append(lines, assistantText(s.measurementLang, "В обеих попытках передача началась и оборвалась. Доставка зависит от размера пакета. Проверю гипотезу о слишком большом MTU на этом пути.", "Both transfers started and then stalled. Packet delivery depends on packet size. A lower MTU can be tested on this path."))
	} else if m.verified() {
		lines = append(lines, assistantText(s.measurementLang, "Обе контрольные суммы файла совпали.", "Both file hashes matched."))
	} else {
		lines = append(lines, assistantText(s.measurementLang, "Результатов недостаточно для изменения MTU.", "Insufficient evidence for changing MTU."))
	}
	return strings.Join(lines, "\n")
}
func awgPacketResult(ok bool, lang string) string {
	if ok {
		return assistantText(lang, "ответ получен", "reply received")
	}
	return assistantText(lang, "без подтверждения", "unconfirmed")
}

func awgRepairEvidence(results []AssistantResult) *awgIncidentEvidence {
	var match *awgIncidentEvidence
	for _, r := range results {
		if r.Error || r.observation == nil || r.observation.awg == nil {
			continue
		}
		e := r.observation.awg
		if !e.path.offerAWGRepair || time.Since(e.measured) > awgEvidenceLifetime || !e.transfer.supportsMTURepair() {
			continue
		}
		if match != nil {
			return nil
		}
		match = e
	}
	return match
}

// Build a separate, explicitly confirmed write from this operator's measured result.
func (a *Assistant) offerAWGRepair(ctx context.Context, p *AssistantPlan, s AssistantStep, r *AssistantResult) error {
	e := awgRepairEvidence(p.Results)
	if e == nil {
		return nil
	}
	c, err := discoverAWGMTU(ctx, p.owner, e.path, awgTrialMTU)
	if err != nil || c == nil {
		r.Detail += "\n" + assistantText(s.measurementLang, "Согласованное значение MTU на ноде и в панели подтвердить не удалось. Настройки сохранены.", "Could not confirm a consistent MTU on the worker and panel. Settings were kept.")
		return nil
	}
	step := AssistantStep{Tool: "repair_awg_mtu", NodeID: c.NodeID, InboundID: c.InboundID, ClientID: c.ClientID, Before: fmt.Sprint(c.Before), Value: fmt.Sprint(c.After), measurementLang: s.measurementLang, awgRepair: &awgIncidentRepair{e, c}}
	next, err := a.proposal(ctx, p.actor, p.owner, s.measurementLang, []AssistantStep{step})
	if err != nil {
		return err
	}
	// The receipt is immutable when the operator executes the new plan.
	r.RepairPlan = &AssistantPlan{ID: next.Plan.ID, Steps: []AssistantStep{step}, Results: []AssistantResult{}}
	r.Detail += fmt.Sprintf(assistantText(s.measurementLang, "\nПредлагаю изменить MTU интерфейса подключения #%d на ноде #%d с %d до %d байт. Это затронет все пиры данного интерфейса. После подтверждения повторю загрузку тем же клиентом #%d дважды и верну прежнее значение, если SHA-256 не совпадёт в обеих попытках.", "\nChange the MTU on inbound #%d, worker #%d, from %d to %d bytes. This affects every peer on this interface. After confirmation, repeat the download twice on the same client #%d and revert unless both SHA-256 hashes match."), c.InboundID, c.NodeID, c.Before, c.After, c.ClientID)
	return nil
}
func executeAWGRepair(ctx context.Context, owner int, s AssistantStep) (AssistantResult, error) {
	r := AssistantResult{Tool: s.Tool}
	p := s.awgRepair
	if p == nil || p.candidate == nil || p.evidence == nil || time.Since(p.evidence.measured) > awgEvidenceLifetime || !p.evidence.transfer.supportsMTURepair() {
		return r, errors.New(assistantText(s.measurementLang, "Нужны свежие измерения пира.", "Fresh peer measurements are required."))
	}
	base := p.evidence.transfer
	before, err := measureAssistantAWG(ctx, owner, p.evidence.path)
	if err != nil || before.Route != base.Route || !before.supportsMTURepair() {
		return r, errors.New(assistantText(s.measurementLang, "Повторная проверка того же пира не подтвердила исходный сбой. Настройки сохранены.", "The same peer did not reproduce the original fault on recheck. Settings were kept."))
	}
	var after assistantAWGMeasurement
	err = applyAWGMTU(ctx, owner, p.candidate, func(ctx context.Context) error {
		var err error
		after, err = measureAssistantAWG(ctx, owner, p.evidence.path)
		if err != nil || after.Route != base.Route || !after.verified() {
			return errors.New("same peer did not verify both complete file transfers")
		}
		return nil
	})
	if err != nil {
		var ru, en string
		switch {
		case strings.Contains(err.Error(), "awg_mtu_rolled_back"):
			ru, en = "Проверка не подтвердила исправление. Исходный MTU восстановлен в панели и на интерфейсе ноды.", "The repair could not be verified. The original MTU was restored on the panel and worker interface."
		case strings.Contains(err.Error(), "awg_mtu_rollback_unverified"):
			ru, en = "Проверка не прошла. Панель вернула исходное значение, подтверждение от интерфейса ноды отсутствует.", "Verification failed. The panel restored the original value, but the worker did not confirm rollback."
		case strings.Contains(err.Error(), "awg_mtu_rollback_conflict"):
			ru, en = "Конфигурация изменилась во время проверки. Сверьте MTU в панели и на ноде: откат не подтверждён.", "Configuration changed during verification. Compare the panel and live worker MTU; rollback was not confirmed."
		default:
			ru, en = "Актуальное состояние подключения и MTU не подтверждено. Запустите диагностику повторно.", "The current peer and MTU could not be verified. Run the investigation again."
		}
		return r, errors.New(assistantText(s.measurementLang, ru, en))
	}
	c := p.candidate
	r.ID = c.InboundID
	r.Detail = fmt.Sprintf(assistantText(s.measurementLang, "MTU на ноде #%d для подключения #%d изменён с %d до %d байт. Тот же клиент #%d до изменения получил %d и %d байт, после — дважды по %d байт. SHA-256 обоих файлов совпал с эталоном %s.", "Changed the MTU on worker #%d, inbound #%d, from %d to %d bytes. The same client #%d previously received %d and %d bytes. After the change it received %d bytes twice. Both SHA-256 hashes matched reference %s."), c.NodeID, c.InboundID, c.Before, c.After, c.ClientID, before.Attempts[0].FileBytes, before.Attempts[1].FileBytes, probe.FileBytes, probe.FileSHA256)
	return r, nil
}
