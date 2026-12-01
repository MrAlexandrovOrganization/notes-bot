package resources

import (
	"fmt"
	"time"

	"notes-bot/internal/taskactions"
	pb "notes-bot/proto/automation/v1"
)

const (
	AutomationMenu            = "⚡ Автоматизации"
	AutomationNew             = "➕ После изменения задачи"
	AutomationHistory         = "🕘 История выполнения"
	AutomationUnavailable     = "⏳ Автоматизации пока недоступны."
	AutomationList            = "⚡ Автоматизации\nПравила выполняют действия при следующем изменении выбранной задачи."
	AutomationChoose          = "Выбери задачу выбранного дня. Дату можно сменить в календаре Notes."
	AutomationNoTasks         = "На выбранную дату нет задач. Сначала добавь задачу или выбери другую дату."
	AutomationStatusPrompt    = "Какое изменение должно запустить автоматизацию?"
	AutomationCompleted       = "✅ Выполнена"
	AutomationPending         = "❓ Возвращена к выполнению"
	AutomationRejected        = "❌ Отклонена"
	AutomationTextPrompt      = "Какой текст прислать в уведомлении? До 500 символов."
	AutomationDelayPrompt     = "Сколько минут подождать перед действием? 0 — сразу, максимум 43200 минут (30 дней)."
	AutomationRepeatPrompt    = "Сколько раз запускать правило?"
	AutomationOnce            = "Один раз"
	AutomationRepeat          = "При каждом таком изменении"
	AutomationDeletePrompt    = "Удалить правило и отменить его ожидающие действия?"
	AutomationNoHistory       = "Правила пока не срабатывали."
	AutomationChanged         = "Задача изменилась. Выбери её заново."
	AutomationActionPrompt    = "Что сделать после изменения задачи?"
	AutomationNoActions       = "Укажи текст уведомления, название задачи или оба значения."
	AutomationNotify          = "Уведомить"
	AutomationCreateTask      = "Создать задачу"
	AutomationBoth            = "Уведомить и создать задачу"
	AutomationTaskTextPrompt  = "Как назвать задачу? До 500 символов в одной строке."
	AutomationCancelExecution = "Отменить действие"
	AutomationAlreadyStarted  = "Действие уже обработано или начало выполняться."
	CreateTaskEnabled         = "☑️ Создавать задачу"
	CreateTaskDisabled        = "⬜ Создавать задачу"
)

const (
	AutomationSetupReminder       = "Настроить автоматизацию"
	AutomationReminderMissing     = "Напоминание с созданием задачи недоступно."
	AutomationOncePerTask         = "Один раз для каждой созданной задачи"
	ReminderTaskCompletionError   = "Не удалось завершить задачу из напоминания."
	ReminderNoticePrefix          = "🔔 Напоминание: "
	AutomationNextStep            = "Настроить следующий шаг"
	AutomationParentMissing       = "Автоматизация с созданием задачи недоступна."
	AutomationOccurrencePrompt    = "День создания задачи"
	AutomationOccurrenceAny       = "Любой день"
	AutomationOccurrenceExact     = "Конкретная дата"
	AutomationOccurrenceDateLabel = "Дата создания задачи"
	AutomationDatePrompt          = "Введи дату создания задачи в формате ГГГГ-ММ-ДД."
)

func AutomationStatus(state int32) string {
	switch state {
	case 2:
		return "выполнена"
	case 3:
		return "отклонена"
	default:
		return "возвращена к выполнению"
	}
}
func AutomationReminderSource(title string) string {
	return fmt.Sprintf("Задача из напоминания «%s»", title)
}

func AutomationRuleSource(title string) string {
	return fmt.Sprintf("Задача «%s» из автоматизации", title)
}

func AutomationTaskSource(title, date string) string {
	return fmt.Sprintf("Задача «%s» (%s)", title, date)
}

func AutomationWeekdayLabel(weekday int32) string {
	labels := [...]string{"", "Понедельник", "Вторник", "Среда", "Четверг", "Пятница", "Суббота", "Воскресенье"}
	if weekday < 1 || int(weekday) >= len(labels) {
		return ""
	}
	return labels[weekday]
}

func AutomationOccurrenceLabel(occurrence *pb.TaskOccurrence) string {
	switch day := occurrence.GetDay().(type) {
	case *pb.TaskOccurrence_Date:
		if date, err := time.Parse(time.DateOnly, day.Date); err == nil {
			return date.Format("02.01.2006")
		}
	case *pb.TaskOccurrence_Weekday:
		return AutomationWeekdayLabel(int32(day.Weekday))
	}
	return AutomationOccurrenceAny
}

func AutomationConfirm(source string, state, minutes int32, notification, task, frequency, occurrence string) string {
	trigger := fmt.Sprintf("⚡ %s — %s", source, AutomationStatus(state))
	if occurrence != "" {
		trigger += "\n" + AutomationOccurrencePrompt + " — " + occurrence
	}
	actions := ""
	if notification != "" {
		actions += "\n" + AutomationNotify + " — " + notification
	}
	if task != "" {
		actions += "\n" + AutomationCreateTask + " — " + task
	}
	return fmt.Sprintf("%s\n\nОжидание — %d мин.%s\nПовторение — %s", trigger, minutes, actions, frequency)
}
func AutomationExecution(title string, state, kind string, attempts int32, due string) string {
	label := map[string]string{"pending": "запланировано", "sending": "выполняется", "sent": "выполнено", "expired": "срок истёк", "cancelled": "отменено"}[state]
	action := AutomationNotify
	if kind == taskactions.CreateTask {
		action = AutomationCreateTask
	}
	r := []rune(title)
	if len(r) > 40 {
		title = string(r[:40]) + "…"
	}
	return fmt.Sprintf("• %s · %s · %s — %s, попыток %d", due, title, action, label, attempts)
}
func AutomationNotice(text string) string {
	return "⚡ Напоминание после изменения задачи:\n\n" + text
}
