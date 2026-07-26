// Package server exposes the web UI and JSON endpoints for the app.
package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pfa/internal/auth"
	"pfa/internal/ingest"
	"pfa/internal/money"
	"pfa/internal/receipt"
	"pfa/internal/store"
)

//go:embed templates/*.html
var templatesFS embed.FS

type Server struct {
	store    *store.Store
	ingest   *ingest.Service
	auth     *auth.Service
	imageDir string
	tmpl     map[string]*template.Template
	mux      *http.ServeMux
}

func New(st *store.Store, ing *ingest.Service, authSvc *auth.Service, imageDir string) (*Server, error) {
	funcs := template.FuncMap{
		"eur":     money.FormatEUR,
		"eurbare": money.FormatCents,
		"qty":     receipt.FormatQty,
		"date": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("02.01.2006")
		},
		"dateiso": func(t *time.Time) string {
			if t == nil {
				return ""
			}
			return t.Format("2006-01-02")
		},
		"json": func(v json.RawMessage) string {
			var buf strings.Builder
			enc := json.NewEncoder(&buf)
			enc.SetIndent("", "  ")
			var obj any
			if err := json.Unmarshal(v, &obj); err != nil {
				return string(v)
			}
			_ = enc.Encode(obj)
			return buf.String()
		},
		"join": strings.Join,
	}
	// Parse the layout together with each page individually so page-specific
	// "content"/"title" blocks don't collide across pages.
	pages := []string{"list.html", "receipt.html", "upload.html", "reports.html", "analyze.html", "login.html"}
	tmpl := make(map[string]*template.Template, len(pages))
	for _, p := range pages {
		t, err := template.New("").Funcs(funcs).ParseFS(templatesFS, "templates/layout.html", "templates/"+p)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", p, err)
		}
		tmpl[p] = t
	}
	s := &Server{store: st, ingest: ing, auth: authSvc, imageDir: imageDir, tmpl: tmpl}
	s.routes()
	return s, nil
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	// Protected app routes.
	app := http.NewServeMux()
	app.HandleFunc("GET /", s.handleList)
	app.HandleFunc("GET /receipts/{id}", s.handleReceipt)
	app.HandleFunc("POST /receipts/{id}/header", s.handleUpdateHeader)
	app.HandleFunc("POST /items/{id}", s.handleUpdateItem)
	app.HandleFunc("POST /items/{id}/delete", s.handleDeleteItem)
	app.HandleFunc("POST /receipts/{id}/items", s.handleAddItem)
	app.HandleFunc("POST /items/{id}/tags", s.handleAddTag)
	app.HandleFunc("POST /items/{id}/tags/delete", s.handleRemoveTag)
	app.HandleFunc("GET /upload", s.handleUploadForm)
	app.HandleFunc("POST /upload", s.handleUpload)
	app.HandleFunc("GET /reports", s.handleReports)
	app.HandleFunc("GET /analyze", s.handleAnalyze)
	app.HandleFunc("GET /api/spend", s.handleAPISpend)
	app.HandleFunc("GET /api/period-items", s.handleAPIPeriodItems)
	app.HandleFunc("GET /api/top", s.handleAPITop)
	app.HandleFunc("GET /image/{id}", s.handleImage)
	protected := s.auth.UserContextMiddleware(auth.RequireAuth(app))

	// Public routes.
	m := http.NewServeMux()
	m.HandleFunc("GET /login", s.handleLoginForm)
	m.HandleFunc("POST /login", s.handleLogin)
	m.HandleFunc("GET /logout", s.handleLogout)
	m.HandleFunc("GET /api/health", s.handleHealth)
	m.Handle("/", protected)
	s.mux = m
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, data any) {
	t, ok := s.tmpl[name]
	if !ok {
		http.Error(w, "unknown template "+name, http.StatusInternalServerError)
		return
	}
	// Normalize page data to a map and add layout-wide fields (the logged-in
	// username) so the header can render without every handler threading it.
	m, ok := data.(map[string]any)
	if !ok {
		m = map[string]any{}
	}
	if u := auth.UserFromContext(r.Context()); u != nil {
		m["Username"] = u.Username
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "layout", m); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) handleList(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	receipts, err := s.store.ListReceipts(r.Context())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	var total int64
	for _, rc := range receipts {
		total += rc.TotalCents
	}
	s.render(w, r, "list.html", map[string]any{"Receipts": receipts, "GrandTotal": total})
}

