package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"time"

	apiv1 "github.com/freefsm-project/freefsm/internal/api/v1"
	"github.com/freefsm-project/freefsm/internal/instancecontrol"
	appmw "github.com/freefsm-project/freefsm/internal/middleware"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

type instanceRoutes struct {
	lifetime   context.Context
	control    *instancecontrol.Control
	refresh    func() error
	backup     http.Handler
	apiOrigins []string
}

func (i instanceRoutes) rejectIfStopping(w http.ResponseWriter, r *http.Request) bool {
	if i.lifetime == nil || i.lifetime.Err() == nil {
		return false
	}
	writeAdmissionFailure(w, r, "Service stopping", i.apiOrigins)
	return true
}

func newApplicationHandler(apiHandler, webHandler http.Handler, instances ...instanceRoutes) http.Handler {
	webCSRF := appmw.BrowserCSRF(webHandler)

	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(apiv1.CaptureTransportPeer)
	r.Use(chimw.RealIP)
	r.Use(chimw.Recoverer)
	normal := chi.NewRouter()
	normal.Mount("/api/v1", apiHandler)
	normal.Mount("/", webCSRF)
	var admitted http.Handler = normal
	if len(instances) > 0 {
		instance := instances[0]
		admitted = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, release, err := instance.control.Enter(r.Context())
			if err != nil {
				writeAdmissionFailure(w, r, instancecontrol.ErrMaintenance.Error(), instance.apiOrigins)
				return
			}
			defer release()
			if instance.rejectIfStopping(w, r) {
				return
			}
			if err := instance.refresh(); err != nil {
				writeAdmissionFailure(w, r, "Instance connections unavailable", instance.apiOrigins)
				return
			}
			// Refresh can outlast the start of shutdown even when it succeeds.
			if instance.rejectIfStopping(w, r) {
				return
			}
			normal.ServeHTTP(w, r.WithContext(ctx))
		})
	}
	logged := redactedRequestLogger(admitted)
	r.Mount("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(instances) > 0 && instances[0].rejectIfStopping(w, r) {
			return
		}
		if len(instances) > 0 && (r.URL.Path == "/settings/backup" || strings.HasPrefix(r.URL.Path, "/settings/backup/")) {
			// No URL/body/header logging on the capability-bearing control surface.
			instances[0].backup.ServeHTTP(w, r)
			return
		}
		logged.ServeHTTP(w, r)
	}))
	return r
}

func writeAdmissionFailure(w http.ResponseWriter, r *http.Request, browserMessage string, origins []string) {
	if r.URL.Path == "/api/v1" || strings.HasPrefix(r.URL.Path, "/api/v1/") {
		apiv1.ResponsePolicy(origins, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			apiv1.WriteUnavailable(w)
		})).ServeHTTP(w, r)
		return
	}
	w.Header().Set("Retry-After", "5")
	http.Error(w, browserMessage, http.StatusServiceUnavailable)
}

// Invitation and recovery links carry credentials in the query; Delivery
// tracking links carry one in the path. Only redact the logger's snapshot.
func redactedRequestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logged := r.Clone(r.Context())
		logged.URL.RawQuery = ""
		logged.URL.ForceQuery = false
		// Match the decoded path, including escaped separators, and discard
		// the original encoding so no formatter can recover the token.
		if strings.HasPrefix(logged.URL.Path, "/delivery/open/") {
			logged.URL.Path = "/delivery/open/redacted"
			logged.URL.RawPath = ""
		}
		logged.RequestURI = logged.URL.EscapedPath()
		chimw.Logger(http.HandlerFunc(func(w http.ResponseWriter, logRequest *http.Request) {
			next.ServeHTTP(w, r.WithContext(logRequest.Context()))
		})).ServeHTTP(w, logged)
	})
}

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

// Shutdown must unblock socket I/O even when the backup route has extended a
// deadline or net/http is draining the body after ServeHTTP returns. Closing
// the socket cannot be undone by a concurrent SetReadDeadline. Server.Shutdown
// still tracks and joins the handler and connection teardown.
type serviceListener struct {
	net.Listener
	lifetime context.Context
}

func (l serviceListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(l.lifetime, func() { _ = conn.Close() })
	return &serviceConn{Conn: conn, stop: stop}, nil
}

type serviceConn struct {
	net.Conn
	stop func() bool
}

func (c *serviceConn) Close() error {
	c.stop()
	return c.Conn.Close()
}
