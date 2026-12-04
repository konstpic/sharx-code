package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func transferOutcome(lang, outcome string) string {
	switch outcome {
	case "ok":
		return assistantText(lang, "SHA-256 совпал", "SHA-256 verified")
	case "timeout":
		return assistantText(lang, "таймаут", "timeout")
	case "network":
		return assistantText(lang, "ошибка передачи", "network error")
	case "digest":
		return assistantText(lang, "SHA-256 отличается", "SHA-256 mismatch")
	case "size":
		return assistantText(lang, "размер отличается", "unexpected length")
	case "tls":
		return assistantText(lang, "ошибка TLS", "TLS error")
	case "http_status":
		return assistantText(lang, "неожиданный статус HTTP", "unexpected HTTP status")
	case "encoding":
		return assistantText(lang, "неожиданное кодирование", "unexpected encoding")
	case "canceled":
		return assistantText(lang, "прервано", "cancelled")
	default:
		return assistantText(lang, "нет результата", "no result")
	}
}

func inspectActiveTransfer(ctx context.Context, owner int, s AssistantStep, o *incidentObservation) string {
	m, err := measureAssistantTransfer(ctx, owner, s)
	l := s.measurementLang
	if err != nil {
		msg := assistantText(l, "Не удалось завершить проверку файла через обычную подписку. Причина обрыва пока не установлена.", "The file test through the ordinary subscription did not complete. The cause remains unknown.")
		if errors.Is(err, errXHTTPFeedUnsupported) {
			msg = assistantText(l, "Проверка XHTTP недоступна с настройками транспорта в этой подписке.", "The XHTTP probe does not support the transport settings in this subscription.")
		}
		o.findings = append(o.findings, msg)
		return msg
	}
	o.transfer = &m
	var lines []string
	for _, a := range m.Attempts {
		mode := assistantText(l, "штатный клиент", "stock client")
		if a.MSS > 0 {
			mode = fmt.Sprintf("MSS %d", a.MSS)
		}
		lines = append(lines, fmt.Sprintf(assistantText(l, "%s · малый файл %s · большой %d/%d байт (%s, %.1f с)", "%s · small file %s · large file %d/%d bytes (%s, %.1f s)"), mode, transferOutcome(l, a.Small.Outcome), a.Large.Bytes, transferArtifactBytes, transferOutcome(l, a.Large.Outcome), a.Large.Elapsed.Seconds()))
	}
	conclusion := assistantText(l, "Зависимость обрыва от размера TCP-сегмента не подтверждена.", "The tests did not confirm a dependency on TCP segment size.")
	if m.Transport == "xhttp" && len(m.Attempts) > 0 {
		a := m.Attempts[0]
		conclusion = fmt.Sprintf(assistantText(l, "VLESS/XHTTP через подписку: малый файл — %s, большой — %d из %d байт (%s).", "VLESS/XHTTP through the subscription: small file — %s, large file — %d of %d bytes (%s)."), transferOutcome(l, a.Small.Outcome), a.Large.Bytes, transferArtifactBytes, transferOutcome(l, a.Large.Outcome))
		if a.Large.Outcome != "ok" {
			conclusion += " " + assistantText(l, "Этап прерывания: ", "Interruption stage: ") + a.Large.Phase
		}
	} else if m.supportsMSSRepair() {
		conclusion = assistantText(l, "Две штатные загрузки прервались после начала передачи. При уменьшении TCP MSS обе загрузки совпали с контрольной суммой. Это указывает на проблему прохождения крупных TCP-сегментов.", "Both stock downloads stopped after receiving data. Both smaller-MSS downloads matched the reference hash. This points to a path issue with larger TCP segments.")
	}
	o.findings = append(o.findings, conclusion)
	return strings.Join(append(lines, conclusion), "\n")
}

