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
	var pItem struct{ Item PotluckItem `json:"item"` }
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
