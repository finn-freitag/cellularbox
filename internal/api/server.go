package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/config"
	"github.com/finn-freitag/cellularbox/internal/events"
	"github.com/finn-freitag/cellularbox/internal/phonehub"
	"github.com/finn-freitag/cellularbox/internal/store"
	"github.com/finn-freitag/cellularbox/internal/version"
	"github.com/finn-freitag/cellularbox/internal/webhooks"
	"github.com/finn-freitag/cellularbox/internal/webui"
)

const sessionCookieName = "cb_session"

type ctxKey int

const (
	ctxKeyUser ctxKey = iota
	ctxKeyAPIKey
	ctxKeyPhone
)

type Server struct {
	cfg      config.Config
	store    *store.Store
	events   *events.Broker
	webhooks *webhooks.Dispatcher
	hub      *phonehub.Hub
	mux      *http.ServeMux
	limiter  *loginLimiter
	openAPI  []byte
}

func NewServer(cfg config.Config, st *store.Store, ev *events.Broker, wh *webhooks.Dispatcher, hub *phonehub.Hub, openAPIYAML []byte) (*Server, error) {
	if err := os.MkdirAll(cfg.MediaDir, 0o750); err != nil {
		return nil, fmt.Errorf("create media directory: %w", err)
	}
	s := &Server{
		cfg:      cfg,
		store:    st,
		events:   ev,
		webhooks: wh,
		hub:      hub,
		mux:      http.NewServeMux(),
		limiter:  newLoginLimiter(),
		openAPI:  openAPIYAML,
	}
	s.registerRoutes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Security headers
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "same-origin")
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self'; script-src 'self'; connect-src 'self' ws: wss:; frame-ancestors 'none'; base-uri 'self'")
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("GET /api/healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /api/openapi.yaml", s.handleOpenAPI)

	// Public auth/bootstrap UI routes
	s.mux.HandleFunc("GET /api/ui/status", s.handleUIStatus)
	s.mux.HandleFunc("POST /api/ui/setup", s.requireCSRF(s.handleUISetup))
	s.mux.HandleFunc("POST /api/ui/register", s.requireCSRF(s.handleUIRegister))
	s.mux.HandleFunc("POST /api/ui/login", s.requireCSRF(s.handleUILogin))
	s.mux.HandleFunc("POST /api/ui/logout", s.requireCSRF(s.handleUILogout))

	// Authenticated UI routes
	s.mux.HandleFunc("GET /api/ui/me", s.requireUser(s.handleUIMe))
	s.mux.HandleFunc("POST /api/ui/password", s.requireCSRF(s.requireUser(s.handleUIChangePassword)))
	s.mux.HandleFunc("GET /api/ui/events", s.requireUser(s.handleUIEvents))
	s.mux.HandleFunc("GET /api/ui/overview", s.requireUser(s.handleUIOverview))

	s.mux.HandleFunc("GET /api/ui/phones", s.requireUser(s.handleUIListPhones))
	s.mux.HandleFunc("POST /api/ui/phones", s.requireCSRF(s.requireUser(s.handleUICreatePhone)))
	s.mux.HandleFunc("PUT /api/ui/phones/{id}", s.requireCSRF(s.requireUser(s.handleUIUpdatePhone)))
	s.mux.HandleFunc("POST /api/ui/phones/{id}/rotate-token", s.requireCSRF(s.requireUser(s.handleUIRotatePhoneToken)))
	s.mux.HandleFunc("POST /api/ui/phones/{id}/ussd", s.requireCSRF(s.requireUser(s.handleUITriggerUSSD)))
	s.mux.HandleFunc("POST /api/ui/phones/{id}/keepalive", s.requireCSRF(s.requireUser(s.handleUITriggerKeepalive)))
	s.mux.HandleFunc("GET /api/ui/phones/{id}/logs", s.requireUser(s.handleUIListPhoneLogs))
	s.mux.HandleFunc("DELETE /api/ui/phones/{id}/logs", s.requireCSRF(s.requireUser(s.handleUIClearPhoneLogs)))
	s.mux.HandleFunc("DELETE /api/ui/phones/{id}", s.requireCSRF(s.requireUser(s.handleUIDeletePhone)))

	s.mux.HandleFunc("GET /api/ui/api-keys", s.requireUser(s.handleUIListAPIKeys))
	s.mux.HandleFunc("POST /api/ui/api-keys", s.requireCSRF(s.requireUser(s.handleUICreateAPIKey)))
	s.mux.HandleFunc("PUT /api/ui/api-keys/{id}", s.requireCSRF(s.requireUser(s.handleUIUpdateAPIKey)))
	s.mux.HandleFunc("DELETE /api/ui/api-keys/{id}", s.requireCSRF(s.requireUser(s.handleUIDeleteAPIKey)))

	s.mux.HandleFunc("GET /api/ui/webhooks", s.requireUser(s.handleUIListWebhooks))
	s.mux.HandleFunc("POST /api/ui/webhooks", s.requireCSRF(s.requireUser(s.handleUICreateWebhook)))
	s.mux.HandleFunc("PUT /api/ui/webhooks/{id}", s.requireCSRF(s.requireUser(s.handleUIUpdateWebhook)))
	s.mux.HandleFunc("DELETE /api/ui/webhooks/{id}", s.requireCSRF(s.requireUser(s.handleUIDeleteWebhook)))
	s.mux.HandleFunc("POST /api/ui/webhooks/{id}/test", s.requireCSRF(s.requireUser(s.handleUITestWebhook)))
	s.mux.HandleFunc("GET /api/ui/webhooks/{id}/deliveries", s.requireUser(s.handleUIListWebhookDeliveries))

	s.mux.HandleFunc("GET /api/ui/messages", s.requireUser(s.handleUIListMessages))
	s.mux.HandleFunc("POST /api/ui/messages/send", s.requireCSRF(s.requireUser(s.handleUISendMessage)))
	s.mux.HandleFunc("GET /api/ui/messages/{id}/attachments/{attId}", s.requireUser(s.handleUIGetAttachment))

	// Admin UI routes
	s.mux.HandleFunc("GET /api/ui/admin/users", s.requireAdmin(s.handleAdminListUsers))
	s.mux.HandleFunc("POST /api/ui/admin/users", s.requireCSRF(s.requireAdmin(s.handleAdminCreateUser)))
	s.mux.HandleFunc("DELETE /api/ui/admin/users/{id}", s.requireCSRF(s.requireAdmin(s.handleAdminDeleteUser)))
	s.mux.HandleFunc("PUT /api/ui/admin/settings", s.requireCSRF(s.requireAdmin(s.handleAdminUpdateSettings)))

	// Application REST API v1 (Bearer cb_key_... or X-API-Key)
	s.mux.HandleFunc("POST /api/v1/messages/send", s.requireAPIKey(s.handleV1SendMessage))
	s.mux.HandleFunc("GET /api/v1/messages/incoming", s.requireAPIKey(s.handleV1ListIncoming))
	s.mux.HandleFunc("GET /api/v1/messages", s.requireAPIKey(s.handleV1ListMessages))
	s.mux.HandleFunc("GET /api/v1/messages/{id}", s.requireAPIKey(s.handleV1GetMessage))
	s.mux.HandleFunc("GET /api/v1/messages/{id}/attachments/{attId}", s.requireAPIKey(s.handleV1GetAttachment))
	s.mux.HandleFunc("GET /api/v1/phones", s.requireAPIKey(s.handleV1ListPhones))
	s.mux.HandleFunc("POST /api/v1/phones/{id}/ussd", s.requireAPIKey(s.handleV1TriggerUSSD))
	s.mux.HandleFunc("GET /api/v1/phones/{id}/logs", s.requireAPIKey(s.handleV1ListPhoneLogs))

	// Android Phone Gateway endpoints (Bearer cb_pat_...)
	s.mux.HandleFunc("GET /api/phone/ws", s.requirePhoneToken(s.handlePhoneWS))
	s.mux.HandleFunc("GET /api/phone/media/{attId}", s.requirePhoneToken(s.handlePhoneDownloadMedia))
	s.mux.HandleFunc("POST /api/phone/mms/incoming", s.requirePhoneToken(s.handlePhoneIncomingMMS))

	// Embedded Web UI SPA
	s.mux.Handle("/", webui.Handler())
}

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "db_unavailable", "database check failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": version.Version,
	})
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	if len(s.openAPI) == 0 {
		writeErr(w, http.StatusNotFound, "not_found", "OpenAPI spec not embedded")
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.openAPI)
}

