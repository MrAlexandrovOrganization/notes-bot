package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"os/exec"
	"strings"
	"time"

	"notes-bot/internal/diarytext"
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

func digest(text string) string { return diarytext.Digest(text) }

func candidates(date, text string) []review.Fragment {
	var out []review.Fragment
	hash := digest(text)
	for _, p := range diarytext.Paragraphs(text) {
		out = append(out, review.Fragment{Date: date, NoteHash: hash, Hash: digest(p.Text), Start: p.Start, End: p.End})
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
