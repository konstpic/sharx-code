package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/konstpic/sharx-code/v2/database"
)

type incidentIdleEvidence struct {
	at          time.Time
	route       [32]byte
	measurement assistantIdleMeasurement
}

func idleOutcomes(m assistantIdleMeasurement) (closed, survived int) {
	for _, a := range m.Attempts {
		switch a.Outcome {
		case "closed_after_idle":
			closed++
		case "survived":
			survived++
		}
	}
	return
}

func onlyIdlePlacement(ctx context.Context, s AssistantStep) (bool, error) {
	if s.NodeID == 0 || s.InboundID == 0 || s.ClientID == 0 {
		return false, nil
	}
	var sole bool
	e := database.GetDB().WithContext(ctx).Raw(`SELECT count(*)=1 AND coalesce(bool_and(n.id=?),false)
 FROM inbound_node_mappings m JOIN nodes n ON n.id=m.node_id AND n.enable WHERE m.inbound_id=?`, s.NodeID, s.InboundID).Scan(&sole).Error
	return sole, e
}

func attachIdlePolicy(ctx context.Context, owner int, step *AssistantStep) error {
	sole, e := onlyIdlePlacement(ctx, *step)
	if e != nil || !sole {
		return e
	}
	var proto string
	q := database.GetDB().WithContext(ctx).Table("inbounds").Select("protocol").Where("id=? AND user_id=? AND enable", step.InboundID, owner).Scan(&proto)
	if q.Error != nil || proto != "vless" {
		return q.Error
	}
	step.idlePolicy, e = discoverIdlePolicy(ctx, owner, *step)
	return e
}

func probeIncidentIdle(ctx context.Context, owner int, s AssistantStep, p *assistantIdlePolicyCandidate, pin *[32]byte) (incidentIdleEvidence, error) {
	var obs incidentIdleEvidence
	route, e := readIdleFeed(ctx, owner, s)
	if e != nil {
		return obs, e
	}
	if pin != nil && route.digest != *pin {
		return obs, errors.New("subscription route changed during investigation")
	}
	s.idleFeed = route
	obs.route, obs.at = route.digest, time.Now()
	obs.measurement, e = measureAssistantIdle(ctx, owner, s, p.Before)
	return obs, e
}

func inspectIdlePolicy(ctx context.Context, owner int, s AssistantStep, o *incidentObservation) string {
	p := s.idlePolicy
	if p == nil {
		return ""
	}
	l := s.measurementLang
	text := fmt.Sprintf(assistantText(l, "В профиле #%d задан connIdle=%d с для уровня 0.", "Profile #%d sets connIdle=%d s for level 0."), p.ProfileID, p.Before)
	src, e := loadIdleSource(database.GetDB().WithContext(ctx), owner, p.NodeID, false)
	if e != nil || !p.matchesSource(src) || coreConfigContentHash(src.ConfigJSON) != p.profileRevision {
		return text + " " + assistantText(l, "Назначение или профиль изменились во время диагностики.", "The profile or worker assignment changed during inspection.")
	}
	if e = verifyIdleWorkerPolicy(ctx, src.worker(p.NodeID), p.Before); e != nil {
		msg := idlePolicyFeedback(l, e)
		o.findings = append(o.findings, msg.Error())
		return text + " " + msg.Error()
	}
	obs, e := probeIncidentIdle(ctx, owner, s, p, nil)
	if e != nil {
		return text + " " + assistantText(l, "Проверить удержание соединения по обычной подписке не удалось.", "Could not verify an idle connection using the ordinary subscription.")
	}
	o.idle = &obs
	closed, ok := idleOutcomes(obs.measurement)
	text += fmt.Sprintf(assistantText(l, " Два независимых соединения по подписке: после паузы %.2f с закрылись %d/2, сохранились %d/2.", " Two independent subscription connections: after %.2f s idle, %d/2 were closed and %d/2 survived."), obs.measurement.Pause.Seconds(), closed, ok)
	if closed == 2 {
		o.findings = append(o.findings, text)
	}
	return text
}

