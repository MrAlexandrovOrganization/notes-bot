package resources

import "fmt"

const (
	HomeReviewList          = "📍 Проверка GPS"
	HomeReviewEmpty         = "Эпизодов для проверки пока нет."
	HomeReviewUnavailable   = "Не удалось открыть проверку GPS. Попробуй чуть позже."
	HomeReviewStale         = "Ответ уже изменился. Открой актуальную карточку эпизода."
	HomeReviewSaved         = "Ответ сохранён. Точки участка пересчитаны."
	HomeReviewInvalidTime   = "Не удалось принять время. Введи часы и минуты или дату и время по образцу из запроса."
	HomeReviewOutsidePeriod = "Это время вне доступного участка маршрута. Проверь дату и время."
	HomeReviewNoMap         = "Фрагмент маршрута для этого эпизода недоступен."
	HomeReviewMapLegend     = "Круг показывает границу дома. Линия соединяет GPS-точки по времени."
	HomeReviewYes           = "Да, вышел"
	HomeReviewNo            = "Нет, был дома"
	HomeReviewChangeTime    = "Изменить время"
	HomeReviewReset         = "Вернуть на проверку"
	HomeReviewOpen          = "Открыть эпизод"
	HomeReviewFirstPage     = "К новым"
	HomeReviewNextPage      = "Более ранние →"
)

func HomeReviewDecision(decision string) string {
	switch decision {
	case "home":
		return "Был дома"
	case "away":
		return "Вышел из дома"
	default:
		return "На проверке"
	}
}

func HomeReviewCaption(at, through, decision, exit, answeredThrough string) string {
	heading := "Проверка GPS"
	if decision == "pending" {
		heading = "Ты вышел из дома около " + at + "?"
	}
	text := fmt.Sprintf("%s\n\nУчасток %s — %s\n%s", heading, at, through, HomeReviewDecision(decision))
	if exit != "" {
		text += " · " + exit
	}
	if answeredThrough != "" {
		text += "\nОтвет учтён до " + answeredThrough + "."
	}
	return text
}

func HomeReviewTimePrompt(date, earliest, latest string) string {
	return fmt.Sprintf("Ответь на это сообщение со временем выхода. Время в часовом поясе Notes.\n\nДля %s введи ЧЧ:ММ. Для другой даты укажи ДД.ММ.ГГГГ ЧЧ:ММ. При необходимости добавь секунды.\nДоступный интервал %s — %s.", date, earliest, latest)
}
