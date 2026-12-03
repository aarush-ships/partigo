package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var (
	errNotFound        = errors.New("not found")
	errAlreadyClaimed  = errors.New("already claimed")
	errForbidden       = errors.New("forbidden")
	errPotluckDisabled = errors.New("potluck disabled")
)

type store struct {
	db *sql.DB
}

type Event struct {
	ID             int64  `json:"id"`
	Slug           string `json:"slug"`
	HostToken      string `json:"-"`
	Title          string `json:"title"`
	Description    string `json:"description"`
	Location       string `json:"location"`
	HostName       string `json:"host_name"`
	StartsAt       string `json:"starts_at"`
	EndsAt         string `json:"ends_at"`
	Theme          string `json:"theme"`
	Capacity       int    `json:"capacity"`
	AllowPlusOnes  bool   `json:"allow_plus_ones"`
	PotluckEnabled bool   `json:"potluck_enabled"`
	CreatedAt      string `json:"created_at"`
}

type RSVP struct {
	ID        int64  `json:"id"`
	EventID   int64  `json:"-"`
	EditToken string `json:"-"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	PlusOnes  int    `json:"plus_ones"`
	Note      string `json:"note"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type PotluckItem struct {
	ID         int64  `json:"id"`
	EventID    int64  `json:"-"`
	Category   string `json:"category"`
	Title      string `json:"title"`
	ClaimedBy  string `json:"claimed_by"`
	ClaimToken string `json:"-"`
	CreatedAt  string `json:"created_at"`
}

type Comment struct {
	ID        int64  `json:"id"`
	EventID   int64  `json:"-"`
	Author    string `json:"author"`
	Body      string `json:"body"`
	CreatedAt string `json:"created_at"`
}

type RSVPStats struct {
	GoingCount        int `json:"going_count"`
	GoingHeadcount    int `json:"going_headcount"`
	MaybeCount        int `json:"maybe_count"`
	NoCount           int `json:"no_count"`
	WaitlistCount     int `json:"waitlist_count"`
	WaitlistHeadcount int `json:"waitlist_headcount"`
}

type eventDetail struct {
	Event    Event         `json:"event"`
	Stats    RSVPStats     `json:"stats"`
	RSVPs    []RSVP        `json:"rsvps"`
	Potluck  []PotluckItem `json:"potluck"`
	Comments []Comment     `json:"comments"`
	IsHost   bool          `json:"is_host"`
}

type createEventInput struct {
	Title          string
	Description    string
	Location       string
	HostName       string
	StartsAt       string
	EndsAt         string
	Theme          string
	Capacity       int
	AllowPlusOnes  bool
	PotluckEnabled bool
}

type updateEventInput struct {
	Title          *string
	Description    *string
	Location       *string
	HostName       *string
	StartsAt       *string
	EndsAt         *string
	Theme          *string
	Capacity       *int
	AllowPlusOnes  *bool
	PotluckEnabled *bool
}

type rsvpInput struct {
	Name     string
	Status   string
	PlusOnes int
	Note     string
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	slug TEXT NOT NULL UNIQUE,
	host_token TEXT NOT NULL,
	title TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	location TEXT NOT NULL DEFAULT '',
	host_name TEXT NOT NULL,
	starts_at TEXT NOT NULL,
	ends_at TEXT NOT NULL DEFAULT '',
	theme TEXT NOT NULL DEFAULT 'ink',
	capacity INTEGER NOT NULL DEFAULT 0,
	allow_plus_ones INTEGER NOT NULL DEFAULT 1,
	potluck_enabled INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS rsvps (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	event_id INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
	edit_token TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL,
	status TEXT NOT NULL,
	plus_ones INTEGER NOT NULL DEFAULT 0,
	note TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS potluck_items (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	event_id INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
	category TEXT NOT NULL DEFAULT 'Food',
	title TEXT NOT NULL,
	claimed_by TEXT NOT NULL DEFAULT '',
	claim_token TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS comments (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	event_id INTEGER NOT NULL REFERENCES events(id) ON DELETE CASCADE,
	author TEXT NOT NULL,
	body TEXT NOT NULL,
	created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_rsvps_event_id ON rsvps(event_id);
CREATE INDEX IF NOT EXISTS idx_potluck_event_id ON potluck_items(event_id);
CREATE INDEX IF NOT EXISTS idx_comments_event_id ON comments(event_id);
`

func openDB(path string) (*store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	for _, p := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA foreign_keys=ON;",
		"PRAGMA busy_timeout=5000;",
	} {
		if _, err := db.Exec(p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("pragma %s: %w", p, err)
		}
	}

	if _, err := db.Exec(schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	return &store{db: db}, nil
}

func (s *store) close() error {
	return s.db.Close()
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func generateSlug(title string) (string, error) {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 28 {
			break
		}
	}
	base := strings.Trim(b.String(), "-")
	if base == "" {
		base = "event"
	}
	suffix, err := randomHex(3)
	if err != nil {
		return "", err
	}
	return base + "-" + suffix, nil
}

func tokensMatch(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func scanEvent(row interface{ Scan(...any) error }) (Event, error) {
	var e Event
	var allowPlus, potluck int
	err := row.Scan(
		&e.ID, &e.Slug, &e.HostToken, &e.Title, &e.Description, &e.Location,
		&e.HostName, &e.StartsAt, &e.EndsAt, &e.Theme, &e.Capacity,
		&allowPlus, &potluck, &e.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, errNotFound
	}
	if err != nil {
		return Event{}, err
	}
	e.AllowPlusOnes = allowPlus != 0
	e.PotluckEnabled = potluck != 0
	return e, nil
}

func (s *store) createEvent(ctx context.Context, in createEventInput) (Event, error) {
	slug, err := generateSlug(in.Title)
	if err != nil {
		return Event{}, err
	}
	hostToken, err := randomHex(16)
	if err != nil {
		return Event{}, err
	}
	created := nowRFC3339()

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO events (
			slug, host_token, title, description, location, host_name,
			starts_at, ends_at, theme, capacity, allow_plus_ones, potluck_enabled, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		slug, hostToken, in.Title, in.Description, in.Location, in.HostName,
		in.StartsAt, in.EndsAt, in.Theme, in.Capacity,
		boolToInt(in.AllowPlusOnes), boolToInt(in.PotluckEnabled), created,
	)
	if err != nil {
		return Event{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Event{}, err
	}

	return Event{
		ID: id, Slug: slug, HostToken: hostToken, Title: in.Title,
		Description: in.Description, Location: in.Location, HostName: in.HostName,
		StartsAt: in.StartsAt, EndsAt: in.EndsAt, Theme: in.Theme,
		Capacity: in.Capacity, AllowPlusOnes: in.AllowPlusOnes,
		PotluckEnabled: in.PotluckEnabled, CreatedAt: created,
	}, nil
}

func (s *store) getEventBySlug(ctx context.Context, slug string) (Event, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, slug, host_token, title, description, location, host_name,
		       starts_at, ends_at, theme, capacity, allow_plus_ones, potluck_enabled, created_at
		FROM events WHERE slug = ?`, slug)
	return scanEvent(row)
}

func (s *store) updateEvent(ctx context.Context, slug, hostToken string, in updateEventInput) (Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
		SELECT id, slug, host_token, title, description, location, host_name,
		       starts_at, ends_at, theme, capacity, allow_plus_ones, potluck_enabled, created_at
		FROM events WHERE slug = ?`, slug)
	ev, err := scanEvent(row)
	if err != nil {
		return Event{}, err
	}
	if !tokensMatch(ev.HostToken, hostToken) {
		return Event{}, errForbidden
	}

	if in.Title != nil { ev.Title = *in.Title }
	if in.Description != nil { ev.Description = *in.Description }
	if in.Location != nil { ev.Location = *in.Location }
	if in.HostName != nil { ev.HostName = *in.HostName }
	if in.StartsAt != nil { ev.StartsAt = *in.StartsAt }
	if in.EndsAt != nil { ev.EndsAt = *in.EndsAt }
	if in.Theme != nil { ev.Theme = *in.Theme }
	capacityChanged := false
	if in.Capacity != nil && *in.Capacity != ev.Capacity {
		ev.Capacity = *in.Capacity
		capacityChanged = true
	}
	if in.AllowPlusOnes != nil { ev.AllowPlusOnes = *in.AllowPlusOnes }
	if in.PotluckEnabled != nil { ev.PotluckEnabled = *in.PotluckEnabled }

	_, err = tx.ExecContext(ctx, `
		UPDATE events
		SET title = ?, description = ?, location = ?, host_name = ?,
		    starts_at = ?, ends_at = ?, theme = ?, capacity = ?,
		    allow_plus_ones = ?, potluck_enabled = ?
		WHERE id = ?`,
		ev.Title, ev.Description, ev.Location, ev.HostName,
		ev.StartsAt, ev.EndsAt, ev.Theme, ev.Capacity,
		boolToInt(ev.AllowPlusOnes), boolToInt(ev.PotluckEnabled), ev.ID,
	)
	if err != nil {
		return Event{}, err
	}

	if capacityChanged {
		if err := promoteWaitlistTx(ctx, tx, ev.ID, ev.Capacity); err != nil {
			return Event{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	return ev, nil
}

func (s *store) deleteEvent(ctx context.Context, slug, hostToken string) error {
	ev, err := s.getEventBySlug(ctx, slug)
	if err != nil {
		return err
	}
	if !tokensMatch(ev.HostToken, hostToken) {
		return errForbidden
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM events WHERE id = ?`, ev.ID)
	return err
}

func (s *store) getEventDetail(ctx context.Context, slug, hostToken string) (eventDetail, error) {
	ev, err := s.getEventBySlug(ctx, slug)
	if err != nil {
		return eventDetail{}, err
	}

	rsvps := make([]RSVP, 0)
	var stats RSVPStats
	rRows, err := s.db.QueryContext(ctx, `
		SELECT id, event_id, edit_token, name, status, plus_ones, note, created_at, updated_at
		FROM rsvps WHERE event_id = ?
		ORDER BY created_at ASC, id ASC`, ev.ID)
	if err != nil {
		return eventDetail{}, err
	}
	defer rRows.Close()
	for rRows.Next() {
		var r RSVP
		if err := rRows.Scan(&r.ID, &r.EventID, &r.EditToken, &r.Name, &r.Status, &r.PlusOnes, &r.Note, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return eventDetail{}, err
		}
		rsvps = append(rsvps, r)
		switch r.Status {
		case "going":
			stats.GoingCount++
			stats.GoingHeadcount += 1 + r.PlusOnes
		case "maybe":
			stats.MaybeCount++
		case "no":
			stats.NoCount++
		case "waitlist":
			stats.WaitlistCount++
			stats.WaitlistHeadcount += 1 + r.PlusOnes
		}
	}

	potluck := make([]PotluckItem, 0)
	pRows, err := s.db.QueryContext(ctx, `
		SELECT id, event_id, category, title, claimed_by, claim_token, created_at
		FROM potluck_items WHERE event_id = ?
		ORDER BY category ASC, id ASC`, ev.ID)
	if err != nil {
		return eventDetail{}, err
	}
	defer pRows.Close()
	for pRows.Next() {
		var p PotluckItem
		if err := pRows.Scan(&p.ID, &p.EventID, &p.Category, &p.Title, &p.ClaimedBy, &p.ClaimToken, &p.CreatedAt); err != nil {
			return eventDetail{}, err
		}
		potluck = append(potluck, p)
	}

	comments := make([]Comment, 0)
	cRows, err := s.db.QueryContext(ctx, `
		SELECT id, event_id, author, body, created_at
		FROM comments WHERE event_id = ?
		ORDER BY created_at DESC, id DESC`, ev.ID)
	if err != nil {
		return eventDetail{}, err
	}
	defer cRows.Close()
	for cRows.Next() {
		var c Comment
		if err := cRows.Scan(&c.ID, &c.EventID, &c.Author, &c.Body, &c.CreatedAt); err != nil {
			return eventDetail{}, err
		}
		comments = append(comments, c)
	}

	return eventDetail{
		Event:    ev,
		Stats:    stats,
		RSVPs:    rsvps,
		Potluck:  potluck,
		Comments: comments,
		IsHost:   tokensMatch(ev.HostToken, hostToken),
	}, nil
}

func goingHeadcountTx(ctx context.Context, tx *sql.Tx, eventID, excludeRSVPID int64) (int, error) {
	var used int
	err := tx.QueryRowContext(ctx, `
		SELECT COALESCE(SUM(1 + plus_ones), 0)
		FROM rsvps
		WHERE event_id = ? AND status = 'going' AND id != ?`,
		eventID, excludeRSVPID,
	).Scan(&used)
	return used, err
}

func promoteWaitlistTx(ctx context.Context, tx *sql.Tx, eventID int64, capacity int) error {
	now := nowRFC3339()
	if capacity <= 0 {
		_, err := tx.ExecContext(ctx, `
			UPDATE rsvps SET status = 'going', updated_at = ?
			WHERE event_id = ? AND status = 'waitlist'`, now, eventID)
		return err
	}

	used, err := goingHeadcountTx(ctx, tx, eventID, 0)
	if err != nil {
		return err
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT id, plus_ones FROM rsvps
		WHERE event_id = ? AND status = 'waitlist'
		ORDER BY created_at ASC, id ASC`, eventID)
	if err != nil {
		return err
	}
	type candidate struct {
		id       int64
		plusOnes int
	}
	var waiting []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.plusOnes); err != nil {
			_ = rows.Close()
			return err
		}
		waiting = append(waiting, c)
	}
	_ = rows.Close()

	for _, c := range waiting {
		seats := 1 + c.plusOnes
		if used+seats <= capacity {
			if _, err := tx.ExecContext(ctx, `
				UPDATE rsvps SET status = 'going', updated_at = ?
				WHERE id = ?`, now, c.id); err != nil {
				return err
			}
			used += seats
		}
	}
	return nil
}

func (s *store) createRSVP(ctx context.Context, slug string, in rsvpInput) (RSVP, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RSVP{}, err
	}
	defer func() { _ = tx.Rollback() }()

	row := tx.QueryRowContext(ctx, `
		SELECT id, slug, host_token, title, description, location, host_name,
		       starts_at, ends_at, theme, capacity, allow_plus_ones, potluck_enabled, created_at
		FROM events WHERE slug = ?`, slug)
	ev, err := scanEvent(row)
	if err != nil {
		return RSVP{}, err
	}

	plusOnes := in.PlusOnes
	if !ev.AllowPlusOnes || in.Status == "no" {
		plusOnes = 0
	}

	status := in.Status
	if status == "going" && ev.Capacity > 0 {
		used, err := goingHeadcountTx(ctx, tx, ev.ID, 0)
		if err != nil {
			return RSVP{}, err
		}
		if used+1+plusOnes > ev.Capacity {
			status = "waitlist"
		}
	}

	editToken, err := randomHex(16)
	if err != nil {
		return RSVP{}, err
	}
	now := nowRFC3339()

	res, err := tx.ExecContext(ctx, `
		INSERT INTO rsvps (event_id, edit_token, name, status, plus_ones, note, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.ID, editToken, in.Name, status, plusOnes, in.Note, now, now,
	)
	if err != nil {
		return RSVP{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return RSVP{}, err
	}
	if err := tx.Commit(); err != nil {
		return RSVP{}, err
	}

	return RSVP{
		ID: id, EventID: ev.ID, EditToken: editToken, Name: in.Name,
		Status: status, PlusOnes: plusOnes, Note: in.Note, CreatedAt: now, UpdatedAt: now,
	}, nil
}

func (s *store) updateRSVP(ctx context.Context, editToken string, in rsvpInput) (RSVP, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return RSVP{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var cur RSVP
	err = tx.QueryRowContext(ctx, `
		SELECT id, event_id, edit_token, name, status, plus_ones, note, created_at, updated_at
		FROM rsvps WHERE edit_token = ?`, editToken).
		Scan(&cur.ID, &cur.EventID, &cur.EditToken, &cur.Name, &cur.Status, &cur.PlusOnes, &cur.Note, &cur.CreatedAt, &cur.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return RSVP{}, errNotFound
	}
	if err != nil {
		return RSVP{}, err
	}

	var capacity, allowPlus int
	if err := tx.QueryRowContext(ctx, `SELECT capacity, allow_plus_ones FROM events WHERE id = ?`, cur.EventID).
		Scan(&capacity, &allowPlus); err != nil {
		return RSVP{}, err
	}

	plusOnes := in.PlusOnes
	if allowPlus == 0 || in.Status == "no" {
		plusOnes = 0
	}

	status := in.Status
	if status == "going" && capacity > 0 {
		used, err := goingHeadcountTx(ctx, tx, cur.EventID, cur.ID)
		if err != nil {
			return RSVP{}, err
		}
		if used+1+plusOnes > capacity {
			status = "waitlist"
		}
	}

	now := nowRFC3339()
	if _, err := tx.ExecContext(ctx, `
		UPDATE rsvps SET name = ?, status = ?, plus_ones = ?, note = ?, updated_at = ?
		WHERE id = ?`,
		in.Name, status, plusOnes, in.Note, now, cur.ID,
	); err != nil {
		return RSVP{}, err
	}

	if err := promoteWaitlistTx(ctx, tx, cur.EventID, capacity); err != nil {
		return RSVP{}, err
	}

	err = tx.QueryRowContext(ctx, `
		SELECT id, event_id, edit_token, name, status, plus_ones, note, created_at, updated_at
		FROM rsvps WHERE id = ?`, cur.ID).
		Scan(&cur.ID, &cur.EventID, &cur.EditToken, &cur.Name, &cur.Status, &cur.PlusOnes, &cur.Note, &cur.CreatedAt, &cur.UpdatedAt)
	if err != nil {
		return RSVP{}, err
	}
	if err := tx.Commit(); err != nil {
		return RSVP{}, err
	}
	return cur, nil
}

func (s *store) createPotluckItem(ctx context.Context, slug, category, title string) (PotluckItem, error) {
	ev, err := s.getEventBySlug(ctx, slug)
	if err != nil {
		return PotluckItem{}, err
	}
	if !ev.PotluckEnabled {
		return PotluckItem{}, errPotluckDisabled
	}

	now := nowRFC3339()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO potluck_items (event_id, category, title, created_at)
		VALUES (?, ?, ?, ?)`, ev.ID, category, title, now)
	if err != nil {
		return PotluckItem{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return PotluckItem{}, err
	}
	return PotluckItem{ID: id, EventID: ev.ID, Category: category, Title: title, CreatedAt: now}, nil
}

func (s *store) claimPotluckItem(ctx context.Context, id int64, name, claimToken, hostToken string, unclaim bool) (PotluckItem, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PotluckItem{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var item PotluckItem
	var eventHostToken string
	err = tx.QueryRowContext(ctx, `
		SELECT p.id, p.event_id, p.category, p.title, p.claimed_by, p.claim_token, p.created_at, e.host_token
		FROM potluck_items p
		JOIN events e ON e.id = p.event_id
		WHERE p.id = ?`, id).
		Scan(&item.ID, &item.EventID, &item.Category, &item.Title, &item.ClaimedBy, &item.ClaimToken, &item.CreatedAt, &eventHostToken)
	if errors.Is(err, sql.ErrNoRows) {
		return PotluckItem{}, errNotFound
	}
	if err != nil {
		return PotluckItem{}, err
	}

	if unclaim {
		if item.ClaimedBy == "" {
			return item, nil
		}
		if !tokensMatch(item.ClaimToken, claimToken) && !tokensMatch(eventHostToken, hostToken) {
			return PotluckItem{}, errForbidden
		}
		if _, err := tx.ExecContext(ctx, `UPDATE potluck_items SET claimed_by = '', claim_token = '' WHERE id = ?`, item.ID); err != nil {
			return PotluckItem{}, err
		}
		item.ClaimedBy = ""
		item.ClaimToken = ""
		return item, tx.Commit()
	}

	if item.ClaimedBy != "" {
		return PotluckItem{}, errAlreadyClaimed
	}
	tok, err := randomHex(12)
	if err != nil {
		return PotluckItem{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE potluck_items SET claimed_by = ?, claim_token = ? WHERE id = ?`, name, tok, item.ID); err != nil {
		return PotluckItem{}, err
	}
	item.ClaimedBy = name
	item.ClaimToken = tok
	return item, tx.Commit()
}

func (s *store) deletePotluckItem(ctx context.Context, id int64, hostToken string) error {
	var eventHostToken string
	err := s.db.QueryRowContext(ctx, `
		SELECT e.host_token
		FROM potluck_items p
		JOIN events e ON e.id = p.event_id
		WHERE p.id = ?`, id).Scan(&eventHostToken)
	if errors.Is(err, sql.ErrNoRows) {
		return errNotFound
	}
	if err != nil {
		return err
	}
	if !tokensMatch(eventHostToken, hostToken) {
		return errForbidden
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM potluck_items WHERE id = ?`, id)
	return err
}

func (s *store) createComment(ctx context.Context, slug, author, body string) (Comment, error) {
	ev, err := s.getEventBySlug(ctx, slug)
	if err != nil {
		return Comment{}, err
	}
	now := nowRFC3339()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO comments (event_id, author, body, created_at)
		VALUES (?, ?, ?, ?)`, ev.ID, author, body, now)
	if err != nil {
		return Comment{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Comment{}, err
	}
	return Comment{ID: id, EventID: ev.ID, Author: author, Body: body, CreatedAt: now}, nil
}
