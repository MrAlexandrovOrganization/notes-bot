package views

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"notes-bot/internal/finance"
)

func TestNotificationJournalFilters(t *testing.T) {
	entries := []finance.Event{
		{Channel: "sms", Source: "Bank", Sender: "BANK-A", Category: "delivery", Body: "Посылка прибыла", At: time.Date(2026, 1, 31, 21, 0, 0, 0, time.UTC), PossibleDuplicate: true},
		{Channel: "push", Source: "Bank", Category: "finance", Body: "Только в финансах", Title: "<script>alert(1)</script>", Subtitle: "Покупка", BundleID: "test.app"},
	}
	var page strings.Builder
	require.NoError(t, Inbox(entries, "test", "Bank", "2026-02", "sms", "delivery", 1).Render(t.Context(), &page))
	html := page.String()
	for _, part := range []string{"Посылка прибыла", "BANK-A", "01.02.2026", "Возможный дубль", `name="return_to" value="/inbox"`, `name="filter_channel" value="sms"`, `name="filter_category" value="delivery"`, `action="/finance/category"`, `action="/finance/delete"`} {
		require.Contains(t, html, part)
	}
	require.NotContains(t, html, "Только в финансах")
	require.NotContains(t, html, `action="/finance/label"`)
	page.Reset()
	require.NoError(t, Inbox(entries, "test", "", "", "", "", 1).Render(t.Context(), &page))
	require.Contains(t, page.String(), "&lt;script&gt;")
	require.Contains(t, page.String(), "test.app")
	require.Contains(t, page.String(), "Покупка")
	require.Contains(t, page.String(), `action="/finance/label"`)
}

func TestFinanceSummaryAndLegacy(t *testing.T) {
	entries := []finance.Event{
		{Category: "delivery", Confirmed: true, Kind: "expense", Kopecks: 222, Source: "Доставка"},
		{Category: "other", Confirmed: true, Kind: "income", Kopecks: 333},
		{Kind: "expense", Confirmed: true, Kopecks: 10000},
		{Kind: "refund", Category: "finance", Confirmed: true, Kopecks: 250},
		{Kind: "expense", Category: "finance", Kopecks: 34000},
		{Kind: "transfer", Category: "finance", Confirmed: true, Kopecks: 14500},
	}
	data := summarizeFinance(entries, inboxFilters{Path: "/finance"})
	require.Len(t, data.Rows, 4)
	require.NotContains(t, data.Sources, "Доставка")
	require.Equal(t, "97,50 ₽", financeDisplay(data.Expenses-data.Refunds))
	require.Zero(t, data.Income)
	require.Equal(t, int64(14500), data.Transfers)
	require.Equal(t, 1, data.Pending)
}

func TestInboxPaginationKeepsFilters(t *testing.T) {
	entries := make([]finance.Event, financePageSize+1)
	for i := range entries {
		entries[i] = finance.Event{Channel: "push", Category: "other", Source: "A & B"}
	}
	entries[financePageSize].Body = "Последнее уведомление"
	var page strings.Builder
	require.NoError(t, Inbox(entries, "test", "A & B", "", "push", "other", 2).Render(t.Context(), &page))
	require.Contains(t, page.String(), "Последнее уведомление")
	require.Equal(t, 1, strings.Count(page.String(), "<article"))
	require.Contains(t, page.String(), "/inbox?category=other&amp;channel=push&amp;month=&amp;page=1&amp;source=A+%26+B")
}