func repairIdlePolicyStep(ctx context.Context, owner int, s AssistantStep, results []AssistantResult, summary string) (AssistantResult, error) {
	p := s.idlePolicy
	l := s.measurementLang
	r := AssistantResult{Tool: s.Tool, Detail: summary}
	if p == nil {
		return r, errors.New("idle policy proposal unavailable")
	}
	path := AssistantStep{InboundID: p.InboundID, ClientID: p.ClientID, NodeID: p.NodeID, measurementLang: l}
	var baseline *incidentIdleEvidence
	for _, result := range results {
		o := result.observation
		if o != nil && o.node == p.NodeID && o.inbound == p.InboundID && o.client == p.ClientID {
			baseline = o.idle
		}
	}
	if baseline == nil || time.Since(baseline.at) > 5*time.Minute {
		r.Detail += "\n" + assistantText(l, "Для изменения таймаута нужны свежие замеры по обычной подписке. Настройки сохранены.", "Fresh ordinary-subscription measurements are required to change this timeout. Settings were kept.")
		return r, nil
	}
	if closed, _ := idleOutcomes(baseline.measurement); closed != 2 {
		r.Detail += "\n" + assistantText(l, "Два обрыва после простоя не воспроизвелись. Настройки сохранены.", "Two idle disconnects did not reproduce. Settings were kept.")
		return r, nil
	}
	sole, e := onlyIdlePlacement(ctx, path)
	if e != nil {
		return r, e
	}
	if !sole {
		return r, errors.New("worker placement changed; run a fresh investigation")
	}
	route, e := readIdleFeed(ctx, owner, path)
	if e != nil || route.digest != baseline.route {
		return r, errors.New(assistantText(l, "Состав подписки изменился или подписка недоступна. Настройки сохранены.", "The subscription changed or is unavailable. Settings were kept."))
	}
	e = applyIdlePolicy(ctx, owner, p, func(ctx context.Context) error {
		after, e := probeIncidentIdle(ctx, owner, path, p, &baseline.route)
		if e != nil {
			return e
		}
		if _, ok := idleOutcomes(after.measurement); ok != 2 {
			return errors.New("both HTTPS sessions must survive the same idle interval")
		}
		return nil
	})
	if e != nil {
		return r, idlePolicyFeedback(l, e)
	}
	r.ID = p.ProfileID
	r.Detail += fmt.Sprintf(assistantText(l, "\nНа той же ноде #%d изменил таймаут бездействия Xray (connIdle) с %d до %d с. Проверил применённый профиль #%d. Заново загрузил ту же подписку и повторил проверку без переподключения: после %.2f с простоя до изменения работали 0 из 2 соединений, после — 2 из 2. Причина воспроизведённого обрыва — слишком короткий таймаут.", "\nChanged the Xray idle timeout (connIdle) on the same worker #%d from %d to %d s and verified the applied profile #%d. Fetched the same ordinary subscription again. After %.2f s idle, 0 of 2 connections previously survived and 2 of 2 now survived without reconnecting. The short timeout explains this reproduced failure."), p.NodeID, p.Before, p.After, p.ProfileID, baseline.measurement.Pause.Seconds())
	return r, nil
}

func idlePolicyFeedback(lang string, e error) error {
	var ru, en string
	switch {
	case strings.Contains(e.Error(), "idle_policy_rollback_conflict"):
		ru, en = "Проверка не завершилась. Профиль изменился параллельно; автоматический откат не подтверждён. Сверьте профиль и работающую ноду.", "Verification failed and the profile changed concurrently. Rollback was not confirmed. Check the current profile and the running worker."
	case strings.Contains(e.Error(), "idle_policy_rollback_unverified"):
		ru, en = "Проверка не завершилась. Прежнее значение возвращено в панель, но нода не подтвердила откат.", "Verification failed. The panel restored the original value, but the worker has not confirmed rollback."
	case strings.Contains(e.Error(), "idle_policy_rolled_back"):
		ru, en = "Применение или повторная проверка не подтвердили исправление. Прежний таймаут восстановлен в профиле и на работающей ноде.", "Application or repeat testing did not confirm the repair. The original timeout was restored in the profile and on the running worker."
	case strings.Contains(e.Error(), "idle_policy_worker_update_required"):
		ru, en = "Для проверки фактического таймаута обновите программу ноды. Эта версия не сообщает значение работающего Xray.", "Update the worker to verify its effective timeout. This version does not report the running Xray value."
	case strings.Contains(e.Error(), "idle_policy_runtime_mismatch"):
		ru, en = "Таймаут работающего Xray отличается от сохранённого профиля. Сначала сверьте конфигурацию ноды.", "The running Xray timeout differs from the saved profile. Check the worker configuration first."
	case strings.Contains(e.Error(), "idle_policy_worker_not_running"):
		ru, en = "Не удалось подтвердить, что Xray запущен. Проверьте состояние ядра на ноде.", "Could not confirm a running Xray process. Check the worker’s core status."
	default:
		ru, en = "Не удалось подтвердить актуальность профиля и назначения. Запустите диагностику повторно.", "Could not verify the current worker and profile. Run a fresh investigation."
	}
	return errors.New(assistantText(lang, ru, en))
}
