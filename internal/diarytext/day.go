package diarytext

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// The names are hints only. Keep all homonyms and never promote a mention to
// a meeting. Only directory entry names are needed, not the contents of cards.
type PeopleIndex map[string][]string

func fold(s string) string {
	return strings.ReplaceAll(strings.ToLower(norm.NFC.String(s)), "ё", "е")
}

func nameForms(first string) []string {
	forms := []string{first}
	stem := strings.TrimSuffix
	var base string
	var suffixes []string
	switch {
	case strings.HasSuffix(first, "ия"):
		base, suffixes = stem(first, "я"), []string{"и", "ю", "ей"}
	case strings.HasSuffix(first, "а"):
		base, suffixes = stem(first, "а"), []string{"ы", "и", "е", "у", "ой", "ей"}
	case strings.HasSuffix(first, "я"):
		base, suffixes = stem(first, "я"), []string{"и", "е", "ю", "ей"}
	case strings.HasSuffix(first, "й"):
		base, suffixes = stem(first, "й"), []string{"я", "ю", "ем", "е"}
	case strings.HasSuffix(first, "ь"):
		base, suffixes = stem(first, "ь"), []string{"я", "ю", "ем", "е", "и", "ью"}
	default:
		base, suffixes = first, []string{"а", "у", "ом", "е"}
	}
	for _, s := range suffixes {
		forms = append(forms, base+s)
	}
	return forms
}

// Directory filters card names using the same rules as manual answers.
func Directory(names []string) []string {
	result := make([]string, 0, len(names))
	for _, name := range names {
		name = norm.NFC.String(strings.TrimSpace(name))
		if name != "" && utf8.RuneCountInString(name) <= 120 && strings.IndexFunc(name, unicode.IsControl) < 0 {
			result = append(result, name)
		}
	}
	slices.Sort(result)
	return slices.Compact(result)
}

func IndexPeople(names []string) PeopleIndex {
	idx := make(PeopleIndex)
	for _, name := range Directory(names) {
		fields := strings.Fields(name)
		for _, form := range nameForms(fold(fields[0])) {
			idx[form] = append(idx[form], name)
		}
	}
	return idx
}

var (
	word          = regexp.MustCompile(`[\pL\pM]+(?:-[\pL\pM]+)*`)
	namedPlace    = regexp.MustCompile(`(?:^|[^\pL])(?i:в|во|из|на|до|через|около|возле|кафе|паб[ае]?|бар[ае]?|ресторан[ае]?|отел[еяь]|клуб[еа]?|парк[еа]?|город[еа]?|метро|станци[яию]|театр[ае]?|тц|трц)[ \t]+(?:[«"]([^»"\n]{2,70})[»"]|([\p{Lu}][\pL\pM-]{1,34}(?:[ \t]+[\p{Lu}][\pL\pM-]{1,34}){0,2}))`)
	regularPlaces = []struct {
		label string
		match *regexp.Regexp
	}{
		{"Работа", regexp.MustCompile(`(?i)(?:^|[^\pL])(?:на работ[еу]|с работы|в офисе?|из офиса)(?:$|[^\pL])`)},
		{"Спортзал", regexp.MustCompile(`(?i)(?:^|[^\pL])(?:в (?:спорт)?зале?|из (?:спорт)?зала|тренаж[её]рн(?:ом|ый) зал[е]?)(?:$|[^\pL])`)},
		{"Дом", regexp.MustCompile(`(?i)(?:^|[^\pL])(?:дома|домой|из дома)(?:$|[^\pL])`)},
	}
)

// Excerpt stays a literal substring so that opening the day can highlight it.
func Excerpt(text string, focus int) string {
	const size = 650
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	if focus < 0 || focus > len(text) {
		focus = 0
	}
	start := strings.LastIndexByte(text[:focus], '\n') + 1
	if focus-start > 600 {
		start = focus
		for i := 0; i < 120; i++ {
			_, n := utf8.DecodeLastRuneInString(text[:start])
			start -= n
		}
	}
	excerpt := strings.TrimSpace(text[start:])
	sizeLeft := size
	for pos := range excerpt {
		if sizeLeft == 0 {
			return excerpt[:pos]
		}
		sizeLeft--
	}
	return excerpt
}

type Hints struct {
	Values []string
	Focus  int
}

func (h *Hints) add(s string, pos int) {
	if len(h.Values) == 0 {
		h.Focus = pos
	}
	if len(h.Values) < 24 && !slices.ContainsFunc(h.Values, func(v string) bool { return strings.EqualFold(s, v) }) {
		h.Values = append(h.Values, s)
	}
}

func (idx PeopleIndex) People(text string) Hints {
	var hints Hints
	if len(idx) == 0 {
		return hints
	}
	for _, loc := range word.FindAllStringIndex(text, -1) {
		token := text[loc[0]:loc[1]]
		initial, _ := utf8.DecodeRuneInString(token)
		if !unicode.IsUpper(initial) {
			continue
		}
		for _, n := range idx[fold(token)] {
			hints.add(n, loc[0])
		}
		if len(hints.Values) >= 24 {
			break
		}
	}
	return hints
}

func (idx PeopleIndex) Places(text string) Hints {
	var hints Hints
	for _, p := range regularPlaces {
		if m := p.match.FindStringIndex(text); m != nil {
			hints.add(p.label, m[0])
		}
	}
	for _, match := range namedPlace.FindAllStringSubmatchIndex(text, 50) {
		i, j := match[2], match[3]
		if i < 0 {
			i, j = match[4], match[5]
		}
		candidate := norm.NFC.String(strings.TrimSpace(text[i:j]))
		if candidate == "" || len(idx[fold(strings.Fields(candidate)[0])]) > 0 || strings.IndexFunc(candidate, unicode.IsControl) >= 0 {
			continue
		}
		hints.add(candidate, i)
	}
	return hints
}
