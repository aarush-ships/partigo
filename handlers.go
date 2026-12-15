package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const maxBodyBytes = 64 << 10

type api struct {
	store *store
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

// hostTokenFrom reads the host secret from the X-Host-Token header only.
// It is deliberately not accepted as a query parameter: URLs end up in server
// and proxy logs, browser history and Referer headers.
func hostTokenFrom(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("X-Host-Token"))
}

// Per-field limits (in characters) for guest-supplied text. Any visitor with
// the invite link can post, so keep a single request from storing pages of text.
var fieldLimits = map[string]int{
	"title": 200, "description": 5000, "location": 300, "host_name": 100,
	"starts_at": 64, "ends_at": 64, "name": 100, "note": 500,
	"category": 50, "author": 100, "body": 2000,
}

// checkLengths returns a 400-ready message for the first field over its limit.
func checkLengths(fields map[string]string) string {
	for name, v := range fields {
		if max, ok := fieldLimits[name]; ok && utf8.RuneCountInString(v) > max {
			return fmt.Sprintf("%s must be at most %d characters", name, max)
		}
	}
	return ""
}

func checkLengthPtrs(fields map[string]*string) string {
	m := map[string]string{}
	for k, v := range fields {
		if v != nil {
			m[k] = *v
		}
	}
	return checkLengths(m)
}

const (
	maxPlusOnes = 10
	maxCapacity = 10000
)

func clampPlusOnes(n int) int {
	if n < 0 {
		return 0
	}
	if n > maxPlusOnes {
		return maxPlusOnes
	}
	return n
}

// validCapacity reports whether c is an allowed capacity (0 means unlimited).
func validCapacity(c int) bool { return c >= 0 && c <= maxCapacity }

func validTheme(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "cobalt", "sage", "sunset", "ink":
		return strings.ToLower(strings.TrimSpace(t))
	default:
		return "ink"
	}
}

func (a *api) createEvent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title          string `json:"title"`
		Description    string `json:"description"`
		Location       string `json:"location"`
		HostName       string `json:"host_name"`
		StartsAt       string `json:"starts_at"`
		EndsAt         string `json:"ends_at"`
		Theme          string `json:"theme"`
		Capacity       int    `json:"capacity"`
		AllowPlusOnes  *bool  `json:"allow_plus_ones"`
		PotluckEnabled *bool  `json:"potluck_enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	body.HostName = strings.TrimSpace(body.HostName)
	body.StartsAt = strings.TrimSpace(body.StartsAt)
	if body.Title == "" || body.HostName == "" || body.StartsAt == "" {
		writeErr(w, http.StatusBadRequest, "title, host_name, and starts_at are required")
		return
	}
	if msg := checkLengths(map[string]string{
		"title": body.Title, "description": body.Description, "location": body.Location,
		"host_name": body.HostName, "starts_at": body.StartsAt, "ends_at": body.EndsAt,
	}); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if body.Capacity < 0 {
		body.Capacity = 0
	}
	if !validCapacity(body.Capacity) {
		writeErr(w, http.StatusBadRequest, "capacity must be between 0 and 10000")
		return
	}
	allowPlus := true
	if body.AllowPlusOnes != nil {
		allowPlus = *body.AllowPlusOnes
	}
	potluckOn := true
	if body.PotluckEnabled != nil {
		potluckOn = *body.PotluckEnabled
	}

	ev, err := a.store.createEvent(r.Context(), createEventInput{
		Title:          body.Title,
		Description:    strings.TrimSpace(body.Description),
		Location:       strings.TrimSpace(body.Location),
		HostName:       body.HostName,
		StartsAt:       body.StartsAt,
		EndsAt:         strings.TrimSpace(body.EndsAt),
		Theme:          validTheme(body.Theme),
		Capacity:       body.Capacity,
		AllowPlusOnes:  allowPlus,
		PotluckEnabled: potluckOn,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to create event")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"event":      ev,
		"host_token": ev.HostToken,
		"share_url":  "/e/" + ev.Slug,
		// The token goes in the fragment, which browsers never send to the server.
		"host_url": "/e/" + ev.Slug + "#host=" + ev.HostToken,
	})
}

func (a *api) getEvent(w http.ResponseWriter, r *http.Request) {
	detail, err := a.store.getEventDetail(r.Context(), r.PathValue("slug"), hostTokenFrom(r))
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to load event")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (a *api) updateEvent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title          *string `json:"title"`
		Description    *string `json:"description"`
		Location       *string `json:"location"`
		HostName       *string `json:"host_name"`
		StartsAt       *string `json:"starts_at"`
		EndsAt         *string `json:"ends_at"`
		Theme          *string `json:"theme"`
		Capacity       *int    `json:"capacity"`
		AllowPlusOnes  *bool   `json:"allow_plus_ones"`
		PotluckEnabled *bool   `json:"potluck_enabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	// Apply the same rules as createEvent, so an update cannot store an event
	// that could never have been created.
	for _, f := range []struct {
		name string
		v    *string
	}{{"title", body.Title}, {"host_name", body.HostName}, {"starts_at", body.StartsAt}} {
		if f.v == nil {
			continue
		}
		*f.v = strings.TrimSpace(*f.v)
		if *f.v == "" {
			writeErr(w, http.StatusBadRequest, f.name+" cannot be empty")
			return
		}
	}
	for _, v := range []*string{body.Description, body.Location, body.EndsAt} {
		if v != nil {
			*v = strings.TrimSpace(*v)
		}
	}
	if msg := checkLengthPtrs(map[string]*string{
		"title": body.Title, "description": body.Description, "location": body.Location,
		"host_name": body.HostName, "starts_at": body.StartsAt, "ends_at": body.EndsAt,
	}); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if body.Capacity != nil {
		if *body.Capacity < 0 {
			*body.Capacity = 0
		}
		if !validCapacity(*body.Capacity) {
			writeErr(w, http.StatusBadRequest, "capacity must be between 0 and 10000")
			return
		}
	}
	if body.Theme != nil {
		t := validTheme(*body.Theme)
		body.Theme = &t
	}
	ev, err := a.store.updateEvent(r.Context(), r.PathValue("slug"), hostTokenFrom(r), updateEventInput{
		Title: body.Title, Description: body.Description, Location: body.Location,
		HostName: body.HostName, StartsAt: body.StartsAt, EndsAt: body.EndsAt,
		Theme: body.Theme, Capacity: body.Capacity, AllowPlusOnes: body.AllowPlusOnes,
		PotluckEnabled: body.PotluckEnabled,
	})
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if errors.Is(err, errForbidden) {
		writeErr(w, http.StatusForbidden, "invalid host token")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to update event")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": ev})
}

