// Package store contains the domain types and all SQL access for the app.
package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Ping verifies database connectivity (used by the health check).
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

type Receipt struct {
	ID          int64
	Store       string
	PurchasedAt *time.Time
	TotalCents  int64
	SubmittedBy string
	ImagePath   string
	Status      string
	ReceiptNo   string
	TraceNo     string
	ImageSHA256 string
	DedupKey    string
	CreatedAt   time.Time
	Items       []Item
}

type Item struct {
	ID             int64
	ReceiptID      int64
	Name           string
	Quantity       float64
	UnitPriceCents int64
	LineTotalCents int64
	TaxClass       string
	Position       int
	Tags           []string
}

type Extraction struct {
	ID               int64
	ReceiptID        int64
	Model            string
	RawResponse      json.RawMessage
	PromptTokens     int
	CompletionTokens int
	CostUSD          float64
	CreatedAt        time.Time
}

// CreateReceipt inserts a receipt plus its items and the extraction trace in one transaction.
func (s *Store) CreateReceipt(ctx context.Context, r *Receipt, ex *Extraction) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	var id int64
	err = tx.QueryRow(ctx,
		`INSERT INTO receipts (store, purchased_at, total_cents, submitted_by, image_path, status, receipt_no, trace_no, image_sha256, dedup_key)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING id`,
		r.Store, r.PurchasedAt, r.TotalCents, defaultStr(r.SubmittedBy, "Dennis"), r.ImagePath, defaultStr(r.Status, "extracted"),
		r.ReceiptNo, r.TraceNo, r.ImageSHA256, r.DedupKey,
	).Scan(&id)
	if err != nil {
		return 0, err
	}

	for i, it := range r.Items {
		if _, err := tx.Exec(ctx,
			`INSERT INTO receipt_items (receipt_id, name, quantity, unit_price_cents, line_total_cents, tax_class, position)
			 VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			id, it.Name, it.Quantity, it.UnitPriceCents, it.LineTotalCents, it.TaxClass, i,
		); err != nil {
			return 0, err
		}
	}

	if ex != nil {
		if _, err := tx.Exec(ctx,
			`INSERT INTO extractions (receipt_id, model, raw_response, prompt_tokens, completion_tokens, cost_usd)
			 VALUES ($1,$2,$3,$4,$5,$6)`,
			id, ex.Model, ex.RawResponse, ex.PromptTokens, ex.CompletionTokens, ex.CostUSD,
		); err != nil {
			return 0, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return id, nil
}

// FindByDedupKey returns the id of an existing receipt with the given dedup key,
// or 0 if none. An empty key never matches.
func (s *Store) FindByDedupKey(ctx context.Context, key string) (int64, error) {
	if key == "" {
		return 0, nil
	}
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM receipts WHERE dedup_key=$1 LIMIT 1`, key).Scan(&id)
	if err == pgx.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// FindByImageSHA returns the id of an existing receipt ingested from an image
// with the given content hash, or 0 if none. An empty hash never matches.
func (s *Store) FindByImageSHA(ctx context.Context, sha string) (int64, error) {
	if sha == "" {
		return 0, nil
	}
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM receipts WHERE image_sha256=$1 LIMIT 1`, sha).Scan(&id)
	if err == pgx.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// ListReceipts returns receipts newest-first (without items).
func (s *Store) ListReceipts(ctx context.Context) ([]Receipt, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT id, store, purchased_at, total_cents, submitted_by, image_path, status, created_at
		 FROM receipts ORDER BY purchased_at DESC NULLS LAST, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Receipt
	for rows.Next() {
		var r Receipt
		if err := rows.Scan(&r.ID, &r.Store, &r.PurchasedAt, &r.TotalCents, &r.SubmittedBy, &r.ImagePath, &r.Status, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetReceipt loads a receipt with its items and each item's tags.
func (s *Store) GetReceipt(ctx context.Context, id int64) (*Receipt, error) {
	var r Receipt
	err := s.pool.QueryRow(ctx,
		`SELECT id, store, purchased_at, total_cents, submitted_by, image_path, status, created_at
		 FROM receipts WHERE id=$1`, id,
	).Scan(&r.ID, &r.Store, &r.PurchasedAt, &r.TotalCents, &r.SubmittedBy, &r.ImagePath, &r.Status, &r.CreatedAt)
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx,
		`SELECT i.id, i.name, i.quantity, i.unit_price_cents, i.line_total_cents, i.tax_class, i.position,
		        COALESCE(array_remove(array_agg(t.name ORDER BY t.name), NULL), '{}')
		 FROM receipt_items i
		 LEFT JOIN item_tags it ON it.item_id = i.id
		 LEFT JOIN tags t ON t.id = it.tag_id
		 WHERE i.receipt_id=$1
		 GROUP BY i.id
		 ORDER BY i.position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var it Item
		it.ReceiptID = id
		if err := rows.Scan(&it.ID, &it.Name, &it.Quantity, &it.UnitPriceCents, &it.LineTotalCents, &it.TaxClass, &it.Position, &it.Tags); err != nil {
			return nil, err
		}
		r.Items = append(r.Items, it)
	}
	return &r, rows.Err()
}

