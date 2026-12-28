package webapp

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"notes-bot/frontends/telegram/clients"
	"notes-bot/frontends/web/views"
	"notes-bot/internal/noteimage"
	"notes-bot/internal/timeutil"
	notespb "notes-bot/proto/notes"
	pb "notes-bot/proto/notifications"
)

const mobileSessionPrefix = "android-"

// NewMobileRouter is served by a separate VPN-bound instance of /web. The public
// website does not register these routes. HTTP is appropriate at this native
// edge: Android uses the platform TLS client, while internal calls remain gRPC.
func (a *App) NewMobileRouter() http.Handler {
	protected := http.NewServeMux()
	a.registerAppUpdates(protected)
	a.registerFinanceVault(protected)
	a.registerStash(protected)
	protected.HandleFunc("GET /mobile/v1/learning", a.mobileLearning)
	protected.HandleFunc("POST /mobile/v1/learning/import", a.mobileLearningImport)
	protected.HandleFunc("POST /mobile/v1/learning/rate", a.mobileLearningRate)
	a.registerMobileVoice(protected)
	a.registerCommands(protected)
	a.registerGalleryReview(protected)
	protected.HandleFunc("POST "+diagnosticPath, a.diagnostics.post)
	protected.HandleFunc("GET "+diagnosticPath+"/{incident}", a.diagnostics.get)
	protected.HandleFunc("GET /mobile/v1/review/day", a.mobileReviewDay)
	protected.HandleFunc("POST /mobile/v1/review/day", a.mobileEditReviewDay)
	protected.HandleFunc("GET /mobile/v1/review/progress", a.mobileReviewProgress)
	protected.HandleFunc("GET /mobile/v1/review/cards", a.mobileReviewCards)
	protected.HandleFunc("POST /mobile/v1/review/action", a.mobileReviewAction)
	protected.HandleFunc("POST /mobile/v1/health/apple", a.mobileHealthApple)
	protected.HandleFunc("GET /mobile/v1/pomodoro", a.mobilePomodoro)
	protected.HandleFunc("POST /mobile/v1/pomodoro", a.mobilePomodoro)
	protected.HandleFunc("POST /mobile/v1/automations/session", a.createAutomationSession)
	protected.HandleFunc("GET /mobile/v1/english/dictionary", a.mobileEnglishDictionary)
	protected.HandleFunc("GET /mobile/v1/english/round", a.mobileEnglishRound)
	protected.HandleFunc("POST /mobile/v1/english/words", a.mobileEnglishWord)
	protected.HandleFunc("POST /mobile/v1/english/visibility", a.mobileEnglishVisibility)
	protected.HandleFunc("GET /mobile/v1/english/review", a.mobileEnglishReview)
	protected.HandleFunc("POST /mobile/v1/english/review/advance", a.mobileAdvanceEnglishReview)
	protected.HandleFunc("GET /mobile/v1/bootstrap", a.mobileBootstrap)
	protected.HandleFunc("GET /mobile/v1/day", a.mobileDay)
	protected.HandleFunc("GET /mobile/v1/directory", a.mobileDirectory)
	protected.HandleFunc("GET /mobile/v1/image", a.mobileImage)
	protected.HandleFunc("GET /mobile/v1/note", a.mobileNote)
	protected.HandleFunc("GET /mobile/v1/note/edit", a.mobileNoteEdit)
	protected.HandleFunc("PUT /mobile/v1/note/edit", a.mobileNoteEdit)
	protected.HandleFunc("POST /mobile/v1/append", a.mobileAppend)
	protected.HandleFunc("POST /mobile/v1/task/add", a.mobileAddTask)
	protected.HandleFunc("POST /mobile/v1/task/delete", a.mobileDeleteTask)
	protected.HandleFunc("POST /mobile/v1/task/edit", a.mobileModifyTask)
	protected.HandleFunc("POST /mobile/v1/task/move", a.mobileModifyTask)
	protected.HandleFunc("POST /mobile/v1/rating", a.mobileRating)
	protected.HandleFunc("POST /mobile/v1/task", a.mobileTask)
	protected.HandleFunc("GET /mobile/v1/search", a.mobileSearch)
	protected.HandleFunc("POST /mobile/v1/search", a.mobileUnifiedSearch)
	protected.HandleFunc("POST /mobile/v1/ask", a.mobileAsk)
	protected.HandleFunc("GET /mobile/v1/reminders", a.mobileReminders)
	protected.HandleFunc("POST /mobile/v1/reminders", a.mobileCreateReminder)
	protected.HandleFunc("PUT /mobile/v1/reminders/{id}", a.mobileUpdateReminder)
	protected.HandleFunc("POST /mobile/v1/reminders/action", a.mobileReminderAction)
	protected.HandleFunc("GET /mobile/v1/geo-reminders/rules", a.mobileGeoRules)
	protected.HandleFunc("GET /mobile/v1/geo-reminders/events", a.mobileGeoEvents)
	protected.HandleFunc("PUT /mobile/v1/push-device", a.mobileRegisterPushDevice)
	protected.HandleFunc("DELETE /mobile/v1/push-device", a.mobileDeletePushDevice)
	protected.HandleFunc("DELETE /mobile/v1/session", a.mobileLogout)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz)
	mux.HandleFunc("POST /mobile/v1/session", a.mobileLogin)
	mux.Handle("/mobile/", a.mobileAuth(protected))
	a.registerPhotoMap(mux)
	return a.logRequests(mux)
}

func mobileJSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}

func mobileError(w http.ResponseWriter, code int) {
	mobileJSON(w, code, map[string]int{"error": code})
}

func mobileDecode(w http.ResponseWriter, r *http.Request, value any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 256<<10)
	if err := decodeMobileJSON(r.Body, value); err != nil {
		mobileError(w, http.StatusBadRequest)
		return false
	}
	return true
}

func mobileFailure(w http.ResponseWriter, err error) {
	code := http.StatusServiceUnavailable
	switch status.Code(err) {
	case codes.InvalidArgument:
		code = http.StatusBadRequest
	case codes.NotFound:
		code = http.StatusNotFound
	case codes.AlreadyExists, codes.FailedPrecondition, codes.Aborted:
		code = http.StatusConflict
	}
	// Never include gRPC error text: it can contain note contents or paths.
	mobileError(w, code)
}

func (a *App) mobileLogin(w http.ResponseWriter, r *http.Request) {
	if a.tooManyLoginAttempts(clientIP(r)) {
		mobileError(w, http.StatusTooManyRequests)
		return
	}
	var request struct {
		Password string `json:"password"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if subtle.ConstantTimeCompare([]byte(request.Password), []byte(a.Cfg.WebPassword)) != 1 {
		a.recordLoginFailure(clientIP(r))
		mobileError(w, http.StatusUnauthorized)
		return
	}
	token := a.signSession(mobileSessionPrefix+newSessionID(), time.Now().Add(sessionTTL))
	mobileJSON(w, http.StatusOK, map[string]string{"token": token})
}

func mobileToken(r *http.Request) string {
	value, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return value
}

func (a *App) mobileAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if sameOrigin(r) != nil {
			mobileError(w, http.StatusForbidden)
			return
		}
		token := mobileToken(r)
		tok, ok := a.parseSession(token)
		if !ok || !strings.HasPrefix(tok.ID, mobileSessionPrefix) || !a.activeSession(tok) {
			mobileError(w, http.StatusUnauthorized)
			return
		}
		// Fixed lifetime; logout revokes this exact token. Reauthentication keeps
		// all private SQLite data and pending operations on the device.
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, mobileSessionKey{}, tok)))
	})
}

func (a *App) mobileLogout(w http.ResponseWriter, r *http.Request) {
	if a.GeoReminders != nil {
		err := a.revokeMobilePush(r.Context())
		if err != nil && status.Code(err) != codes.Unimplemented {
			mobileFailure(w, err)
			return
		}
	}
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: mobileToken(r)})
	a.revokeSession(r)
	mobileJSON(w, http.StatusOK, map[string]bool{"stored": true})
}

func (a *App) mobileBootstrap(w http.ResponseWriter, r *http.Request) {
	date, err := a.Core.GetTodayDate(r.Context())
	if err != nil {
		mobileFailure(w, err)
		return
	}
	dates, err := a.Core.GetExistingDates(r.Context())
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"today": date, "dates": dates,
		"timezone_offset": a.Cfg.TimezoneOffsetHours, "day_start_hour": a.Cfg.DayStartHour})
}

func (a *App) mobileDay(w http.ResponseWriter, r *http.Request) {
	date, err := a.resolveDate(r.Context(), r)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	// Read does not create files; an offline append explicitly ensures its day.
	content, err := a.Core.GetNote(r.Context(), date)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	tasks, err := a.Core.GetTasks(r.Context(), date)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	rating, hasRating, err := a.Core.GetRating(r.Context(), date)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	page := map[string]any{"date": date, "content": content,
		"images": noteimage.Parse(content), "tasks": tasks, "rating": rating, "has_rating": hasRating}
	if a.Review != nil && r.URL.Query().Get("review") == "1" {
		// The rendered day and the editable diary section have different
		// contents. Only the latter can supply a revision for an offline edit.
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if review, err := a.loadDayReview(ctx, date); err == nil && ctx.Err() == nil {
			page["review"] = review
		}
	}
	mobileJSON(w, http.StatusOK, page)
}

func (a *App) mobileDirectory(w http.ResponseWriter, r *http.Request) {
	entries, err := a.Core.ListDirectory(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"entries": entries})
}

func (a *App) mobileNote(w http.ResponseWriter, r *http.Request) {
	content, err := a.Core.GetNoteByPath(r.Context(), r.URL.Query().Get("path"))
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"content": content, "images": noteimage.Parse(content)})
}

var mobileOperationID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// An omitted ID keeps the old mobile contract. An explicitly invalid ID must
// never silently downgrade an offline operation to a non-idempotent request.
type mobileUUID string

func (id *mobileUUID) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if !mobileOperationID.MatchString(value) || value == uuid.Nil.String() {
		return errors.New("invalid mobile UUID")
	}
	*id = mobileUUID(value)
	return nil
}

func (a *App) mobileAddTask(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID     string     `json:"id"`
		TaskID mobileUUID `json:"task_id"`
		Date   string     `json:"date"`
		Text   string     `json:"text"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if !mobileOperationID.MatchString(request.ID) || request.Date == "" || strings.TrimSpace(request.Text) == "" {
		mobileError(w, http.StatusBadRequest)
		return
	}
	client, ok := a.Core.(clients.IdempotentTaskService)
	if !ok {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	stored, err := client.AddTaskOnce(r.Context(), request.Date, request.Text, "mobile-task:"+request.ID, string(request.TaskID))
	if err != nil {
		mobileFailure(w, err)
		return
	}
	if !stored {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	receipt := map[string]any{"id": request.ID, "stored": true}
	if request.TaskID != "" {
		receipt["task_id"] = request.TaskID
	}
	mobileJSON(w, http.StatusOK, receipt)
}

func (a *App) mobileAppend(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID   string `json:"id"`
		Date string `json:"date"`
		Path string `json:"path"`
		Text string `json:"text"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if !mobileOperationID.MatchString(request.ID) || strings.TrimSpace(request.Text) == "" ||
		(request.Date == "") == (request.Path == "") {
		mobileError(w, http.StatusBadRequest)
		return
	}
	var stored bool
	var err error
	if request.Path != "" {
		client, ok := a.Core.(clients.IdempotentNoteByPathService)
		if !ok {
			mobileError(w, http.StatusServiceUnavailable)
			return
		}
		stored, err = client.AppendToNoteByPathOnce(r.Context(), request.Path, request.Text, "android:"+request.ID)
	} else {
		client, ok := a.Core.(clients.IdempotentNoteService)
		if !ok {
			mobileError(w, http.StatusServiceUnavailable)
			return
		}
		stored, err = client.AppendToNoteOnce(r.Context(), request.Date, request.Text, "android:"+request.ID)
	}
	if err != nil {
		mobileFailure(w, err)
		return
	}
	if !stored {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"id": request.ID, "stored": true})
}

func (a *App) mobileDeleteTask(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Date  string `json:"date"`
		Index int    `json:"index"`
		Text  string `json:"text"`
		ID    string `json:"id"`
		Hash  string `json:"content_hash"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if request.Date == "" || request.Index < 0 || strings.TrimSpace(request.Text) == "" {
		mobileError(w, http.StatusBadRequest)
		return
	}
	client, ok := a.Core.(clients.DeleteTaskService)
	if !ok {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	stored, err := client.DeleteTask(r.Context(), request.Date, request.Index, request.Text, request.ID, request.Hash)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	if !stored {
		mobileError(w, http.StatusServiceUnavailable)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]bool{"stored": true})
}

func (a *App) mobileRating(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Date     string          `json:"date"`
		Rating   *int32          `json:"rating"`
		Expected json.RawMessage `json:"expected_rating"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if request.Rating == nil || *request.Rating < 0 || *request.Rating > 10 {
		mobileError(w, http.StatusBadRequest)
		return
	}
	var stored bool
	var err error
	if request.Expected != nil {
		// JSON null means "no rating". Zero is a real previous score.
		var expected *int32
		if json.Unmarshal(request.Expected, &expected) != nil || (expected != nil && (*expected < 0 || *expected > 10)) {
			mobileError(w, http.StatusBadRequest)
			return
		}
		client, ok := a.Core.(clients.CheckedRatingService)
		if !ok {
			mobileError(w, http.StatusServiceUnavailable)
			return
		}
		stored, err = client.SetCheckedRating(r.Context(), &notespb.SetCheckedRatingRequest{
			Date: request.Date, ExpectedRating: expected, Rating: request.Rating,
		})
	} else {
		// Only older clients omit the precondition entirely.
		if _, err = a.Core.EnsureNote(r.Context(), request.Date); err == nil {
			stored, err = a.Core.UpdateRating(r.Context(), request.Date, int(*request.Rating))
		}
	}
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]bool{"stored": stored})
}

func (a *App) mobileTask(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID    string `json:"task_id"`
		Hash  string `json:"content_hash"`
		Date  string `json:"date"`
		Index int    `json:"index"`
		State *int   `json:"state"`
		Text  string `json:"text"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if request.State == nil || *request.State < 0 || *request.State > 2 || request.Index < 0 {
		mobileError(w, 400)
		return
	}
	stored, err := a.setSelectedTask(r.Context(), request.Date, request.Index, request.Text, request.ID, request.Hash, notespb.TaskState(*request.State))
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]bool{"stored": stored})
}

func (a *App) mobileSearch(w http.ResponseWriter, r *http.Request) {
	hits, err := a.searchNotes(r.Context(), r.URL.Query().Get("q"), searchLimit)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"hits": hits})
}