func (s *Server) requireCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Requested-With") != "CellularBox" {
			writeErr(w, http.StatusForbidden, "csrf_check_failed", "missing X-Requested-With: CellularBox header")
			return
		}
		next(w, r)
	}
}

func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookieName)
		if err != nil || strings.TrimSpace(c.Value) == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		u, _, err := s.store.GetUserBySessionHash(r.Context(), auth.HashToken(c.Value))
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "session expired or invalid")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyUser, u)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireUser(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u.Role != "admin" {
			writeErr(w, http.StatusForbidden, "forbidden", "admin privileges required")
			return
		}
		next(w, r)
	})
}

func (s *Server) requireAPIKey(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := extractBearerOrHeader(r, "X-API-Key")
		if token == "" || !strings.HasPrefix(token, "cb_key_") {
			writeErr(w, http.StatusUnauthorized, "invalid_api_key", "provide a valid API key via Authorization: Bearer cb_key_... or X-API-Key")
			return
		}
		k, err := s.store.GetAPIKeyByHash(r.Context(), auth.HashToken(token))
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "invalid_api_key", "API key is invalid or revoked")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyAPIKey, k)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requirePhoneToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := extractBearerOrHeader(r, "X-Phone-Token")
		if token == "" || !strings.HasPrefix(token, "cb_pat_") {
			writeErr(w, http.StatusUnauthorized, "invalid_phone_token", "provide a valid phone access token via Authorization: Bearer cb_pat_...")
			return
		}
		p, err := s.store.GetPhoneByTokenHash(r.Context(), auth.HashToken(token))
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "invalid_phone_token", "phone access token is invalid or revoked")
			return
		}
		ctx := context.WithValue(r.Context(), ctxKeyPhone, p)
		next(w, r.WithContext(ctx))
	}
}

