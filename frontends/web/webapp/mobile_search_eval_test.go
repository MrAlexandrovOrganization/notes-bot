package webapp

import (
	"encoding/json"
	"math"
	"net/url"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
)

// These are frozen, synthetic candidate lists, not model output. Each
// retriever supplies its own ordering. Labels are graded 2 (direct), 1
// (related), 0 (unrelated). Repeat entries represent separate chunks.
func TestMobileSearchEvaluation(t *testing.T) {
	notes := map[string]string{
		"A": "Ремонт велосипеда", "B": "Велопрогулка у реки", "C": "Велосипед",
		"D": "Обед в кафе", "E": "Поездка в горы", "F": "Покупки",
		"G": "Маршрут к вершине", "H": "Паспорт", "I": "Фото на паспорт",
	}
	candidates := func(list string) []*clients.SearchHit {
		out := []*clients.SearchHit{}
		for i, key := range list {
			id := string(key)
			out = append(out, &clients.SearchHit{NoteID: int64(key), Relpath: id + ".md", Name: notes[id], Snippet: notes[id], Score: 0.83 - 0.09*float64(i)})
		}
		return out
	}
	cases := []struct {
		kind, query, find, dense string
		grades                   map[string]int
	}{
		{"title", "велосипед", "ACB", "ABC", map[string]int{"C": 2, "A": 1}},
		{"morphology", "в горах", "E", "EGD", map[string]int{"E": 2, "G": 1}},
		{"paraphrase", "как добраться на пик", "", "GGEF", map[string]int{"G": 2, "E": 1}},
		{"english", "bicycle repair", "", "ABCF", map[string]int{"A": 2}},
		{"mixed", "горы маршрут", "EDFG", "GEEF", map[string]int{"G": 2, "E": 1}},
		{"exact", "паспорт", "HI", "IFH", map[string]int{"H": 2, "I": 1}},
		{"negative", "ZX-91482", "", "ABCDE", nil},
	}
	for _, method := range []string{"GET", "POST"} {
		var mrr, recall, ndcg float64
		var positive int
		for _, c := range cases {
			app := testApp(t)
			core := newFakeCore()
			for id := range notes {
				core.dirs[""] = append(core.dirs[""], clients.DirEntry{Relpath: id + ".md"})
			}
			app.Core = core
			app.Search = &fakeSearch{byContent: candidates(c.find), semantic: candidates(c.dense)}
			token := app.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(time.Hour))
			path, body := "/mobile/v1/search", ""
			if method == "GET" {
				path += "?q=" + url.QueryEscape(c.query)
			} else {
				data, err := json.Marshal(map[string]string{"query": c.query})
				require.NoError(t, err)
				body = string(data)
			}
			rec := mobileRequest(app.NewMobileRouter(), method, path, token, body)
			require.Equal(t, 200, rec.Code)
			var got struct{ Hits []views.SearchHitData }
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
			if len(c.grades) == 0 {
				require.Empty(t, got.Hits)
				continue
			}
			positive++
			seen := map[string]bool{}
			var rr, found, dcg, ideal float64
			var order string
			for i, h := range got.Hits[:min(3, len(got.Hits))] {
				id := h.Relpath[:1]
				require.False(t, seen[id])
				seen[id] = true
				order += id
				grade := c.grades[id]
				if grade > 0 {
					if rr == 0 {
						rr = 1 / float64(1+i)
					}
					found++
					dcg += (math.Exp2(float64(grade)) - 1) / math.Log2(float64(i+2))
				}
			}
			values := make([]int, 0, len(c.grades))
			for _, v := range c.grades {
				values = append(values, v)
			}
			sort.Sort(sort.Reverse(sort.IntSlice(values)))
			for i, v := range values[:min(3, len(values))] {
				ideal += (math.Exp2(float64(v)) - 1) / math.Log2(float64(i+2))
			}
			mrr += rr
			recall += found / float64(len(c.grades))
			ndcg += dcg / ideal
			t.Logf("%s %-12s top3=%-3s RR=%.3f recall=%.3f nDCG=%.3f", method, c.kind, order, rr, found/float64(len(c.grades)), dcg/ideal)
		}
		n := float64(positive)
		if method == "POST" {
			require.Equal(t, 1.0, mrr/n)
			require.Equal(t, 1.0, recall/n)
			require.GreaterOrEqual(t, ndcg/n, 0.95)
		}
		t.Logf("%s macro MRR@3=%.3f Recall@3=%.3f nDCG@3=%.3f", method, mrr/n, recall/n, ndcg/n)
	}
}
