package webapp

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"notes-bot/frontends/web/views"
	"notes-bot/internal/finance"
)

//go:embed Notes.shortcut
var financeShortcut []byte

func (a *App) registerFinance(public, private *http.ServeMux) {
	if a.Finance == nil {
		return
	}
	public.HandleFunc("POST /finance/events", a.collectFinance)
	private.HandleFunc("GET /finance/shortcut", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Disposition", "attachment; filename=Notes.shortcut")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(financeShortcut)
	})
	private.HandleFunc("GET /finance", func(w http.ResponseWriter, r *http.Request) {
		events, err := a.Finance.List()
		if err != nil {
			financeFailure(w, err)
			return
		}
		token, err := a.Finance.Token()
		if err != nil {
			financeFailure(w, err)
			return
		}
		q := r.URL.Query()
		page, _ := strconv.Atoi(q.Get("page"))
		a.render(w, r, views.Finance(events, token, q.Get("source"), q.Get("month"), page))
	})
	for _, path := range []string{"label", "delete", "rotate"} {
		private.HandleFunc("POST /finance/"+path, a.editFinance)
	}
}

func (a *App) collectFinance(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	auth := r.Header.Get("Authorization")
	if len(auth) != 71 || !strings.HasPrefix(auth, "Bearer ") {
		w.WriteHeader(401)
		return
	}
	token, err := a.Finance.Token()
	if err != nil {
		financeFailure(w, err)
		return
	}
	if subtle.ConstantTimeCompare([]byte(auth[7:]), []byte(token)) != 1 {
		w.WriteHeader(401)
		return
	}
	var input struct {
		Source string `json:"source"`
		Body   string `json:"body"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		w.WriteHeader(400)
		return
	}
	if input.Body == "" {
		w.WriteHeader(204)
		return
	}
	err = a.Finance.Add(input.Source, input.Body)
	if errors.Is(err, finance.ErrSensitive) {
		w.WriteHeader(204)
		return
	}
	if err != nil {
		financeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

var rubles = regexp.MustCompile(`^([0-9]{1,9})(?:[.,]([0-9]{1,2}))?$`)

func (a *App) editFinance(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if r.ParseForm() != nil {
		w.WriteHeader(400)
		return
	}
	f := r.PostForm
	var err error
	switch r.URL.Path {
	case "/finance/rotate":
		_, err = a.Finance.Rotate()
	case "/finance/delete":
		err = a.Finance.Delete(f.Get("id"))
	case "/finance/label":
		kind := f.Get("kind")
		var amount int64
		if kind != "ignore" && kind != "unknown" {
			parts := rubles.FindStringSubmatch(strings.TrimSpace(f.Get("amount")))
			if parts == nil {
				financeFailure(w, finance.ErrInvalid)
				return
			}
			major, _ := strconv.ParseInt(parts[1], 10, 64)
			minor, _ := strconv.ParseInt((parts[2] + "00")[:2], 10, 64)
			amount = major*100 + minor
		}
		err = a.Finance.Label(f.Get("id"), kind, amount)
	}
	if err != nil {
		financeFailure(w, err)
		return
	}
	q := url.Values{}
	for _, k := range []string{"month", "source", "page"} {
		if v := f.Get("filter_" + k); v != "" {
			q.Set(k, v)
		}
	}
	target := "/finance"
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func financeFailure(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, finance.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, finance.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, finance.ErrFull):
		status = http.StatusInsufficientStorage
	}
	http.Error(w, http.StatusText(status), status)
}
