package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

//go:embed web/*
var webFS embed.FS

func newMux(st *store) http.Handler {
	mux := http.NewServeMux()
	h := &api{store: st}

	mux.HandleFunc("POST /api/events", h.createEvent)
	mux.HandleFunc("GET /api/events/{slug}", h.getEvent)
	mux.HandleFunc("PATCH /api/events/{slug}", h.updateEvent)
	mux.HandleFunc("DELETE /api/events/{slug}", h.deleteEvent)
	mux.HandleFunc("POST /api/events/{slug}/rsvp", h.createRSVP)
	mux.HandleFunc("PUT /api/rsvps/{editToken}", h.updateRSVP)
	mux.HandleFunc("POST /api/events/{slug}/potluck", h.createPotluckItem)
	mux.HandleFunc("POST /api/potluck/{id}/claim", h.claimPotluckItem)
	mux.HandleFunc("DELETE /api/potluck/{id}", h.deletePotluckItem)
	mux.HandleFunc("POST /api/events/{slug}/comments", h.createComment)
	mux.HandleFunc("GET /api/events/{slug}/event.ics", h.downloadICS)

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err)
	}
	files := http.FileServer(http.FS(sub))

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/" || strings.HasPrefix(r.URL.Path, "/e/") {
			data, err := fs.ReadFile(sub, "index.html")
			if err != nil {
				http.Error(w, "missing index.html", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(data)
			return
		}
		files.ServeHTTP(w, r)
	})

	return securityHeaders(mux)
}

// contentSecurityPolicy is strict: the UI is one external script and one
// external stylesheet, with no inline <script>, style="" or on*="" attributes.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
	"connect-src 'self'; font-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func main() {
	addr := flag.String("addr", ":8080", "HTTP listen address")
	dbPath := flag.String("db", "partigo.db", "SQLite database path")
	flag.Parse()

	st, err := openDB(*dbPath)
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer st.close()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newWriteLimiter(60, time.Minute).middleware(newMux(st)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Printf("partigo listening on %s (db=%s)", *addr, *dbPath)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("listen: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
}
