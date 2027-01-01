package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	appmw "github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

func TestApplicationRequestLogsNeverExposeCredentialQueries(t *testing.T) {
	var logs bytes.Buffer
	previous := chimw.DefaultLogger
	chimw.DefaultLogger = chimw.RequestLogger(&chimw.DefaultLogFormatter{Logger: log.New(&logs, "", 0), NoColor: true})
	t.Cleanup(func() { chimw.DefaultLogger = previous })
	const token = "credential-canary21-do-not-log"
	app := newApplicationHandler(http.NotFoundHandler(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("token") != token {
			t.Error("log redaction changed credential presented to handler")
		}
		w.WriteHeader(204)
	}))
	for _, path := range []string{"/accept-invite", "/reset-password"} {
		w := httptest.NewRecorder()
		app.ServeHTTP(w, httptest.NewRequest("GET", path+"?token="+token, nil))
		if w.Code != 204 {
			t.Fatal(w.Code)
		}
	}
	if strings.Contains(logs.String(), token) {
		t.Fatal("production request logger exposed credential query")
	}
	if !strings.Contains(logs.String(), "/accept-invite") || !strings.Contains(logs.String(), "204") {
		t.Fatal("redaction omitted useful request outcome")
	}
}

func TestApplicationRequestLogsRedactDeliveryOpenToken(t *testing.T) {
	var logs bytes.Buffer
	previous := chimw.DefaultLogger
	t.Cleanup(func() { chimw.DefaultLogger = previous })
	logger := chimw.RequestLogger(&chimw.DefaultLogFormatter{Logger: log.New(&logs, "", 0), NoColor: true})
	chimw.DefaultLogger = func(next http.Handler) http.Handler {
		logged := logger(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			const safe = "/delivery/open/redacted"
			if r.URL.Path != safe || r.URL.RawPath != "" || r.URL.RawQuery != "" || r.RequestURI != safe {
				t.Error("logger received an unredacted Delivery URL")
			}
			logged.ServeHTTP(w, r)
		})
	}
	for _, path := range []string{
		"/delivery/open/canary",
		"/delivery/open/%63%61%6e%61%72%79",
		"/%64elivery%2Fopen%2fcanary",
		"/delivery/open/canary%2Fextra",
	} {
		logs.Reset()
		req := httptest.NewRequest(http.MethodGet, path+"?token=query-canary", nil)
		originalURL, originalURI := *req.URL, req.RequestURI
		app := newApplicationHandler(http.NotFoundHandler(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if *r.URL != originalURL || r.RequestURI != originalURI {
				t.Error("log redaction changed the handler request")
			}
			w.WriteHeader(http.StatusNoContent)
		}))
		w := httptest.NewRecorder()
		app.ServeHTTP(w, req)
		line := logs.String()
		if strings.Contains(line, "canary") || strings.Contains(line, "%63%61") {
			t.Error("request log exposed a Delivery credential")
		}
		if w.Code != http.StatusNoContent || !strings.Contains(line, "/delivery/open/redacted") || !strings.Contains(line, "204") {
			t.Error("missing redacted Delivery request outcome")
		}
	}
}