// LatestExtraction returns the most recent extraction trace for a receipt.
func (s *Store) LatestExtraction(ctx context.Context, receiptID int64) (*Extraction, error) {
	var ex Extraction
	err := s.pool.QueryRow(ctx,
		`SELECT id, receipt_id, model, raw_response, prompt_tokens, completion_tokens, cost_usd, created_at
		 FROM extractions WHERE receipt_id=$1 ORDER BY id DESC LIMIT 1`, receiptID,
	).Scan(&ex.ID, &ex.ReceiptID, &ex.Model, &ex.RawResponse, &ex.PromptTokens, &ex.CompletionTokens, &ex.CostUSD, &ex.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &ex, nil
}

// UpdateReceiptHeader updates the editable header fields and marks it reviewed.
func (s *Store) UpdateReceiptHeader(ctx context.Context, id int64, store string, purchasedAt *time.Time, totalCents int64) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE receipts SET store=$2, purchased_at=$3, total_cents=$4, status='reviewed' WHERE id=$1`,
		id, store, purchasedAt, totalCents)
	return err
}

// UpdateItem updates one item's editable fields.
func (s *Store) UpdateItem(ctx context.Context, itemID int64, name string, qty float64, unitCents, lineCents int64, taxClass string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE receipt_items SET name=$2, quantity=$3, unit_price_cents=$4, line_total_cents=$5, tax_class=$6 WHERE id=$1`,
		itemID, name, qty, unitCents, lineCents, taxClass)
	return err
}

// AddItem inserts a new item onto an existing receipt (for corrections where the model missed a line).
func (s *Store) AddItem(ctx context.Context, receiptID int64, name string, qty float64, unitCents, lineCents int64, taxClass string) (int64, error) {
	var pos int
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(MAX(position)+1,0) FROM receipt_items WHERE receipt_id=$1`, receiptID).Scan(&pos)
	var id int64
	err := s.pool.QueryRow(ctx,
		`INSERT INTO receipt_items (receipt_id, name, quantity, unit_price_cents, line_total_cents, tax_class, position)
		 VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
		receiptID, name, qty, unitCents, lineCents, taxClass, pos).Scan(&id)
	return id, err
}

func (s *Store) DeleteItem(ctx context.Context, itemID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM receipt_items WHERE id=$1`, itemID)
	return err
}

// --- Tags ---

func (s *Store) ListTags(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT name FROM tags ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// AddTagToItem creates the tag if needed and links it to the item.
func (s *Store) AddTagToItem(ctx context.Context, itemID int64, tag string) error {
	var tagID int64
	err := s.pool.QueryRow(ctx,
		`INSERT INTO tags (name) VALUES ($1)
		 ON CONFLICT (name) DO UPDATE SET name=EXCLUDED.name RETURNING id`, tag,
	).Scan(&tagID)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx,
		`INSERT INTO item_tags (item_id, tag_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, itemID, tagID)
	return err
}

func (s *Store) RemoveTagFromItem(ctx context.Context, itemID int64, tag string) error {
	_, err := s.pool.Exec(ctx,
		`DELETE FROM item_tags WHERE item_id=$1 AND tag_id=(SELECT id FROM tags WHERE name=$2)`, itemID, tag)
	return err
}

// --- Reports ---

type MonthlySpend struct {
	Month      string // "2026-05"
	TotalCents int64
	Qty        float64
	Count      int
}

// SpendByItemName groups spend per month for items whose name matches (case-insensitive substring).
func (s *Store) SpendByItemName(ctx context.Context, query string) ([]MonthlySpend, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT to_char(date_trunc('month', r.purchased_at), 'YYYY-MM') AS month,
		        SUM(i.line_total_cents), SUM(i.quantity), COUNT(*)
		 FROM receipt_items i
		 JOIN receipts r ON r.id = i.receipt_id
		 WHERE r.purchased_at IS NOT NULL AND i.name ILIKE '%' || $1 || '%'
		 GROUP BY 1 ORDER BY 1`, query)
	if err != nil {
		return nil, err
	}
	return scanMonthly(rows)
}

// SpendByTag groups spend per month for items carrying the given tag.
func (s *Store) SpendByTag(ctx context.Context, tag string) ([]MonthlySpend, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT to_char(date_trunc('month', r.purchased_at), 'YYYY-MM') AS month,
		        SUM(i.line_total_cents), SUM(i.quantity), COUNT(*)
		 FROM receipt_items i
		 JOIN receipts r ON r.id = i.receipt_id
		 JOIN item_tags it ON it.item_id = i.id
		 JOIN tags t ON t.id = it.tag_id
		 WHERE r.purchased_at IS NOT NULL AND t.name = $1
		 GROUP BY 1 ORDER BY 1`, tag)
	if err != nil {
		return nil, err
	}
	return scanMonthly(rows)
}

