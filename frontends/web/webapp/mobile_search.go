package webapp

import (
	"cmp"
	"context"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
)

type mobileNoteHit struct {
	views.SearchHitData
	SemanticOnly bool
}

// Keep the legacy GET contract intact. The new route keeps free text out
// of URL logs and tolerates a cold or disabled embedding worker.
func (a *App) mobileUnifiedSearch(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Query string `json:"query"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	query := strings.TrimSpace(request.Query)
	if query == "" || utf8.RuneCountInString(query) > 300 || strings.IndexFunc(query, unicode.IsControl) >= 0 {
		mobileError(w, http.StatusBadRequest)
		return
	}
	if a.Search == nil || a.Core == nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()

	var find, dense []*clients.SearchHit
	var denseErr error
	group, searchCtx := errgroup.WithContext(ctx)
	group.Go(func() error {
		var err error
		find, err = a.Search.FindNotes(searchCtx, query, searchLimit, clients.SearchOptions{})
		return err
	})
	// Preserve explicit lexical syntax. A nearest neighbour cannot enforce
	// quote, negative term or tag constraints.
	if allowSemantic(query) {
		group.Go(func() error {
			budget, stop := context.WithTimeout(searchCtx, 3*time.Second)
			defer stop()
			dense, denseErr = a.Search.SearchSemantic(budget, query, searchLimit)
			if denseErr != nil {
				dense = nil
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		mobileFailure(w, err)
		return
	}
	hits, err := a.visibleNotes(ctx, mergeNoteRanks(query, find, dense))
	if err != nil {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	mobileJSON(w, http.StatusOK, struct {
		Hits              []mobileNoteHit `json:"hits"`
		SemanticAvailable bool            `json:"semantic_available"`
	}{hits, denseErr == nil})
}

func allowSemantic(q string) bool {
	if strings.ContainsAny(q, "#\"") || strings.Contains(strings.ToLower(q), " or ") {
		return false
	}
	words := strings.Fields(q)
	if len(words) == 1 && strings.IndexFunc(q, unicode.IsDigit) >= 0 {
		return false
	}
	for _, word := range words {
		if strings.HasPrefix(word, "-") {
			return false
		}
	}
	return strings.IndexFunc(q, unicode.IsLetter) >= 0
}

// Rank documents rather than snippets: several neighbouring chunks must
// never count as independent votes for the same note. Only ranks are
// comparable across retrievers. Keep at most three dense-only suggestions.
func mergeNoteRanks(query string, find, dense []*clients.SearchHit) []mobileNoteHit {
	type candidate struct {
		hit    *clients.SearchHit
		exact  bool
		rank   float64
		inFind bool
	}
	byPath := make(map[string]*candidate)
	add := func(hits []*clients.SearchHit, primary bool) {
		seen := map[string]bool{}
		for _, h := range hits {
			if h == nil || h.Relpath == "" || seen[h.Relpath] {
				continue
			}
			seen[h.Relpath] = true
			c := byPath[h.Relpath]
			if c == nil {
				c = &candidate{hit: h, exact: strings.EqualFold(strings.TrimSuffix(h.Name, ".md"), query) || strings.EqualFold(h.Title, query), inFind: primary}
				byPath[h.Relpath] = c
			}
			c.rank += 1 / (60 + float64(len(seen)))
		}
	}
	add(find, true)
	add(dense, false)
	all := make([]*candidate, 0, len(byPath))
	for _, c := range byPath {
		all = append(all, c)
	}
	slices.SortFunc(all, func(a, b *candidate) int {
		switch {
		case a.exact != b.exact:
			if a.exact {
				return -1
			}
			return 1
		case a.rank != b.rank:
			return cmp.Compare(b.rank, a.rank)
		case a.inFind != b.inFind:
			if a.inFind {
				return -1
			}
			return 1
		default:
			return strings.Compare(a.hit.Relpath, b.hit.Relpath)
		}
	})
	out := make([]mobileNoteHit, 0, min(len(all), searchLimit))
	extras := 0
	for _, c := range all {
		if !c.inFind {
			if extras == 3 {
				continue
			}
			extras++
		}
		h := c.hit
		out = append(out, mobileNoteHit{
			SearchHitData: views.SearchHitData{NoteID: h.NoteID, Relpath: h.Relpath, Name: h.Name, Snippet: truncateSnippet(h.Snippet)},
			SemanticOnly:  !c.inFind,
		})
		if len(out) == searchLimit {
			break
		}
	}
	return out
}

// The index can lag behind a deletion. Confirm current paths once per
// directory, without fetching entire notes or sending their contents back.
func (a *App) visibleNotes(ctx context.Context, hits []mobileNoteHit) ([]mobileNoteHit, error) {
	// At most searchLimit sequential RPCs share a single short budget.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	checked := map[string]bool{}
	live := make(map[string]bool, len(hits))
	for _, hit := range hits {
		live[hit.Relpath] = false
	}
	for _, hit := range hits {
		dir := path.Dir(hit.Relpath)
		if dir == "." {
			dir = ""
		}
		if checked[dir] {
			continue
		}
		checked[dir] = true
		entries, err := a.Core.ListDirectory(ctx, dir)
		if status.Code(err) == codes.NotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if _, ok := live[entry.Relpath]; ok && !entry.IsDir {
				live[entry.Relpath] = true
			}
		}
	}
	return slices.DeleteFunc(hits, func(h mobileNoteHit) bool { return !live[h.Relpath] }), nil
}