func (a *api) deleteEvent(w http.ResponseWriter, r *http.Request) {
	err := a.store.deleteEvent(r.Context(), r.PathValue("slug"), hostTokenFrom(r))
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if errors.Is(err, errForbidden) {
		writeErr(w, http.StatusForbidden, "invalid host token")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to delete event")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func validateRSVPStatus(s string) bool {
	return s == "going" || s == "maybe" || s == "no"
}

func (a *api) createRSVP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		Status   string `json:"status"`
		PlusOnes int    `json:"plus_ones"`
		Note     string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Status = strings.ToLower(strings.TrimSpace(body.Status))
	if body.Name == "" || !validateRSVPStatus(body.Status) {
		writeErr(w, http.StatusBadRequest, "name and status (going|maybe|no) are required")
		return
	}
	if msg := checkLengths(map[string]string{"name": body.Name, "note": body.Note}); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	body.PlusOnes = clampPlusOnes(body.PlusOnes)

	rsvp, err := a.store.createRSVP(r.Context(), r.PathValue("slug"), rsvpInput{
		Name: body.Name, Status: body.Status, PlusOnes: body.PlusOnes, Note: strings.TrimSpace(body.Note),
	})
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to save RSVP")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"rsvp": rsvp, "edit_token": rsvp.EditToken})
}

