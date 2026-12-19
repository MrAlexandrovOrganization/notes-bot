package finance

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type Input struct {
	Channel    string `json:"channel"`
	Source     string `json:"source"`
	BundleID   string `json:"bundle_id"`
	Title      string `json:"title"`
	Subtitle   string `json:"subtitle"`
	Sender     string `json:"sender"`
	Body       string `json:"body"`
	ReceivedAt string `json:"received_at"`
}

var (
	bundlePattern   = regexp.MustCompile(`^[a-zA-Z0-9-]+(?:\.[a-zA-Z0-9-]+)*$`)
	phonePattern    = regexp.MustCompile(`^\+?[0-9() .-]+$`)
	shortSender     = regexp.MustCompile(`^[0-9]{1,6}$`)
	deliveryPattern = regexp.MustCompile(`достав|курьер|заказ|пункт выдачи|посылк|отправлени|пвз|delivery|pickup`)
	moneyPattern    = regexp.MustCompile(`оплат|покупк|перевод|зачисл|сбп|баланс|пополн|списан|возврат|плат[её]ж`)
)

// Numeric sender IDs (for example 900) are service names. Avoid keeping full
// phone numbers, and never treat a card-length number as a sender ID.
func maskSender(text string) string {
	if !phonePattern.MatchString(text) {
		return text
	}
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, text)
	if len(digits) >= 7 && len(digits) <= 12 {
		return "•••" + digits[len(digits)-4:]
	}
	if len(digits) > 12 {
		return digits
	}
	return text
}

func (in Input) event() (Event, error) {
	e := Event{Channel: strings.TrimSpace(in.Channel), Source: strings.TrimSpace(in.Source), BundleID: strings.TrimSpace(in.BundleID),
		Title: strings.TrimSpace(in.Title), Subtitle: strings.TrimSpace(in.Subtitle), Sender: strings.TrimSpace(in.Sender), Body: strings.TrimSpace(in.Body)}
	if e.Channel == "" {
		e.Channel = "legacy"
	}
	if in.ReceivedAt != "" {
		at, err := time.Parse(time.RFC3339, in.ReceivedAt)
		if err != nil || at.IsZero() || at.UTC().Year() < 1 || at.UTC().Year() > 9999 {
			return Event{}, ErrInvalid
		}
		e.At = at.UTC()
	}
	for _, field := range []struct {
		text  string
		max   int
		smsID bool
	}{
		{e.Source, 128, e.Channel == "sms"}, {e.Sender, 128, e.Channel == "sms"}, {e.BundleID, 255, false},
		{e.Title, 512, false}, {e.Subtitle, 512, false}, {e.Body, 2048, false},
	} {
		text := field.text
		if len(text) > field.max || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
			return Event{}, ErrInvalid
		}
		if field.smsID {
			if shortSender.MatchString(text) {
				continue
			}
			text = maskSender(text)
		}
		if sensitive(text) {
			return Event{}, ErrSensitive
		}
	}
	if strings.ContainsAny(e.Source+e.Sender, "\r\n") || e.BundleID != "" && !bundlePattern.MatchString(e.BundleID) {
		return Event{}, ErrInvalid
	}
	switch e.Channel {
	case "push":
		if e.Source == "" {
			e.Source = e.BundleID
		}
		if e.Sender != "" || e.Title == "" && e.Subtitle == "" && e.Body == "" {
			return Event{}, ErrInvalid
		}
	case "sms":
		if e.Sender == "" {
			e.Sender = e.Source
		}
		e.Sender = maskSender(e.Sender)
		e.Source = e.Sender
		if e.Body == "" || e.BundleID != "" {
			return Event{}, ErrInvalid
		}
	case "legacy":
		if e.Body == "" || e.Sender != "" || e.BundleID != "" {
			return Event{}, ErrInvalid
		}
	default:
		return Event{}, ErrInvalid
	}
	if e.Source == "" {
		return Event{}, ErrInvalid
	}
	text := strings.Join([]string{e.Title, e.Subtitle, e.Body}, " ")
	e.Kind, e.Kopecks = suggest(text)
	e.Category = "finance"
	if e.Channel != "legacy" {
		e.Category = categoryFor(text, e.Kind, e.Kopecks)
	}
	return e, nil
}

func categoryFor(text, kind string, amount int64) string {
	text = normalize(text)
	if kind != "unknown" && kind != "ignore" {
		return "finance"
	}
	if deliveryPattern.MatchString(text) {
		return "delivery"
	}
	if amount > 0 || moneyPattern.MatchString(text) {
		return "finance"
	}
	return "other"
}

// Events are sorted newest first. For each amount, compare each channel with
// the nearest event in the other channels in both directions. No events merge.
func markDuplicates(events []Event) {
	type key struct {
		amount  int64
		channel string
	}
	for _, step := range []int{1, -1} {
		seen := make(map[key]time.Time)
		start := 0
		if step < 0 {
			start = len(events) - 1
		}
		for i := start; i >= 0 && i < len(events); i += step {
			e := &events[i]
			if e.Kopecks == 0 {
				continue
			}
			for _, channel := range []string{"push", "sms", "legacy"} {
				if channel == e.Channel {
					continue
				}
				if at, ok := seen[key{e.Kopecks, channel}]; ok && e.At.Sub(at).Abs() <= 2*time.Minute {
					e.PossibleDuplicate = true
				}
			}
			seen[key{e.Kopecks, e.Channel}] = e.At
		}
	}
}
