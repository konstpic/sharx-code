package service

import "fmt"

func measurementAdvice(st measurementStats, lang string) []string {
	if st.attempts == 0 {
		return []string{assistantText(lang, "Проверьте указанную стадию подготовки и повторите серию. Данных о доставке запроса нет.", "Check the reported setup stage and repeat. No request delivery measurement is available.")}
	}

	var lines []string
	if st.fail > 0 {
		lines = append(lines, assistantText(lang, "Сопоставьте время сбоя UTC с журналом ядра на выбранной ноде. Проверьте этот же туннель с другой точки доступа, чтобы локализовать проблемный участок.", "Match the failure time in UTC with the selected worker’s core log. Check this tunnel from another access network to help locate the affected segment."))
	}
	// Flag a slow successful transaction only when it is both relatively
	// and absolutely slower; sub-millisecond timing noise is not useful.
	if st.success >= 3 && st.max >= 2*st.median && st.max-st.median >= 100 {
		lines = append(lines, fmt.Sprintf(assistantText(lang, "Скачок задержки HTTPS: максимум выше медианы на %.0f мс. Сверьте время скачка с загрузкой канала и очередями на ноде.", "HTTPS latency spike: the maximum exceeded the median by %.0f ms. Compare its timestamp with link utilization and queueing on the worker."), st.max-st.median))
	}
	if len(lines) > 0 {
		return append(lines, assistantText(lang, "Если сбой воспроизводится только на одной ноде, проверьте альтернативную ноду того же подключения перед сменой маршрута. Меняйте по одному параметру и повторяйте серию с тем же интервалом.", "If the issue recurs on just one worker, test another worker serving this inbound before changing the route. Change one parameter at a time and repeat the same measurement window."))
	}
	return []string{assistantText(lang, "Все завершённые запросы получили 204. Для проверки периодических обрывов повторите ту же серию в часы нагрузки.", "All completed requests returned 204. To check for intermittent outages, repeat this window during peak usage.")}
}

// Compare like-sized, complete windows. A lower median alone can be misleading
// when the slower requests timed out and disappeared from the successful set.
func measurementVerdict(before, after measurementStats, count int, lang string) string {
	if before.attempts != count || after.attempts != count {
		return assistantText(lang, "Часть попыток отсутствует. Повторите полную серию для оценки эффекта.", "Some attempts are missing. Repeat the full window to assess the change.")
	}
	if before.fail != after.fail {
		if after.fail < before.fail {
			return assistantText(lang, "В повторной серии больше запросов дошли до ответа 204.", "More requests returned 204 in the repeat window.")
		}
		return assistantText(lang, "В повторной серии меньше запросов дошли до ответа 204.", "Fewer requests returned 204 in the repeat window.")
	}
	if after.success > 0 && after.median < before.median && after.max <= before.max {
		return assistantText(lang, "В повторной серии типичный запрос завершался быстрее при той же доле успешных запросов.", "The typical request finished faster in the repeat window at the same success rate.")
	}
	if after.success > 0 && after.median > before.median && after.max >= before.max {
		return assistantText(lang, "В повторной серии типичный запрос завершался медленнее при той же доле успешных запросов.", "The typical request finished more slowly in the repeat window at the same success rate.")
	}
	return ""
}
