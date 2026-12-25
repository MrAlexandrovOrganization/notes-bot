package diarytext

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// PlaceStat describes visits on other dates, relative to the day being edited.
type PlaceStat struct {
	Label                            string
	Visits, NearestDays, SameWeekday int
}

var placeWords = regexp.MustCompile(`[\pL\pM\pN]+`)

func placeKey(s string) string { return strings.Join(strings.Fields(fold(s)), " ") }

// Match whole names, including the common case endings of a Russian city or
// venue. Never turn a substring (e.g. "зал" in "вокзал") into a match.
func placeForms(name string) []string {
	words := placeWords.FindAllString(name, -1)
	if len(words) == 0 {
		return nil
	}
	last := words[len(words)-1]
	prefix := strings.Join(words[:len(words)-1], " ")
	if prefix != "" {
		prefix += " "
	}
	variants := []string{last}
	if r, _ := utf8.DecodeLastRuneInString(last); unicode.Is(unicode.Cyrillic, r) && utf8.RuneCountInString(last) >= 3 {
		variants = nameForms(last)
	}
	for i := range variants {
		variants[i] = prefix + variants[i]
	}
	// Common adjective + noun names like "Зелёный парк".
	if len(words) == 2 && (strings.HasSuffix(words[0], "ый") || strings.HasSuffix(words[0], "ой")) {
		stem := strings.TrimSuffix(strings.TrimSuffix(words[0], "ый"), "ой")
		variants = append(variants, stem+"ом "+last+"е", stem+"ого "+last+"а")
	}
	return variants
}

// RankPlaces keeps confirmed names ahead of unconfirmed text extractions.
// History is newest edit first, so spelling comes from the user's latest choice.
func RankPlaces(text string, extracted []string, history []PlaceStat) []string {
	if len(history) == 0 {
		return extracted
	}
	known := make(map[string]PlaceStat, len(history))
	for _, p := range history {
		key := placeKey(p.Label)
		if prior, ok := known[key]; ok {
			p.Label = prior.Label
			p.Visits += prior.Visits
			p.NearestDays = min(p.NearestDays, prior.NearestDays)
			p.SameWeekday += prior.SameWeekday
		}
		known[key] = p
	}
	tokens := " " + strings.Join(placeWords.FindAllString(fold(text), -1), " ") + " "
	hints := make(map[string]bool, len(extracted))
	for _, s := range extracted {
		hints[placeKey(s)] = true
	}
	covered := make(map[string]bool)
	type ranked struct {
		key, label string
		match      int
		score      float64
	}
	places := make([]ranked, 0, len(known))
	for key, p := range known {
		// A direct mention or a rule such as "в офисе" -> "Работа" has
		// priority over popularity. A nearby visit matters even during backfill.
		match := 0
		if hints[key] {
			match = 1
		}
		for _, form := range placeForms(key) {
			if strings.Contains(tokens, " "+form+" ") {
				match = 2
			}
			covered[form] = true
		}
		covered[key] = true
		// Dampen frequent routines. The proximity bonus halves after a week.
		frequency := math.Log1p(float64(p.Visits)) + 0.5*math.Log1p(float64(p.SameWeekday))
		score := frequency + 2/(1+float64(p.NearestDays)/7)
		places = append(places, ranked{key, p.Label, match, score})
	}
	slices.SortFunc(places, func(a, b ranked) int {
		if c := cmp.Compare(b.match, a.match); c != 0 {
			return c
		}
		if c := cmp.Compare(b.score, a.score); c != 0 {
			return c
		}
		return cmp.Compare(a.key, b.key)
	})
	// The day editor filters the full list locally as the user types.
	const limit = 512
	options := make([]string, 0, min(limit, len(places))+len(hints))
	for _, p := range places[:min(limit, len(places))] {
		options = append(options, p.label)
	}
	for _, s := range extracted {
		key := placeKey(s)
		if !covered[key] {
			options = append(options, s)
			covered[key] = true
		}
	}
	return options
}
