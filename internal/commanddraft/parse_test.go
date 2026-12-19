package commanddraft

import (
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	now := time.Date(2026, 12, 31, 20, 55, 0, 0, time.UTC).In(time.FixedZone("MSK", 3*3600))
	const today, tomorrow = "2026-12-31", "2027-01-01"
	for text, want := range map[string]Draft{
		"Напомни завтра в 9.30 забрать заказ.":            {"", "reminder", "забрать заказ.", tomorrow, "09:30"},
		"Напомни проверить версию 3.14":                   {"", "reminder", "проверить версию 3.14", today, ""},
		"Создай задачу на завтра купить хлеб":             {"", "task", "купить хлеб", tomorrow, ""},
		"Напомни завтра в 09:30 забрать заказ":            {"", "reminder", "забрать заказ", tomorrow, "09:30"},
		"Напомни мне через 10 минут выключить чайник":     {"", "reminder", "выключить чайник", tomorrow, "00:05"},
		"Напомни сегодня позвонить":                       {"", "reminder", "позвонить", today, ""},
		"Поставь уведомление на сегодня в 9:30 позвонить": {"", "reminder", "позвонить", today, "09:30"},
		"Добавь задачу в 9:30 позвонить":                  {"", "task", "в 9:30 позвонить", today, ""},
		"Задача: Купить Молоко завтра":                    {"", "task", "Купить Молоко", tomorrow, ""},
	} {
		if got := Parse(text, now); got != want {
			t.Errorf("%q: got %+v, want %+v", text, got, want)
		}
	}
	for _, text := range []string{"Не создавай задачу", "Напомни в 25:61 позвонить", "Привет", "", "Напомни завтра через 20 минут выйти", "Создай задачу и напомни про неё", "Напомни не звонить", "Напомни в 10:30 в 13:15 выйти", "Напомни завтра сегодня выйти"} {
		if got := Parse(text, now); got.Kind != "unknown" {
			t.Errorf("%q: unexpected draft %+v", text, got)
		}
	}
}