func (a *api) updateRSVP(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name     string `json:"name"`
		Status   string `json:"status"`
		PlusOnes int    `json:"plus_ones"`
		Note     string `json:"note"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Status = strings.ToLower(strings.TrimSpace(body.Status))
	if body.Name == "" || !validateRSVPStatus(body.Status) {
		writeErr(w, http.StatusBadRequest, "name and status (going|maybe|no) are required")
		return
	}
	if msg := checkLengths(map[string]string{"name": body.Name, "note": body.Note}); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	body.PlusOnes = clampPlusOnes(body.PlusOnes)
	rsvp, err := a.store.updateRSVP(r.Context(), r.PathValue("editToken"), rsvpInput{
		Name: body.Name, Status: body.Status, PlusOnes: body.PlusOnes, Note: strings.TrimSpace(body.Note),
	})
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "rsvp not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to update RSVP")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rsvp": rsvp})
}

func (a *api) createPotluckItem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Category string `json:"category"`
		Title    string `json:"title"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	body.Title = strings.TrimSpace(body.Title)
	body.Category = strings.TrimSpace(body.Category)
	if body.Title == "" {
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	}
	if msg := checkLengths(map[string]string{"title": body.Title, "category": body.Category}); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	if body.Category == "" {
		body.Category = "Food"
	}
	item, err := a.store.createPotluckItem(r.Context(), r.PathValue("slug"), body.Category, body.Title)
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if errors.Is(err, errPotluckDisabled) {
		writeErr(w, http.StatusForbidden, "potluck disabled for this event")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to add potluck item")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"item": item})
}

func (a *api) claimPotluckItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid item id")
		return
	}
	var body struct {
		Name       string `json:"name"`
		ClaimToken string `json:"claim_token"`
		Unclaim    bool   `json:"unclaim"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	if !body.Unclaim && body.Name == "" {
		writeErr(w, http.StatusBadRequest, "name is required to claim an item")
		return
	}
	if msg := checkLengths(map[string]string{"name": body.Name}); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	item, err := a.store.claimPotluckItem(r.Context(), id, body.Name, strings.TrimSpace(body.ClaimToken), hostTokenFrom(r), body.Unclaim)
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "item not found")
		return
	}
	if errors.Is(err, errAlreadyClaimed) {
		writeErr(w, http.StatusConflict, "item already claimed")
		return
	}
	if errors.Is(err, errForbidden) {
		writeErr(w, http.StatusForbidden, "invalid claim or host token")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to update item")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"item": item, "claim_token": item.ClaimToken})
}

func (a *api) deletePotluckItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid item id")
		return
	}
	err = a.store.deletePotluckItem(r.Context(), id, hostTokenFrom(r))
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "item not found")
		return
	}
	if errors.Is(err, errForbidden) {
		writeErr(w, http.StatusForbidden, "invalid host token")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to delete item")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *api) createComment(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Author string `json:"author"`
		Body   string `json:"body"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	body.Author = strings.TrimSpace(body.Author)
	body.Body = strings.TrimSpace(body.Body)
	if body.Author == "" || body.Body == "" {
		writeErr(w, http.StatusBadRequest, "author and body are required")
		return
	}
	if msg := checkLengths(map[string]string{"author": body.Author, "body": body.Body}); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	c, err := a.store.createComment(r.Context(), r.PathValue("slug"), body.Author, body.Body)
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to post comment")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"comment": c})
}

var icsNewlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")

func icsEscape(s string) string {
	// Normalise CR/CRLF first: a bare CR is a line break to many calendar
	// clients, so leaving it in lets a title inject extra ICS properties.
	s = icsNewlines.Replace(s)
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	r := strings.NewReplacer("\\", "\\\\", "\n", "\\n", ",", "\\,", ";", "\\;")
	return r.Replace(s)
}

// icsFold splits a content line into 75-octet chunks (RFC 5545 section 3.1)
// without cutting a UTF-8 sequence in half.
func icsFold(line string) string {
	const limit = 75
	if len(line) <= limit {
		return line
	}
	var b strings.Builder
	width := limit
	cur := 0
	for _, r := range line {
		n := utf8.RuneLen(r)
		if cur+n > width {
			b.WriteString("\r\n ")
			cur = 0
			width = limit - 1 // continuation lines start with a space
		}
		b.WriteRune(r)
		cur += n
	}
	return b.String()
}

func parseEventTime(raw string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func (a *api) downloadICS(w http.ResponseWriter, r *http.Request) {
	ev, err := a.store.getEventBySlug(r.Context(), r.PathValue("slug"))
	if errors.Is(err, errNotFound) {
		writeErr(w, http.StatusNotFound, "event not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to load event")
		return
	}

	start, ok := parseEventTime(ev.StartsAt)
	if !ok {
		start = time.Now().UTC()
	}
	end, ok := parseEventTime(ev.EndsAt)
	if !ok || !end.After(start) {
		end = start.Add(2 * time.Hour)
	}

	lines := []string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//PartiGo//Single-Binary RSVP//EN",
		"BEGIN:VEVENT",
		fmt.Sprintf("UID:%s@partigo", ev.Slug),
		fmt.Sprintf("DTSTAMP:%s", time.Now().UTC().Format("20060102T150405Z")),
		fmt.Sprintf("DTSTART:%s", start.Format("20060102T150405Z")),
		fmt.Sprintf("DTEND:%s", end.Format("20060102T150405Z")),
		fmt.Sprintf("SUMMARY:%s", icsEscape(ev.Title)),
		fmt.Sprintf("LOCATION:%s", icsEscape(ev.Location)),
		fmt.Sprintf("DESCRIPTION:%s", icsEscape(ev.Description)),
		"END:VEVENT",
		"END:VCALENDAR",
	}
	for i, ln := range lines {
		lines[i] = icsFold(ln)
	}
	ics := strings.Join(append(lines, ""), "\r\n")

	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.ics"`, ev.Slug))
	_, _ = w.Write([]byte(ics))
}
