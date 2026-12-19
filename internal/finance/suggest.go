package finance

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	secret = regexp.MustCompile(`(?i)код|парол|никому|не сообщ|не передава|подтверд|подтвержд|вход(?:а|е|у|ом)?(?:$|[^\pL])|авторизац|секрет|одноразов|password|passcode|code|otp|login|sign[ -]?in|token|cvv|cvc|верификац|verification|https?://|(?:^|[^\pL])(?:pin|пин)(?:$|[^\pL])|(?:\d[ -]?){13}|^\d[\d -]{2,}$`)
	rubles = regexp.MustCompile(`(?i)(?:^|[^0-9.,])([0-9]{1,3}(?: [0-9]{3})+|[0-9]+)(?:[.,]([0-9]{1,2}))? *(?:₽|руб|rub|р\.)`)
)

func normalize(text string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, text)), " "))
}

// Defense in depth. The phone should only forward selected banking apps.
func sensitive(text string) bool { return secret.MatchString(normalize(text)) }

func suggest(body string) (string, int64) {
	text := normalize(body)
	m := rubles.FindStringSubmatchIndex(text)
	if m == nil {
		return "unknown", 0
	}
	prefix := strings.TrimRight(text[:m[2]], " :–—-")
	if strings.HasSuffix(prefix, "баланс") || strings.HasSuffix(prefix, "остаток") || strings.HasSuffix(prefix, "доступно") {
		return "unknown", 0
	}
	whole, err := strconv.ParseInt(strings.ReplaceAll(text[m[2]:m[3]], " ", ""), 10, 64)
	if err != nil || whole > maxKopecks/100 {
		return "unknown", 0
	}
	amount := whole * 100
	if m[4] >= 0 {
		frac := text[m[4]:m[5]]
		n, _ := strconv.ParseInt((frac + "0")[:2], 10, 64)
		amount += n
	}
	if amount == 0 {
		return "unknown", 0
	}
	for _, rule := range []struct {
		kind  string
		words []string
	}{
		{"unknown", []string{"отказ", "отмен", "не прош", "недостаточно", "не выполн", "не соверш", "не удалось", "кэшбэк", "скидк"}},
		{"refund", []string{"возврат", "вернули", "возвращен", "возвращён"}},
		{"transfer", []string{"перевод", "перевели", "перевёл", "перевел", "сбп"}},
		{"income", []string{"зачисл", "поступл", "пополн", "зарплат"}},
		{"expense", []string{"покупк", "оплат", "списан", "списал", "снятие"}},
	} {
		for _, word := range rule.words {
			if strings.Contains(text, word) {
				return rule.kind, amount
			}
		}
	}
	return "unknown", amount
}