func (s *Server) handleReceipt(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	rc, err := s.store.GetReceipt(r.Context(), id)
	if err != nil {
		http.Error(w, "receipt not found", 404)
		return
	}
	ex, _ := s.store.LatestExtraction(r.Context(), id)
	allTags, _ := s.store.ListTags(r.Context())
	sum := receipt.ItemsSumCents(rc)
	s.render(w, r, "receipt.html", map[string]any{
		"R":          rc,
		"Extraction": ex,
		"AllTags":    allTags,
		"ItemsSum":   sum,
		"Reconciles": abs(sum-rc.TotalCents) <= 1,
		"Diff":       sum - rc.TotalCents,
	})
}

func (s *Server) handleUpdateHeader(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	_ = r.ParseForm()
	totalCents, _ := money.ParseCents(r.FormValue("total"))
	var pa *time.Time
	if d := strings.TrimSpace(r.FormValue("purchased_at")); d != "" {
		if t, err := time.Parse("2006-01-02", d); err == nil {
			pa = &t
		}
	}
	if err := s.store.UpdateReceiptHeader(r.Context(), id, r.FormValue("store"), pa, totalCents); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/receipts/%d", id), http.StatusSeeOther)
}

func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request) {
	itemID := pathID(r)
	_ = r.ParseForm()
	qty := parseFloat(r.FormValue("quantity"))
	unit, _ := money.ParseCents(r.FormValue("unit_price"))
	line, _ := money.ParseCents(r.FormValue("line_total"))
	if err := s.store.UpdateItem(r.Context(), itemID, r.FormValue("name"), qty, unit, line, r.FormValue("tax_class")); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.redirectReceipt(w, r)
}

func (s *Server) handleAddItem(w http.ResponseWriter, r *http.Request) {
	id := pathID(r)
	_ = r.ParseForm()
	qty := parseFloat(r.FormValue("quantity"))
	unit, _ := money.ParseCents(r.FormValue("unit_price"))
	line, _ := money.ParseCents(r.FormValue("line_total"))
	if _, err := s.store.AddItem(r.Context(), id, r.FormValue("name"), qty, unit, line, r.FormValue("tax_class")); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/receipts/%d", id), http.StatusSeeOther)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteItem(r.Context(), pathID(r)); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.redirectReceipt(w, r)
}

func (s *Server) handleAddTag(w http.ResponseWriter, r *http.Request) {
	itemID := pathID(r)
	_ = r.ParseForm()
	for tag := range strings.SplitSeq(r.FormValue("tag"), ",") {
		tag = strings.TrimSpace(strings.ToLower(tag))
		if tag == "" {
			continue
		}
		if err := s.store.AddTagToItem(r.Context(), itemID, tag); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
	}
	s.redirectReceipt(w, r)
}

func (s *Server) handleRemoveTag(w http.ResponseWriter, r *http.Request) {
	itemID := pathID(r)
	_ = r.ParseForm()
	if err := s.store.RemoveTagFromItem(r.Context(), itemID, r.FormValue("tag")); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.redirectReceipt(w, r)
}

func (s *Server) handleUploadForm(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "upload.html", nil)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	file, hdr, err := r.FormFile("image")
	if err != nil {
		http.Error(w, "no image", 400)
		return
	}
	defer file.Close()

	if err := os.MkdirAll(s.imageDir, 0o755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	name := fmt.Sprintf("%d_%s", time.Now().UnixNano(), filepath.Base(hdr.Filename))
	dst := filepath.Join(s.imageDir, name)
	out, err := os.Create(dst)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if _, err := io.Copy(out, file); err != nil {
		out.Close()
		http.Error(w, err.Error(), 500)
		return
	}
	out.Close()

	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	id, _, err := s.ingest.IngestImage(ctx, dst)
	if err != nil {
		var dup ingest.ErrDuplicate
		if errors.As(err, &dup) {
			s.render(w, r, "upload.html", map[string]any{
				"DuplicateID": dup.ExistingID,
			})
			return
		}
		http.Error(w, "extraction failed: "+err.Error(), 500)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/receipts/%d", id), http.StatusSeeOther)
}

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	rc, err := s.store.GetReceipt(r.Context(), pathID(r))
	if err != nil || rc.ImagePath == "" {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, rc.ImagePath)
}

type reportRow struct {
	Label      string
	TotalCents int64
	Qty        float64
	Count      int
}

