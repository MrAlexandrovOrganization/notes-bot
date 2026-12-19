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
		w.Header().Set("Content-Disposition", "attachment; filename=Notes-Inbox.shortcut")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Write(financeShortcut)
	})
	show := func(w http.ResponseWriter, r *http.Request) {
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
		if r.URL.Path == "/inbox" {
			a.render(w, r, views.Inbox(events, token, q.Get("source"), q.Get("month"), q.Get("channel"), q.Get("category"), page))
			return
		}
		a.render(w, r, views.Finance(events, token, q.Get("source"), q.Get("month"), page))
	}
	private.HandleFunc("GET /finance", show)
	private.HandleFunc("GET /inbox", show)
	for _, path := range []string{"category", "label", "delete", "rotate"} {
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
		finance.Input
		Envelope *string `json:"envelope"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF {
		w.WriteHeader(400)
		return
	}
	if input.Envelope != nil {
		if input.Input != (finance.Input{ReceivedAt: input.ReceivedAt}) {
			financeFailure(w, finance.ErrInvalid)
			return
		}
		input.Input, err = parseEnvelope(*input.Envelope, input.ReceivedAt)
		if err != nil {
			financeFailure(w, err)
			return
		}
	} else if input.Body == "" && input.Channel == "" {
		w.WriteHeader(204)
		return
	}
	err = a.Finance.Collect(input.Input)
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
	case "/finance/category":
		err = a.Finance.Categorize(f.Get("id"), f.Get("category"))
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
	for _, k := range []string{"month", "source", "page", "category", "channel"} {
		if v := f.Get("filter_" + k); v != "" {
			q.Set(k, v)
		}
	}
	target := "/finance"
	if f.Get("return_to") == "/inbox" {
		target = "/inbox"
	}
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

// Shortcuts fills a Text action with magic variables. Only split metadata
// lines so that a multi-line notification never becomes a second event.
func parseEnvelope(raw, receivedAt string) (finance.Input, error) {
	var event finance.Input
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	tag, content, ok := strings.Cut(raw, "\n")
	if !ok {
		return event, finance.ErrInvalid
	}
	event.ReceivedAt = receivedAt
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "push+":
		fields := strings.SplitN(content, "\n", 5)
		if len(fields) != 5 {
			return event, finance.ErrInvalid
		}
		event.Channel = "push"
		event.Source, event.BundleID, event.Title, event.Subtitle, event.Body = fields[0], fields[1], fields[2], fields[3], fields[4]
	case "push", "sms":
		source, body, found := strings.Cut(content, "\n")
		if !found {
			return event, finance.ErrInvalid
		}
		event.Channel = strings.ToLower(strings.TrimSpace(tag))
		if event.Channel == "sms" {
			event.Sender = source
		} else {
			event.Source = source
		}
		event.Body = body
	default:
		return event, finance.ErrInvalid
	}
	return event, nil
}