func TestApplicationAdmissionPrecedesEveryDatabaseRoute(t *testing.T) {
	c, err := instancecontrol.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	refreshed, accessed := 0, 0
	bootstrapRouteAdmission(t, c)
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refreshed <= accessed {
			t.Fatal("database access before refresh")
		}
		accessed++
		w.WriteHeader(204)
	})
	status := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(202) })
	h := newApplicationHandler(app, app, instanceRoutes{control: c, refresh: func() error { refreshed++; return nil }, backup: status})
	for _, path := range []string{"/api/v1/probe", "/settings", "/delivery/open/token"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 204 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	if err := c.KeepClosed(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/probe", "/settings", "/delivery/open/token"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 503 {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("POST", "/settings/backup/status", nil))
	if w.Code != 202 || accessed != 3 || refreshed != 3 {
		t.Fatalf("status %d, accessed %d, refreshed %d", w.Code, accessed, refreshed)
	}
}

func TestApplicationHandlerSeparatesAPICSRFAndWebRoutes(t *testing.T) {
	api := chi.NewRouter()
	api.Post("/session", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	api.Get("/probe", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("api"))
	})
	api.Get("/peer", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.RemoteAddr))
	})

	web := chi.NewRouter()
	web.Use(appmw.CSRFToken)
	web.Post("/submit", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	web.Get("/token", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(appmw.CSRFFromContext(r.Context())))
	})
	web.Get("/api/v10/probe", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("web"))
	})

	handler := newApplicationHandler(api, web)

	t.Run("API POST bypasses CSRF", func(t *testing.T) {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/api/v1/session", nil))
		if res.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want %d", res.Code, http.StatusNoContent)
		}
	})

	t.Run("web POST remains CSRF protected", func(t *testing.T) {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodPost, "/submit", nil))
		if res.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", res.Code, http.StatusBadRequest)
		}
	})

	t.Run("web CSRF token is available in context", func(t *testing.T) {
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/token", nil))
		if res.Code != http.StatusOK || strings.TrimSpace(res.Body.String()) == "" {
			t.Fatalf("status = %d, token = %q", res.Code, res.Body.String())
		}
	})

	t.Run("API prefix is isolated", func(t *testing.T) {
		apiRes := httptest.NewRecorder()
		handler.ServeHTTP(apiRes, httptest.NewRequest(http.MethodGet, "/api/v1/probe", nil))
		if apiRes.Code != http.StatusOK || apiRes.Body.String() != "api" {
			t.Fatalf("API response = %d %q", apiRes.Code, apiRes.Body.String())
		}

		webRes := httptest.NewRecorder()
		handler.ServeHTTP(webRes, httptest.NewRequest(http.MethodGet, "/api/v10/probe", nil))
		if webRes.Code != http.StatusOK || webRes.Body.String() != "web" {
			t.Fatalf("web response = %d %q", webRes.Code, webRes.Body.String())
		}
	})

	t.Run("root RealIP behavior is preserved", func(t *testing.T) {
		res := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/peer", nil)
		req.RemoteAddr = "192.0.2.10:12345"
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusOK || res.Body.String() != "198.51.100.7" {
			t.Fatalf("response = %d %q", res.Code, res.Body.String())
		}
	})
}

func TestNewHTTPServerSetsProductionTimeouts(t *testing.T) {
	handler := http.NewServeMux()
	srv := newHTTPServer(":3000", handler)

	if srv.Addr != ":3000" {
		t.Fatalf("Addr = %q, want %q", srv.Addr, ":3000")
	}
	if srv.Handler != handler {
		t.Fatal("Handler was not set")
	}
	if srv.ReadHeaderTimeout != 5*time.Second {
		t.Fatalf("ReadHeaderTimeout = %s, want 5s", srv.ReadHeaderTimeout)
	}
	if srv.ReadTimeout != 15*time.Second {
		t.Fatalf("ReadTimeout = %s, want 15s", srv.ReadTimeout)
	}
	if srv.WriteTimeout != 60*time.Second {
		t.Fatalf("WriteTimeout = %s, want 60s", srv.WriteTimeout)
	}
	if srv.IdleTimeout != 60*time.Second {
		t.Fatalf("IdleTimeout = %s, want 60s", srv.IdleTimeout)
	}
}

func TestApplicationHandlerPreservesWebPanicRecovery(t *testing.T) {
	web := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("web panic") })
	handler := newApplicationHandler(http.NotFoundHandler(), web)
	res := httptest.NewRecorder()

	handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/", nil))

	if res.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", res.Code, http.StatusInternalServerError)
	}
	if got := res.Header().Get("Content-Type"); got == "application/json; charset=utf-8" {
		t.Fatalf("web panic unexpectedly used API content type %q", got)
	}
}
