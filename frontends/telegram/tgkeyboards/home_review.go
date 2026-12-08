package tgkeyboards

import (
	"fmt"
	"strconv"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"

	"notes-bot/frontends/telegram/resources"
	"notes-bot/internal/timeutil"
	loc "notes-bot/proto/location/v1"
)

func HomeReviewEpisodes(episodes []*loc.HomeReviewEpisode, beforeID, nextBeforeID int64, timezoneOffset int) *telego.InlineKeyboardMarkup {
	rows := make([][]telego.InlineKeyboardButton, 0, len(episodes)+1)
	for _, e := range episodes {
		if e.GetId() <= 0 || e.GetStartedAt() == nil {
			continue
		}
		label := timeutil.FormatLocalTime(e.GetStartedAt().AsTime(), timezoneOffset) + " · " + resources.HomeReviewDecision(e.GetDecision())
		rows = append(rows, tu.InlineKeyboardRow(tu.InlineKeyboardButton(label).WithCallbackData("gps:open:"+strconv.FormatInt(e.GetId(), 10))))
	}
	var pages []telego.InlineKeyboardButton
	if beforeID > 0 {
		pages = append(pages, tu.InlineKeyboardButton(resources.HomeReviewFirstPage).WithCallbackData("gps:list:0"))
	}
	if nextBeforeID > 0 && (beforeID == 0 || nextBeforeID < beforeID) {
		pages = append(pages, tu.InlineKeyboardButton(resources.HomeReviewNextPage).WithCallbackData("gps:list:"+strconv.FormatInt(nextBeforeID, 10)))
	}
	if len(pages) > 0 {
		rows = append(rows, pages)
	}
	if len(rows) == 0 {
		return nil
	}
	return tu.InlineKeyboard(rows...)
}

func HomeReviewEpisode(e *loc.HomeReviewEpisode) *telego.InlineKeyboardMarkup {
	button := func(label, action string) telego.InlineKeyboardButton {
		return tu.InlineKeyboardButton(label).WithCallbackData(fmt.Sprintf("gps:%s:%d:%d", action, e.GetId(), e.GetRevision()))
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(button(resources.HomeReviewYes, "away"), button(resources.HomeReviewNo, "home")),
		tu.InlineKeyboardRow(button(resources.HomeReviewChangeTime, "time")),
	}
	if e.GetDecision() == "home" || e.GetDecision() == "away" {
		rows = append(rows, tu.InlineKeyboardRow(button(resources.HomeReviewReset, "pending")))
	}
	rows = append(rows, tu.InlineKeyboardRow(tu.InlineKeyboardButton(resources.HomeReviewList).WithCallbackData("gps:list:0")))
	return tu.InlineKeyboard(rows...)
}

func OpenHomeReviewEpisode(id int64) *telego.InlineKeyboardMarkup {
	return tu.InlineKeyboard(tu.InlineKeyboardRow(
		tu.InlineKeyboardButton(resources.HomeReviewOpen).WithCallbackData("gps:open:" + strconv.FormatInt(id, 10)),
	))
}
