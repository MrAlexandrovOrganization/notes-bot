package commanddraft

import (
	"reflect"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	now := time.Date(2026, 12, 31, 20, 55, 0, 0, time.UTC).In(time.FixedZone("MSK", 3*3600))
	linked := true
	const today, tomorrow = "2026-12-31", "2027-01-01"
	for text, want := range map[string]Draft{
		"Напомни завтра в 9.30 забрать заказ.":            {Kind: "reminder", CreateTask: &linked, Title: "забрать заказ.", Date: tomorrow, Time: "09:30"},
		"Напомни проверить версию 3.14":                   {Kind: "reminder", CreateTask: &linked, Title: "проверить версию 3.14", Date: today, Time: ""},
		"Создай задачу на завтра купить хлеб":             {Kind: "task", Title: "купить хлеб", Date: tomorrow, Time: ""},
		"Напомни завтра в 09:30 забрать заказ":            {Kind: "reminder", CreateTask: &linked, Title: "забрать заказ", Date: tomorrow, Time: "09:30"},
		"Напомни мне через 10 минут выключить чайник":     {Kind: "reminder", CreateTask: &linked, Title: "выключить чайник", Date: tomorrow, Time: "00:05"},
		"Напомни сегодня позвонить":                       {Kind: "reminder", CreateTask: &linked, Title: "позвонить", Date: today, Time: ""},
		"Поставь уведомление на сегодня в 9:30 позвонить": {Kind: "reminder", CreateTask: &linked, Title: "позвонить", Date: today, Time: "09:30"},
		"Добавь задачу в 9:30 позвонить":                  {Kind: "task", Title: "в 9:30 позвонить", Date: today, Time: ""},
		"Задача: Купить Молоко завтра":                    {Kind: "task", Title: "Купить Молоко", Date: tomorrow, Time: ""},
	} {
		if got := Parse(text, now, 0); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %+v, want %+v", text, got, want)
		}
	}
	for _, text := range []string{"Не создавай задачу", "Напомни в 25:61 позвонить", "Привет", "", "Напомни завтра через 20 минут выйти", "Создай задачу и напомни про неё", "Напомни не звонить", "Напомни в 10:30 в 13:15 выйти", "Напомни завтра сегодня выйти"} {
		if got := Parse(text, now, 0); got.Kind != "unknown" {
			t.Errorf("%q: unexpected draft %+v", text, got)
		}
	}
}

func TestParseBeforeDayStart(t *testing.T) {
	now := time.Date(2027, 1, 1, 4, 0, 0, 0, time.FixedZone("MSK", 3*3600))
	for _, tc := range []struct {
		text, kind, date, clock string
	}{
		{"Создай задачу купить молоко", "task", "2026-12-31", ""},
		{"Создай задачу на сегодня купить молоко", "task", "2026-12-31", ""},
		{"Создай задачу купить молоко на завтра.", "task", "2027-01-01", ""},
		{"Напомни завтра в 09:30 забрать заказ", "reminder", "2027-01-01", "09:30"},
		{"Напомни в 05:00 забрать заказ", "reminder", "2027-01-01", "05:00"},
		{"Напомни через 30 минут позвонить", "reminder", "2027-01-01", "04:30"},
		{"Закрой задачу про молоко на завтра", "complete_task", "2027-01-01", ""},
		{"Я купил молоко", "complete_task", "2026-12-31", ""},
	} {
		got := Parse(tc.text, now, 7)
		if got.Kind != tc.kind || got.Date != tc.date || got.Time != tc.clock {
			t.Errorf("%q => %+v, want %s %s %s", tc.text, got, tc.kind, tc.date, tc.clock)
		}
	}
	if got := Parse("Задача на завтра купить хлеб", now, 4); got.Date != "2027-01-02" {
		t.Errorf("custom day start: %+v", got)
	}
}

func TestParseCompletion(t *testing.T) {
	now := time.Date(2026, 12, 31, 20, 55, 0, 0, time.UTC).In(time.FixedZone("MSK", 3*3600))
	for text, expected := range map[string]struct{ query, day string }{
		"Закрой задачу":                                          {"", "2026-12-31"},
		"Отметь покупку молока выполненной":                      {"покупку молока", "2026-12-31"},
		"Отметь задачу скинуть денег маме выделенной":            {"скинуть денег маме", "2026-12-31"},
		"Отметь выполненной задачу «Купить хлеб».":               {"Купить хлеб", "2026-12-31"},
		"Закрыть задачу за вчера позвонить маме":                 {"позвонить маме", "2026-12-30"},
		"Закрой задачу про молоко на завтра":                     {"молоко", "2027-01-01"},
		"Заверши сегодня задачу проверить счёт":                  {"проверить счёт", "2026-12-31"},
		"Отметь задачу за вчера купить продукты как выполненной": {"купить продукты", "2026-12-30"},
		"Вчерашнюю задачу отметь выполненной забрать заказ":      {"забрать заказ", "2026-12-30"},
	} {
		want := Draft{Recognizer: "rules-v2", Kind: "complete_task", Title: expected.query, Date: expected.day}
		if got := Parse(text, now, 0); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %+v, want %+v", text, got, want)
		}
	}
	for _, text := range []string{"Не закрывай задачу хлеб", "Не отмечай задачу как выполненную", "Не завершай задачу", "Не закрыть задачу хлеб", "Не закрой задачу молоко", "Отметь задачу не выполненной", "Отметь хлеб выделенной", "Заверши задачи про хлеб", "Закрой задачу хлеб и задачу сыр", "Закрой задачу хлеб и напомни про сыр", "Создай задачу купить сыр и закрой задачу молоко", "Закрой задачу сегодня за вчера проверить почту", "Отметь задачу купить хлеб", "Закрой задачу про паспорт?"} {
		if got := Parse(text, now, 0); got.Kind != "unknown" || got.Recognizer != "rules-v2" {
			t.Errorf("%q: unsafe draft %+v", text, got)
		}
	}
	for _, text := range []string{"Создай задачу закрыть счёт", "Напомни закрыть окно"} {
		if got := Parse(text, now, 0); got.Kind == "unknown" || got.Kind == "complete_task" {
			t.Errorf("%q: unexpected draft %+v", text, got)
		}
	}
}
