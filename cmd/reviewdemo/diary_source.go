package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os/exec"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	review "notes-bot/internal/reviewdemo"
)

//go:embed read_diary.py
var diaryReader string

var errSource = errors.New("diary temporarily unavailable")

type loadDays func(context.Context, ...string) (map[string]string, error)

func serverDays(ctx context.Context, dates ...string) (map[string]string, error) {
	if len(dates) < 1 || len(dates) > 7 {
		return nil, errSource
	}
	for _, date := range dates {
		if _, err := time.Parse(time.DateOnly, date); err != nil {
			return nil, errSource
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	args := []string{"-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ClearAllForwardings=yes", "hostkey-russia", "python3", "-I", "-B", "-"}
	cmd := exec.CommandContext(ctx, "ssh", append(args, dates...)...)
	cmd.Stdin = strings.NewReader(diaryReader)
	raw, err := cmd.Output()
	var days map[string]string
	if err != nil || json.Unmarshal(raw, &days) != nil || len(days) != len(dates) {
		return nil, errSource
	}
	for _, day := range dates {
		if _, ok := days[day]; !ok {
			return nil, errSource
		}
	}
	return days, nil
}

func digest(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

var excluded = regexp.MustCompile("(?im)(^([[:blank:]]*([-+*>]|[0-9]+[.)] |---)|[[:blank:]]{4})|[#@`<>]|~~~|://|www[.]|\\[\\[|!\\[|\\]\\(|::|[[:digit:]]{7})")
var paragraphGap = regexp.MustCompile("\\n[ \\t]*\\n+")

// Prefer untagged prose, skip ambiguous duplicates, technical blocks and links.
func candidates(date, text string) []review.Fragment {
	var out []review.Fragment
	hash := digest(text)
	start := 0
	inFence := ""
	gaps := paragraphGap.FindAllStringIndex(text, -1)
	for _, gap := range append(gaps, []int{len(text), len(text)}) {
		block := text[start:gap[0]]
		offset := start
		start = gap[1]
		fenced := inFence != ""
		for line := range strings.SplitSeq(block, "\n") {
			line = strings.TrimSpace(line)
			if inFence != "" {
				if strings.HasPrefix(line, inFence) {
					inFence = ""
				}
			} else if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
				inFence = line[:3]
				fenced = true
			}
		}
		p := strings.TrimSpace(block)
		length := utf8.RuneCountInString(p)
		if fenced || length < 35 || length > 800 || excluded.MatchString(block) || strings.Count(text, p) != 1 {
			continue
		}
		pos := offset + strings.Index(block, p)
		out = append(out, review.Fragment{Date: date, NoteHash: hash, Hash: digest(p), Start: pos, End: pos + len(p)})
	}
	return out
}

func selectSample(ctx context.Context, read loadDays, now time.Time) ([]review.Fragment, error) {
	var dates []string
	for i := 1; i <= 7; i++ {
		dates = append(dates, now.AddDate(0, 0, -i).Format(time.DateOnly))
	}
	days, err := read(ctx, dates...)
	if err != nil {
		return nil, err
	}
	var pool []review.Fragment
	for _, date := range dates {
		pool = append(pool, candidates(date, days[date])...)
	}
	rand.Shuffle(len(pool), func(i, j int) { pool[i], pool[j] = pool[j], pool[i] })
	seen := map[string]bool{}
	var sample []review.Fragment
	for _, f := range pool {
		if seen[f.Hash] {
			continue
		}
		seen[f.Hash] = true
		sample = append(sample, f)
		if len(sample) == 10 {
			break
		}
	}
	if len(sample) == 0 {
		return nil, errors.New("no untagged diary fragments")
	}
	return sample, nil
}
