package tgkeyboards

import (
	"context"
	"fmt"
	"notes-bot/internal/telemetry"
	"time"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

var monthNames = map[int]string{
	1: "Январь", 2: "Февраль", 3: "Март", 4: "Апрель",
	5: "Май", 6: "Июнь", 7: "Июль", 8: "Август",
	9: "Сентябрь", 10: "Октябрь", 11: "Ноябрь", 12: "Декабрь",
}

// MonthName returns the Russian month name for the given month number.
func MonthName(month int) string {
	return monthNames[month]
}

// Calendar builds the main calendar keyboard for date selection.
// existingDates is a set of dates in DD-MMM-YYYY format that have notes.
func Calendar(ctx context.Context, year, month int, activeDate string, existingDates map[string]bool) telego.InlineKeyboardMarkup {
	return dateCalendar(ctx, year, month, activeDate, existingDates, calendarLinks{
		previous: "cal:prev", next: "cal:next", selectDay: "cal:select:",
		today: "cal:today", back: "cal:back", noop: "cal:noop",
	})
}

func AutomationCalendar(ctx context.Context, month time.Time, selected, today string) *telego.InlineKeyboardMarkup {
	const monthLayout = "2006-01"
	month = time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	keyboard := dateCalendar(ctx, month.Year(), int(month.Month()), selected, nil, calendarLinks{
		previous:  "automation:calendar:" + month.AddDate(0, -1, 0).Format(monthLayout),
		next:      "automation:calendar:" + month.AddDate(0, 1, 0).Format(monthLayout),
		selectDay: "automation:day:", today: "automation:day:" + today,
		back: "automation:day:" + selected, noop: "automation:noop",
	})
	return &keyboard
}

type calendarLinks struct {
	previous, next, selectDay, today, back, noop string
}

func dateCalendar(ctx context.Context, year, month int, activeDate string, existingDates map[string]bool, links calendarLinks) telego.InlineKeyboardMarkup {
	_, span := telemetry.StartSpan(ctx)
	defer span.End()

	var rows [][]telego.InlineKeyboardButton

	// Header row: prev / month+year / next
	rows = append(rows, tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("◀").WithCallbackData(links.previous),
		tu.InlineKeyboardButton(fmt.Sprintf("◀ %s %d ▶", monthNames[month], year)).WithCallbackData(links.noop),
		tu.InlineKeyboardButton("▶").WithCallbackData(links.next),
	))

	// Weekday headers
	rows = append(rows, tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("Пн").WithCallbackData(links.noop),
		tu.InlineKeyboardButton("Вт").WithCallbackData(links.noop),
		tu.InlineKeyboardButton("Ср").WithCallbackData(links.noop),
		tu.InlineKeyboardButton("Чт").WithCallbackData(links.noop),
		tu.InlineKeyboardButton("Пт").WithCallbackData(links.noop),
		tu.InlineKeyboardButton("Сб").WithCallbackData(links.noop),
		tu.InlineKeyboardButton("Вс").WithCallbackData(links.noop),
	))

	// Day cells
	firstDay := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, time.UTC)
	// Monday-based weekday offset
	startOffset := int(firstDay.Weekday()+6) % 7
	daysInMonth := time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day()

	day := 1
	for row := 0; row < 6 && day <= daysInMonth; row++ {
		var weekRow []telego.InlineKeyboardButton
		for col := 0; col < 7; col++ {
			if (row == 0 && col < startOffset) || day > daysInMonth {
				weekRow = append(weekRow, tu.InlineKeyboardButton(" ").WithCallbackData(links.noop))
			} else {
				dateStr := fmt.Sprintf("%02d-%s-%d", day, time.Month(month).String()[:3], year)
				label := fmt.Sprintf("%d", day)
				if dateStr == activeDate {
					label = fmt.Sprintf("[%d]", day)
				} else if existingDates[dateStr] {
					label = fmt.Sprintf("*%d*", day)
				}
				weekRow = append(weekRow, tu.InlineKeyboardButton(label).WithCallbackData(links.selectDay+dateStr))
				day++
			}
		}
		rows = append(rows, weekRow)
		if day > daysInMonth {
			break
		}
	}

	rows = append(rows, tu.InlineKeyboardRow(
		tu.InlineKeyboardButton("📅 Сегодня").WithCallbackData(links.today),
		tu.InlineKeyboardButton("◀ Назад").WithCallbackData(links.back),
	))

	return *tu.InlineKeyboard(rows...)
}