// DistinctItemNames returns item names for report autocomplete/suggestions.
func (s *Store) DistinctItemNames(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT name FROM receipt_items ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

func scanMonthly(rows pgx.Rows) ([]MonthlySpend, error) {
	defer rows.Close()
	var out []MonthlySpend
	for rows.Next() {
		var m MonthlySpend
		if err := rows.Scan(&m.Month, &m.TotalCents, &m.Qty, &m.Count); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// --- Interactive analytics ---

// PeriodSpend is one time bucket of spend for the interactive timeline chart.
type PeriodSpend struct {
	Period     string `json:"period"`     // bucket label, e.g. "2026-05" (month) / "2026-05-22" (day/week start)
	Start      string `json:"start"`      // inclusive bucket start, ISO date
	End        string `json:"end"`        // exclusive bucket end, ISO date
	TotalCents int64  `json:"total_cents"`
}

// truncFor maps a granularity string to a safe date_trunc unit + label format.
// Falls back to month for anything unrecognized.
func truncFor(granularity string) (unit, label string) {
	switch granularity {
	case "day":
		return "day", "YYYY-MM-DD"
	case "week":
		return "week", "YYYY-MM-DD"
	default:
		return "month", "YYYY-MM"
	}
}

// SpendByPeriod returns total spend per time bucket (day/week/month). When
// itemFilter is non-empty, only line items whose name matches (case-insensitive
// substring) are counted, so the same chart can be narrowed to a single item.
func (s *Store) SpendByPeriod(ctx context.Context, granularity, itemFilter string) ([]PeriodSpend, error) {
	unit, label := truncFor(granularity)
	q := `SELECT to_char(date_trunc('` + unit + `', r.purchased_at), '` + label + `') AS period,
	             to_char(date_trunc('` + unit + `', r.purchased_at), 'YYYY-MM-DD') AS start,
	             to_char(date_trunc('` + unit + `', r.purchased_at) + interval '1 ` + unit + `', 'YYYY-MM-DD') AS finish,
	             SUM(i.line_total_cents)
	      FROM receipt_items i
	      JOIN receipts r ON r.id = i.receipt_id
	      WHERE r.purchased_at IS NOT NULL`
	args := []any{}
	if itemFilter != "" {
		q += ` AND i.name ILIKE '%' || $1 || '%'`
		args = append(args, itemFilter)
	}
	q += ` GROUP BY 1, 2, 3 ORDER BY 2`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PeriodSpend
	for rows.Next() {
		var p PeriodSpend
		if err := rows.Scan(&p.Period, &p.Start, &p.End, &p.TotalCents); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PeriodItem is an item line shown when drilling into a clicked timeline bucket.
type PeriodItem struct {
	Name       string  `json:"name"`
	Qty        float64 `json:"qty"`
	TotalCents int64   `json:"total_cents"`
	Count      int     `json:"count"`
}

// ItemsInPeriod lists item spend within [start, end) (ISO dates, end exclusive),
// grouped by lower-cased name, biggest first. An optional name filter narrows it.
func (s *Store) ItemsInPeriod(ctx context.Context, start, end, itemFilter string) ([]PeriodItem, error) {
	q := `SELECT min(i.name), SUM(i.quantity), SUM(i.line_total_cents), COUNT(*)
	      FROM receipt_items i
	      JOIN receipts r ON r.id = i.receipt_id
	      WHERE r.purchased_at >= $1::date AND r.purchased_at < $2::date`
	args := []any{start, end}
	if itemFilter != "" {
		q += ` AND i.name ILIKE '%' || $3 || '%'`
		args = append(args, itemFilter)
	}
	q += ` GROUP BY lower(i.name) ORDER BY SUM(i.line_total_cents) DESC`
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanPeriodItems(rows)
}

// TopSpend is one bar in the "top spenders" chart (an item name or a tag).
type TopSpend struct {
	Label      string  `json:"label"`
	Qty        float64 `json:"qty"`
	TotalCents int64   `json:"total_cents"`
	Count      int     `json:"count"`
}

// TopItems returns the biggest line-item spend grouped by lower-cased name over
// the window [from, to). Empty from/to means unbounded on that side.
func (s *Store) TopItems(ctx context.Context, from, to string, limit int) ([]TopSpend, error) {
	q := `SELECT min(i.name), SUM(i.quantity), SUM(i.line_total_cents), COUNT(*)
	      FROM receipt_items i
	      JOIN receipts r ON r.id = i.receipt_id
	      WHERE r.purchased_at IS NOT NULL`
	q, args := withDateWindow(q, from, to)
	q += ` GROUP BY lower(i.name) ORDER BY SUM(i.line_total_cents) DESC LIMIT ` + strconv.Itoa(clampLimit(limit))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanTopSpend(rows)
}

// TopTags returns the biggest spend grouped by tag over the window [from, to).
func (s *Store) TopTags(ctx context.Context, from, to string, limit int) ([]TopSpend, error) {
	q := `SELECT t.name, SUM(i.quantity), SUM(i.line_total_cents), COUNT(*)
	      FROM receipt_items i
	      JOIN receipts r ON r.id = i.receipt_id
	      JOIN item_tags it ON it.item_id = i.id
	      JOIN tags t ON t.id = it.tag_id
	      WHERE r.purchased_at IS NOT NULL`
	q, args := withDateWindow(q, from, to)
	q += ` GROUP BY t.name ORDER BY SUM(i.line_total_cents) DESC LIMIT ` + strconv.Itoa(clampLimit(limit))
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanTopSpend(rows)
}

// withDateWindow appends optional purchased_at bounds to a query, returning the
// query and positional args. Positional params start at $1 (no earlier args).
func withDateWindow(q, from, to string) (string, []any) {
	args := []any{}
	if from != "" {
		args = append(args, from)
		q += ` AND r.purchased_at >= $` + strconv.Itoa(len(args)) + `::date`
	}
	if to != "" {
		args = append(args, to)
		q += ` AND r.purchased_at < $` + strconv.Itoa(len(args)) + `::date`
	}
	return q, args
}

func clampLimit(n int) int {
	if n <= 0 {
		return 10
	}
	if n > 100 {
		return 100
	}
	return n
}

func scanPeriodItems(rows pgx.Rows) ([]PeriodItem, error) {
	defer rows.Close()
	var out []PeriodItem
	for rows.Next() {
		var it PeriodItem
		if err := rows.Scan(&it.Name, &it.Qty, &it.TotalCents, &it.Count); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func scanTopSpend(rows pgx.Rows) ([]TopSpend, error) {
	defer rows.Close()
	var out []TopSpend
	for rows.Next() {
		var t TopSpend
		if err := rows.Scan(&t.Label, &t.Qty, &t.TotalCents, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func defaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// --- Auth ---

type User struct {
	ID           int64
	Username     string
	PasswordHash string
	CreatedAt    time.Time
}

type Session struct {
	ID        string
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
	IP        string
	UserAgent string
}

// UserExists reports whether any user row exists with the given username.
func (s *Store) UserExists(ctx context.Context, username string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE username=$1)`, username).Scan(&exists)
	return exists, err
}

// CreateUser inserts a user with a pre-hashed password.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx,
		`INSERT INTO users (username, password_hash) VALUES ($1,$2) RETURNING id`,
		username, passwordHash).Scan(&id)
	return id, err
}

// GetUserByUsername returns the user or pgx.ErrNoRows if absent.
func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	var u User
	err := s.pool.QueryRow(ctx,
		`SELECT id, username, password_hash, created_at FROM users WHERE username=$1`, username,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// CreateSession persists a session row.
func (s *Store) CreateSession(ctx context.Context, sess *Session) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (id, user_id, expires_at, ip, user_agent) VALUES ($1,$2,$3,$4,$5)`,
		sess.ID, sess.UserID, sess.ExpiresAt, sess.IP, sess.UserAgent)
	return err
}

// GetSession returns a non-expired session or pgx.ErrNoRows.
func (s *Store) GetSession(ctx context.Context, id string) (*Session, error) {
	var sess Session
	err := s.pool.QueryRow(ctx,
		`SELECT id, user_id, created_at, expires_at, ip, user_agent
		 FROM sessions WHERE id=$1 AND expires_at > now()`, id,
	).Scan(&sess.ID, &sess.UserID, &sess.CreatedAt, &sess.ExpiresAt, &sess.IP, &sess.UserAgent)
	if err != nil {
		return nil, err
	}
	return &sess, nil
}

// GetUserByID returns the user by primary key or pgx.ErrNoRows.
func (s *Store) GetUserByID(ctx context.Context, id int64) (*User, error) {
	var u User
	err := s.pool.QueryRow(ctx,
		`SELECT id, username, password_hash, created_at FROM users WHERE id=$1`, id,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func (s *Store) DeleteSession(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id=$1`, id)
	return err
}

// DeleteExpiredSessions removes stale sessions and returns how many were deleted.
func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