func (s *Server) handleReports(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Query().Get("kind")
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	tag := strings.TrimSpace(r.URL.Query().Get("tag"))

	names, _ := s.store.DistinctItemNames(r.Context())
	tags, _ := s.store.ListTags(r.Context())

	data := map[string]any{
		"Kind": kind, "Query": query, "Tag": tag,
		"ItemNames": names, "Tags": tags,
	}

	var monthly []store.MonthlySpend
	var err error
	switch {
	case kind == "item" && query != "":
		monthly, err = s.store.SpendByItemName(r.Context(), query)
	case kind == "tag" && tag != "":
		monthly, err = s.store.SpendByTag(r.Context(), tag)
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	var grand int64
	var rows []reportRow
	for _, m := range monthly {
		rows = append(rows, reportRow{Label: m.Month, TotalCents: m.TotalCents, Qty: m.Qty, Count: m.Count})
		grand += m.TotalCents
	}
	data["Rows"] = rows
	data["Grand"] = grand
	data["HasResult"] = (kind == "item" && query != "") || (kind == "tag" && tag != "")
	s.render(w, r, "reports.html", data)
}

// --- Auth handlers ---

func (s *Server) handleLoginForm(w http.ResponseWriter, r *http.Request) {
	// Already logged in? Bounce to home.
	if user, _ := s.auth.UserForRequest(r.Context(), r); user != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	s.render(w, r, "login.html", map[string]any{"Redirect": safeRedirect(r.URL.Query().Get("redirect"))})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	redirect := safeRedirect(r.FormValue("redirect"))

	user, err := s.auth.Authenticate(r.Context(), username, password)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		s.render(w, r, "login.html", map[string]any{
			"Error":    "Benutzername oder Passwort ist falsch.",
			"Redirect": redirect,
		})
		return
	}

	sid, err := s.auth.CreateSession(r.Context(), user.ID, auth.ClientIP(r), r.UserAgent())
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.auth.SetSessionCookie(w, sid)
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if sid := s.auth.SessionCookieValue(r); sid != "" {
		_ = s.auth.DeleteSession(r.Context(), sid)
	}
	s.auth.ClearSessionCookie(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.store.Ping(ctx); err != nil {
		http.Error(w, "db unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

// safeRedirect only allows same-site relative paths to avoid open redirects.
func safeRedirect(target string) string {
	if target == "" || !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") {
		return "/"
	}
	return target
}

// --- Interactive analytics ---

func (s *Server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "analyze.html", nil)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		http.Error(w, err.Error(), 500)
	}
}

// handleAPISpend feeds the timeline chart: spend per period, optionally filtered
// to items matching ?item=.
func (s *Server) handleAPISpend(w http.ResponseWriter, r *http.Request) {
	gran := r.URL.Query().Get("granularity")
	item := strings.TrimSpace(r.URL.Query().Get("item"))
	rows, err := s.store.SpendByPeriod(r.Context(), gran, item)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if rows == nil {
		rows = []store.PeriodSpend{}
	}
	writeJSON(w, rows)
}

// handleAPIPeriodItems lists the items making up a clicked timeline bucket.
func (s *Server) handleAPIPeriodItems(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	start := strings.TrimSpace(q.Get("start"))
	end := strings.TrimSpace(q.Get("end"))
	if start == "" || end == "" {
		http.Error(w, "start and end required", 400)
		return
	}
	rows, err := s.store.ItemsInPeriod(r.Context(), start, end, strings.TrimSpace(q.Get("item")))
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if rows == nil {
		rows = []store.PeriodItem{}
	}
	writeJSON(w, rows)
}

// handleAPITop feeds the top-spend chart over a configurable window.
func (s *Server) handleAPITop(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from := strings.TrimSpace(q.Get("from"))
	to := strings.TrimSpace(q.Get("to"))
	limit, _ := strconv.Atoi(q.Get("limit"))
	var rows []store.TopSpend
	var err error
	if q.Get("by") == "tag" {
		rows, err = s.store.TopTags(r.Context(), from, to, limit)
	} else {
		rows, err = s.store.TopItems(r.Context(), from, to, limit)
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if rows == nil {
		rows = []store.TopSpend{}
	}
	writeJSON(w, rows)
}

// --- helpers ---

func (s *Server) redirectReceipt(w http.ResponseWriter, r *http.Request) {
	rid := r.FormValue("receipt_id")
	http.Redirect(w, r, "/receipts/"+rid, http.StatusSeeOther)
}

func pathID(r *http.Request) int64 {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id
}

func parseFloat(s string) float64 {
	s = strings.Replace(strings.TrimSpace(s), ",", ".", 1)
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 1
	}
	return f
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
