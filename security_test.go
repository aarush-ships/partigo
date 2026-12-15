package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

func newSecTestEvent(t *testing.T, h http.Handler, fields map[string]any) (slug string) {
	t.Helper()
	body := map[string]any{"title": "Taco Night", "host_name": "Aarush", "starts_at": "2026-12-12T19:00:00Z"}
	for k, v := range fields {
		body[k] = v
	}
	rec := doJSON(t, h, "POST", "/api/events", body, "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("create event: got %d (%s)", rec.Code, rec.Body.String())
	}
	var out struct {
		Event Event `json:"event"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out.Event.Slug
}

func TestSecurityHeadersOnPagesAssetsAndAPI(t *testing.T) {
	h := setupTestServer(t)
	for _, path := range []string{"/", "/e/some-event", "/app.js", "/styles.css", "/api/events/missing"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		csp := rec.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "script-src 'self'", "style-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'none'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q missing %q", path, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("%s: CSP must not allow unsafe-inline/eval: %q", path, csp)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", path, got)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options = %q", path, got)
		}
		if got := rec.Header().Get("Referrer-Policy"); got != "no-referrer" {
			t.Errorf("%s: Referrer-Policy = %q", path, got)
		}
	}
}

func TestFrontendIsStrictCSPCompatible(t *testing.T) {
	inlineStyle := regexp.MustCompile(`\sstyle\s*=`)
	inlineHandler := regexp.MustCompile(`<[^>]*\son[a-z]+\s*=`)
	inlineScript := regexp.MustCompile(`<script(?:\s[^>]*)?>\s*[^<\s]`)
	for _, name := range []string{"web/index.html", "web/app.js"} {
		data, err := fs.ReadFile(webFS, name)
		if err != nil {
			t.Fatal(err)
		}
		s := string(data)
		if m := inlineStyle.FindString(s); m != "" {
			t.Errorf("%s: inline style attribute (blocked by style-src 'self'): %q", name, m)
		}
		if m := inlineHandler.FindString(s); m != "" {
			t.Errorf("%s: inline event handler attribute: %q", name, m)
		}
		if m := inlineScript.FindString(s); m != "" {
			t.Errorf("%s: inline <script> body: %q", name, m)
		}
	}
}

func TestICSEscapesCarriageReturnsAndFoldsLines(t *testing.T) {
	h := setupTestServer(t)
	slug := newSecTestEvent(t, h, map[string]any{
		"title":       "Party\rATTENDEE;RSVP=TRUE:mailto:evil@example.com\rX-INJECTED:1",
		"description": strings.Repeat("long description ünïcödé ", 20),
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/events/"+slug+"/event.ics", nil))
	body := rec.Body.String()
	lines := strings.Split(strings.TrimSuffix(body, "\r\n"), "\r\n")
	for _, ln := range lines {
		if strings.ContainsAny(ln, "\r\n") {
			t.Errorf("bare CR/LF inside an ICS line: %q", ln)
		}
		if strings.HasPrefix(ln, "ATTENDEE") || strings.HasPrefix(ln, "X-INJECTED") {
			t.Errorf("injected ICS property: %q", ln)
		}
		if len(ln) > 75 {
			t.Errorf("ICS line longer than 75 octets (RFC 5545 3.1): %d", len(ln))
		}
	}
	// Unfold and check the description survived intact.
	unfolded := strings.ReplaceAll(body, "\r\n ", "")
	if !strings.Contains(unfolded, "DESCRIPTION:"+strings.Repeat("long description ünïcödé ", 20)[:60]) {
		t.Errorf("description mangled by folding:\n%s", unfolded)
	}
}

func TestRateLimiterKeysOnProxyAppendedAddress(t *testing.T) {
	l := newWriteLimiter(2, time.Minute)
	l.trustProxy = true
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	h := l.middleware(ok)
	var last int
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest("POST", "/api/events", nil)
		// The client controls everything left of the address the proxy appended.
		req.Header.Set("X-Forwarded-For", "198.51.100."+string(rune('1'+i))+", 203.0.113.9")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		last = rec.Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("spoofed X-Forwarded-For prefix bypassed the limiter: 3rd request got %d", last)
	}
}

func TestFieldLengthLimits(t *testing.T) {
	h := setupTestServer(t)
	rec := doJSON(t, h, "POST", "/api/events", map[string]any{
		"title": strings.Repeat("A", 5000), "host_name": "Aarush", "starts_at": "2026-12-12T19:00:00Z",
	}, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("oversized title: got %d, want 400", rec.Code)
	}
	slug := newSecTestEvent(t, h, nil)
	rec = doJSON(t, h, "POST", "/api/events/"+slug+"/comments", map[string]any{
		"author": "x", "body": strings.Repeat("spam ", 4000),
	}, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("oversized comment: got %d, want 400", rec.Code)
	}
	rec = doJSON(t, h, "POST", "/api/events/"+slug+"/rsvp", map[string]any{
		"name": strings.Repeat("N", 1000), "status": "going",
	}, "")
	if rec.Code != http.StatusBadRequest {
		t.Errorf("oversized RSVP name: got %d, want 400", rec.Code)
	}
}