func currentUser(r *http.Request) store.User {
	u, _ := r.Context().Value(ctxKeyUser).(store.User)
	return u
}

func currentAPIKey(r *http.Request) store.APIKey {
	k, _ := r.Context().Value(ctxKeyAPIKey).(store.APIKey)
	return k
}

func currentPhone(r *http.Request) store.Phone {
	p, _ := r.Context().Value(ctxKeyPhone).(store.Phone)
	return p
}

func extractBearerOrHeader(r *http.Request, altHeader string) string {
	if h := strings.TrimSpace(r.Header.Get("Authorization")); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
			return strings.TrimSpace(h[7:])
		}
	}
	if altHeader != "" {
		if v := strings.TrimSpace(r.Header.Get(altHeader)); v != "" {
			return v
		}
	}
	return ""
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxyHeader {
		// Use the right-most entry: it is the address the trusted reverse proxy saw.
		// Left-most entries are client-controlled and trivially spoofable.
		if xff := r.Header.Values("X-Forwarded-For"); len(xff) > 0 {
			parts := strings.Split(xff[len(xff)-1], ",")
			if ip := strings.TrimSpace(parts[len(parts)-1]); net.ParseIP(ip) != nil {
				return ip
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

func (s *Server) isSecureRequest(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if strings.HasPrefix(strings.ToLower(s.cfg.PublicURL), "https://") {
		return true
	}
	if s.cfg.TrustProxyHeader && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{
		"error": msg,
		"code":  code,
	})
}

// maxJSONBody caps ordinary JSON request bodies (auth, settings, keys, webhooks).
const maxJSONBody = 1 << 20 // 1 MiB

func decodeJSON(r *http.Request, dst any) error {
	return decodeJSONLimit(r, dst, maxJSONBody)
}

func decodeJSONLimit(r *http.Request, dst any, limit int64) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func (s *Server) saveAttachmentBytes(filename, contentType string, data []byte) (store.Attachment, error) {
	if int64(len(data)) > s.cfg.MaxAttachmentMB*1024*1024 {
		return store.Attachment{}, fmt.Errorf("attachment exceeds maximum size of %d MB", s.cfg.MaxAttachmentMB)
	}
	attID := auth.NewID("att")
	monthDir := time.Now().UTC().Format("2006-01")
	fullDir := filepath.Join(s.cfg.MediaDir, monthDir)
	if err := os.MkdirAll(fullDir, 0o750); err != nil {
		return store.Attachment{}, err
	}
	relPath := filepath.Join(monthDir, attID+".bin")
	fullPath := filepath.Join(s.cfg.MediaDir, relPath)
	if err := os.WriteFile(fullPath, data, 0o640); err != nil {
		return store.Attachment{}, err
	}
	cleanName := filepath.Base(strings.TrimSpace(filename))
	if cleanName == "" || cleanName == "." || cleanName == "/" {
		cleanName = attID + ".bin"
	}
	ct := strings.TrimSpace(contentType)
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	return store.Attachment{
		ID:          attID,
		Filename:    cleanName,
		ContentType: ct,
		SizeBytes:   int64(len(data)),
		StoragePath: relPath,
	}, nil
}

func (s *Server) serveAttachmentFile(w http.ResponseWriter, r *http.Request, att store.Attachment) {
	fullPath := filepath.Join(s.cfg.MediaDir, filepath.Clean(att.StoragePath))
	rel, err := filepath.Rel(s.cfg.MediaDir, fullPath)
	if err != nil || strings.HasPrefix(rel, "..") {
		writeErr(w, http.StatusNotFound, "not_found", "attachment file not found")
		return
	}
	f, err := os.Open(fullPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeErr(w, http.StatusNotFound, "not_found", "attachment file missing on disk")
			return
		}
		writeErr(w, http.StatusInternalServerError, "io_error", "failed to open attachment")
		return
	}
	defer f.Close()

	ct, inline := safeAttachmentContentType(att.ContentType)
	h := w.Header()
	h.Set("Content-Type", ct)
	// Attachments are attacker-controlled (anyone can send an MMS to a gateway phone).
	// Lock them into a sandboxed, script-less document so they can never run on our origin.
	h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	dispType := "attachment"
	if inline {
		dispType = "inline"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(dispType, map[string]string{"filename": att.Filename}))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, att.Filename, time.Time{}, f)
}

