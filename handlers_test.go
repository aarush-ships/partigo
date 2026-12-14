package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func setupTestServer(t *testing.T) http.Handler {
	t.Helper()
	st, err := openDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("openDB: %v", err)
	}
	t.Cleanup(func() { _ = st.close() })
	return newMux(st)
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any, hostToken string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if hostToken != "" {
		req.Header.Set("X-Host-Token", hostToken)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestEventWaitlistPotluckAndICS(t *testing.T) {
	h := setupTestServer(t)

	rec := doJSON(t, h, "POST", "/api/events", map[string]any{
		"title":     "Roof Taco Night",
		"host_name": "Aarush",
		"starts_at": "2026-12-12T19:00:00Z",
		"location":  "Terrace",
		"capacity":  3,
	}, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create event: got %d (%s)", rec.Code, rec.Body.String())
	}
	var created struct {
		Event     Event  `json:"event"`
		HostToken string `json:"host_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	slug := created.Event.Slug

	r1 := doJSON(t, h, "POST", "/api/events/"+slug+"/rsvp", map[string]any{
		"name": "Maya", "status": "going", "plus_ones": 1,
	}, "")
	var rsvp1 struct {
		RSVP      RSVP   `json:"rsvp"`
		EditToken string `json:"edit_token"`
	}
	_ = json.Unmarshal(r1.Body.Bytes(), &rsvp1)
	if rsvp1.RSVP.Status != "going" {
		t.Fatalf("expected going, got %s", rsvp1.RSVP.Status)
	}

	r2 := doJSON(t, h, "POST", "/api/events/"+slug+"/rsvp", map[string]any{
		"name": "Dev", "status": "going", "plus_ones": 1,
	}, "")
	var rsvp2 struct {
		RSVP RSVP `json:"rsvp"`
	}
	_ = json.Unmarshal(r2.Body.Bytes(), &rsvp2)
	if rsvp2.RSVP.Status != "waitlist" {
		t.Fatalf("expected waitlist when exceeding capacity 3, got %s", rsvp2.RSVP.Status)
	}

	// Maya drops out -> Dev should be promoted automatically
	doJSON(t, h, "PUT", "/api/rsvps/"+rsvp1.EditToken, map[string]any{
		"name": "Maya", "status": "no", "plus_ones": 0,
	}, "")
	detRec := doJSON(t, h, "GET", "/api/events/"+slug, nil, created.HostToken)
	var detail eventDetail
	_ = json.Unmarshal(detRec.Body.Bytes(), &detail)
	if !detail.IsHost || detail.Stats.GoingHeadcount != 2 || detail.Stats.WaitlistCount != 0 {
		t.Fatalf("unexpected stats after promotion: %+v", detail.Stats)
	}

	// Potluck claim & conflict
	pRec := doJSON(t, h, "POST", "/api/events/"+slug+"/potluck", map[string]any{
		"category": "Mains", "title": "Guacamole",
	}, "")
	var pItem struct {
		Item PotluckItem `json:"item"`
	}
	_ = json.Unmarshal(pRec.Body.Bytes(), &pItem)
	c1 := doJSON(t, h, "POST", fmt.Sprintf("/api/potluck/%d/claim", pItem.Item.ID), map[string]any{"name": "Dev"}, "")
	if c1.Code != http.StatusOK {
		t.Fatalf("expected claim 200, got %d", c1.Code)
	}
	c2 := doJSON(t, h, "POST", fmt.Sprintf("/api/potluck/%d/claim", pItem.Item.ID), map[string]any{"name": "Sam"}, "")
	if c2.Code != http.StatusConflict {
		t.Fatalf("expected claim 409, got %d", c2.Code)
	}

	// ICS download
	icsRec := doJSON(t, h, "GET", "/api/events/"+slug+"/event.ics", nil, "")
	if icsRec.Code != http.StatusOK || !strings.Contains(icsRec.Body.String(), "SUMMARY:Roof Taco Night") {
		t.Fatalf("invalid ICS response: %d %s", icsRec.Code, icsRec.Body.String())
	}
}

func createTestEvent(t *testing.T, h http.Handler) (slug, hostToken, hostURL string) {
	t.Helper()
	rec := doJSON(t, h, "POST", "/api/events", map[string]any{
		"title": "Board Games", "host_name": "Aarush", "starts_at": "2026-12-20T18:00:00Z", "capacity": 10,
	}, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create event: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Event     Event  `json:"event"`
		HostToken string `json:"host_token"`
		HostURL   string `json:"host_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Event.Slug, out.HostToken, out.HostURL
}

func TestHostTokenNotAcceptedFromQuery(t *testing.T) {
	h := setupTestServer(t)
	slug, tok, hostURL := createTestEvent(t, h)
	if strings.Contains(hostURL, "?host=") || !strings.Contains(hostURL, "#host=") {
		t.Fatalf("host_url should carry the token in the fragment, got %q", hostURL)
	}
	rec := doJSON(t, h, "PATCH", "/api/events/"+slug+"?host="+tok, map[string]any{"title": "Hijacked"}, "")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("query-string host token must be rejected, got %d", rec.Code)
	}
	rec = doJSON(t, h, "PATCH", "/api/events/"+slug, map[string]any{"title": "Renamed"}, tok)
	if rec.Code != http.StatusOK {
		t.Fatalf("header host token should work, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestUpdateEventValidatesLikeCreate(t *testing.T) {
	h := setupTestServer(t)
	slug, tok, _ := createTestEvent(t, h)
	for _, body := range []map[string]any{
		{"title": "   "},
		{"host_name": ""},
		{"starts_at": ""},
		{"capacity": 1_000_000},
	} {
		if rec := doJSON(t, h, "PATCH", "/api/events/"+slug, body, tok); rec.Code != http.StatusBadRequest {
			t.Fatalf("update %v: expected 400, got %d", body, rec.Code)
		}
	}
}

func TestUpdateRSVPCapsPlusOnes(t *testing.T) {
	h := setupTestServer(t)
	slug, _, _ := createTestEvent(t, h)
	rec := doJSON(t, h, "POST", "/api/events/"+slug+"/rsvp", map[string]any{"name": "Maya", "status": "maybe"}, "")
	var created struct {
		EditToken string `json:"edit_token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	rec = doJSON(t, h, "PUT", "/api/rsvps/"+created.EditToken, map[string]any{"name": "Maya", "status": "maybe", "plus_ones": 500}, "")
	var updated struct {
		RSVP RSVP `json:"rsvp"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &updated)
	if updated.RSVP.PlusOnes != maxPlusOnes {
		t.Fatalf("plus_ones should be capped at %d on update, got %d", maxPlusOnes, updated.RSVP.PlusOnes)
	}
}

func TestWriteLimiter(t *testing.T) {
	st, err := openDB(filepath.Join(t.TempDir(), "rl.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.close() })
	lim := newWriteLimiter(2, time.Minute)
	now := time.Unix(1_800_000_000, 0)
	lim.now = func() time.Time { return now }
	h := lim.middleware(newMux(st))
	body := map[string]any{"title": "x", "host_name": "y", "starts_at": "2026-12-20T18:00:00Z"}
	for i := 0; i < 2; i++ {
		if rec := doJSON(t, h, "POST", "/api/events", body, ""); rec.Code != http.StatusCreated {
			t.Fatalf("write %d: got %d", i, rec.Code)
		}
	}
	if rec := doJSON(t, h, "POST", "/api/events", body, ""); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("third write should be limited, got %d", rec.Code)
	}
	if rec := doJSON(t, h, "GET", "/", nil, ""); rec.Code != http.StatusOK {
		t.Fatalf("reads must not be limited, got %d", rec.Code)
	}
	now = now.Add(time.Minute)
	if rec := doJSON(t, h, "POST", "/api/events", body, ""); rec.Code != http.StatusCreated {
		t.Fatalf("limit should reset after the window, got %d", rec.Code)
	}
}