func repairActiveTransfer(ctx context.Context, owner int, s AssistantStep, prior []AssistantResult, summary string) (AssistantResult, error) {
	r := AssistantResult{Tool: s.Tool, Detail: summary}
	p := s.mssSetting
	if p == nil {
		return r, errors.New("missing TCP MSS proposal")
	}
	var baseline *assistantTransferMeasurement
	for _, v := range prior {
		o := v.observation
		if o != nil && o.node == p.NodeID && o.inbound == p.InboundID && o.client == p.ClientID && time.Since(o.at) < 5*time.Minute {
			baseline = o.transfer
		}
	}
	if baseline == nil || !baseline.supportsMSSRepair() {
		r.Detail += "\n" + assistantText(s.measurementLang, "Для изменения TCP MSS не хватает воспроизводимых замеров. Настройки сохранены.", "Insufficient repeatable evidence for changing TCP MSS. Settings were kept.")
		return r, nil
	}
	path := AssistantStep{NodeID: p.NodeID, InboundID: p.InboundID, ClientID: p.ClientID}
	sole, e := onlyIdlePlacement(ctx, path)
	if e != nil {
		return r, e
	}
	if !sole {
		return r, errors.New("worker placement changed")
	}
	feed, e := readIdleFeed(ctx, owner, path)
	if e != nil || feed.digest != baseline.Route {
		return r, errors.New("subscription route changed or unavailable")
	}
	var after assistantTransferMeasurement
	e = applyMSSSetting(ctx, owner, p, func(ctx context.Context) error {
		var err error
		after, err = verifyAssistantTransfer(ctx, owner, path, baseline.Route)
		if err != nil {
			return err
		}
		if !after.stockVerified() {
			return errors.New("two stock-client transfers did not verify")
		}
		return nil
	})
	if e != nil {
		return r, transferRepairFeedback(s.measurementLang, e)
	}
	r.ID = p.InboundID
	r.Detail += fmt.Sprintf(assistantText(s.measurementLang, "\nНа ноде #%d для подключения #%d установлен TCP MSS %d. До изменения штатный клиент получил %d и %d байт. После изменения дважды скачал по %d байт через ту же подписку со штатными настройками клиента. SHA-256 обоих файлов совпал с эталоном %s.", "\nWorker #%d, inbound #%d now uses TCP MSS %d. Before the change the stock client received %d and %d bytes. After the change two stock-client transfers through the same subscription each completed %d bytes. Both SHA-256 hashes matched reference %s."), p.NodeID, p.InboundID, p.After, baseline.Attempts[0].Large.Bytes, baseline.Attempts[3].Large.Bytes, transferArtifactBytes, transferArtifactSHA256)
	return r, nil
}

func transferRepairFeedback(lang string, e error) error {
	msg := e.Error()
	var ru, en string
	switch {
	case strings.Contains(msg, "mss_rollback_unverified"):
		ru, en = "Прежние настройки возвращены в панель, но нода не подтвердила откат. Проверьте работающее подключение.", "The original panel settings were restored, but the worker did not confirm rollback. Check the live inbound."
	case strings.Contains(msg, "mss_rollback_conflict"):
		ru, en = "Во время проверки конфигурация изменилась. Автоматический откат не подтверждён. Сверьте настройки панели и ноды.", "The configuration changed during verification. Rollback could not be confirmed. Compare the panel and live worker settings."
	case strings.Contains(msg, "mss_rolled_back"):
		ru, en = "Повторная проверка не подтвердила исправление. Прежнее значение TCP MSS восстановлено в панели и на ноде.", "Verification did not confirm the repair. The original TCP MSS was restored on the panel and worker."
	case strings.Contains(msg, "mss_worker_update_required"):
		ru, en = "Для проверки действующего TCP MSS требуется обновить ноду. Настройки сохранены.", "The worker needs an update to report its configured TCP MSS. Settings were kept."
	default:
		ru, en = "Не удалось подтвердить исходную конфигурацию подключения на ноде. Запустите диагностику повторно.", "Could not verify the initial worker inbound configuration. Run the investigation again."
	}
	return errors.New(assistantText(lang, ru, en))
}