// inlineSafeTypes lists media types that browsers render without executing scripts.
// Notably excludes image/svg+xml, text/html, application/xhtml+xml and similar active content.
var inlineSafeTypes = map[string]bool{
	"image/png": true, "image/jpeg": true, "image/jpg": true, "image/gif": true,
	"image/webp": true, "image/bmp": true, "image/avif": true, "image/heic": true, "image/heif": true,
	"audio/amr": true, "audio/mpeg": true, "audio/mp4": true, "audio/aac": true, "audio/ogg": true,
	"audio/wav": true, "audio/x-wav": true, "audio/3gpp": true,
	"video/mp4": true, "video/3gpp": true, "video/webm": true, "video/quicktime": true,
	"text/plain": true,
}

// safeAttachmentContentType normalizes a stored (untrusted) content type and reports
// whether it may be displayed inline. Unknown or active types are served as downloads.
func safeAttachmentContentType(raw string) (string, bool) {
	mt, params, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil || mt == "" {
		return "application/octet-stream", false
	}
	mt = strings.ToLower(mt)
	if !inlineSafeTypes[mt] {
		return "application/octet-stream", false
	}
	if mt == "text/plain" {
		cs := params["charset"]
		if cs == "" {
			cs = "utf-8"
		}
		return mime.FormatMediaType(mt, map[string]string{"charset": cs}), true
	}
	return mt, true
}

type loginLimiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{failures: make(map[string][]time.Time)}
}

func (l *loginLimiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := time.Now().Add(-1 * time.Minute)
	// Periodically drop stale entries so the map cannot grow without bound.
	if len(l.failures) > 1024 {
		for k, ts := range l.failures {
			if len(ts) == 0 || !ts[len(ts)-1].After(cutoff) {
				delete(l.failures, k)
			}
		}
	}
	kept := l.failures[ip][:0]
	for _, t := range l.failures[ip] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, ip)
		return true
	}
	l.failures[ip] = kept
	return len(kept) < 12
}

func (l *loginLimiter) recordFailure(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures[ip] = append(l.failures[ip], time.Now())
}