func (a *App) mobileAsk(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Question string `json:"question"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if strings.TrimSpace(request.Question) == "" {
		mobileError(w, 400)
		return
	}
	result, err := a.Search.AskNotes(r.Context(), request.Question,
		timeutil.LocalNow(a.Cfg.TimezoneOffsetHours).Format("2006-01-02 15:04"), clients.SearchOptions{})
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"answer": result.Answer, "sources": result.Evidence})
}

func (a *App) mobileReminders(w http.ResponseWriter, r *http.Request) {
	reminders, err := a.Notifications.ListReminders(r.Context(), a.Cfg.RootID)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	items := make([]mobileReminderInfo, 0, len(reminders))
	for _, reminder := range reminders {
		items = append(items, mobileReminderFromInfo(reminder))
	}
	mobileJSON(w, http.StatusOK, map[string]any{"reminders": items})
}

type mobileReminderInfo struct {
	ID           int64
	ClientID     string `json:"client_id,omitempty"`
	UserID       int64
	Title        string
	ScheduleType string
	NextFireAt   time.Time
	IsActive     bool
	CreateTask   bool
	Hour         int32
	Minute       int32
	TzOffset     int32
	Days         []int32
	DayOfMonth   int32
	Month        int32
	Day          int32
	Date         string
	IntervalDays int32
}

func mobileReminderFromInfo(rem *clients.ReminderInfo) mobileReminderInfo {
	out := mobileReminderInfo{ID: rem.ID, ClientID: rem.RequestID, UserID: rem.UserID, Title: rem.Title, ScheduleType: rem.ScheduleType,
		NextFireAt: rem.NextFireAt, IsActive: rem.IsActive, CreateTask: rem.CreateTask}
	sp := rem.ScheduleParams
	if sp == nil {
		return out
	}
	out.Hour, out.Minute, out.TzOffset = sp.Hour, sp.Minute, sp.TzOffset
	switch extra := sp.Extra.(type) {
	case *pb.ScheduleParams_Weekly:
		out.Days = extra.Weekly.GetDays()
	case *pb.ScheduleParams_Monthly:
		out.DayOfMonth = extra.Monthly.GetDayOfMonth()
	case *pb.ScheduleParams_Yearly:
		out.Month, out.Day = extra.Yearly.GetMonth(), extra.Yearly.GetDay()
	case *pb.ScheduleParams_Once:
		out.Date = extra.Once.GetDate()
	case *pb.ScheduleParams_CustomDays:
		out.IntervalDays = extra.CustomDays.GetIntervalDays()
	}
	return out
}

func mobileTimestamp(at *time.Time) *timestamppb.Timestamp {
	if at == nil {
		return nil
	}
	return timestamppb.New(*at)
}

func (a *App) mobileCreateReminder(w http.ResponseWriter, r *http.Request) {
	var form struct {
		views.ReminderFormData
		ClientID    mobileUUID `json:"client_id"`
		FirstFireAt *time.Time `json:"first_fire_at"`
	}
	if !mobileDecode(w, r, &form) {
		return
	}
	params, err := formToScheduleParams(form.ReminderFormData, a.Cfg.TimezoneOffsetHours)
	if err != nil || strings.TrimSpace(form.Title) == "" || (form.FirstFireAt != nil && form.ClientID == "") {
		mobileError(w, 400)
		return
	}
	if form.ClientID != "" {
		reminder, err := a.Notifications.CreateReminderOnce(r.Context(), &pb.CreateReminderOnceRequest{
			RequestId: string(form.ClientID), FirstFireAt: mobileTimestamp(form.FirstFireAt),
			Reminder: &pb.CreateReminderRequest{
				UserId: a.Cfg.RootID, Title: form.Title, ScheduleType: form.ScheduleType,
				ScheduleParams: params, CreateTask: form.CreateTask,
			},
		})
		if err != nil {
			mobileFailure(w, err)
			return
		}
		mobileJSON(w, http.StatusOK, map[string]any{"reminder": mobileReminderFromInfo(reminder)})
		return
	}
	reminder, err := a.Notifications.CreateReminder(r.Context(), a.Cfg.RootID, form.Title, form.ScheduleType, params, form.CreateTask)
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"reminder": reminder})
}

func (a *App) mobileUpdateReminder(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		mobileError(w, 400)
		return
	}
	var form struct {
		views.ReminderFormData
		FirstFireAt *time.Time `json:"first_fire_at"`
	}
	if !mobileDecode(w, r, &form) {
		return
	}
	params, err := formToScheduleParams(form.ReminderFormData, a.Cfg.TimezoneOffsetHours)
	if err != nil || strings.TrimSpace(form.Title) == "" {
		mobileError(w, 400)
		return
	}
	reminder, err := a.Notifications.UpdateReminder(r.Context(), &pb.UpdateReminderRequest{
		ReminderId: id, UserId: a.Cfg.RootID, Title: strings.TrimSpace(form.Title), ScheduleType: form.ScheduleType,
		ScheduleParams: params, CreateTask: form.CreateTask, FirstFireAt: mobileTimestamp(form.FirstFireAt),
	})
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]any{"reminder": mobileReminderFromInfo(reminder)})
}

func (a *App) mobileReminderAction(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID       int64      `json:"id"`
		Action   string     `json:"action"`
		Minutes  int32      `json:"minutes"`
		Until    *time.Time `json:"postpone_until"`
		Expected *time.Time `json:"expected_fire_at"`
	}
	if !mobileDecode(w, r, &request) {
		return
	}
	if request.ID <= 0 || (request.Expected != nil && request.Until == nil) ||
		(request.Until != nil && (request.Action != "postpone" || request.Minutes != 0)) {
		mobileError(w, 400)
		return
	}
	var err error
	switch request.Action {
	case "delete":
		_, err = a.Notifications.DeleteReminder(r.Context(), request.ID, a.Cfg.RootID)
	case "postpone":
		if request.Until != nil {
			_, err = a.Notifications.PostponeReminderUntil(r.Context(), &pb.PostponeReminderUntilRequest{
				ReminderId: request.ID, UserId: a.Cfg.RootID, PostponeUntil: mobileTimestamp(request.Until),
				ExpectedFireAt: mobileTimestamp(request.Expected),
			})
			break
		}
		if request.Minutes < 1 || request.Minutes > 525600 {
			mobileError(w, 400)
			return
		}
		_, err = a.Notifications.PostponeReminder(r.Context(), request.ID, a.Cfg.RootID, request.Minutes)
	default:
		mobileError(w, 400)
		return
	}
	if err != nil {
		mobileFailure(w, err)
		return
	}
	mobileJSON(w, http.StatusOK, map[string]bool{"stored": true})
}
