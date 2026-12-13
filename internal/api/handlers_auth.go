package api

import (
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/store"
	"github.com/finn-freitag/cellularbox/internal/version"
)

func (s *Server) handleUIStatus(w http.ResponseWriter, r *http.Request) {
	count, err := s.store.CountUsers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to inspect users")
		return
	}
	settings, err := s.store.GetSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to read settings")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"setup_required":     count == 0,
		"allow_registration": settings.AllowRegistration,
		"version":            version.Version,
		"public_url":         s.cfg.PublicURL,
	})
}

type authReq struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

func validateEmail(email string) (string, bool) {
	addr, err := mail.ParseAddress(strings.TrimSpace(email))
	if err != nil || addr.Address == "" {
		return "", false
	}
	return strings.ToLower(addr.Address), true
}

func (s *Server) handleUISetup(w http.ResponseWriter, r *http.Request) {
	var req authReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	email, ok := validateEmail(req.Email)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid_email", "enter a valid email address")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	u, err := s.store.CreateInitialAdmin(r.Context(), email, req.Name, hash)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "already_setup", "initial setup has already been completed")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to create admin user")
		return
	}
	if err := s.issueSessionCookie(w, r, u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, "session_error", "failed to create session")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleUIRegister(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.GetSettings(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to read settings")
		return
	}
	if !settings.AllowRegistration {
		writeErr(w, http.StatusForbidden, "registration_disabled", "public account registration is disabled on this instance")
		return
	}
	ip := s.clientIP(r)
	if !s.limiter.allow(ip) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "too many attempts, try again in a minute")
		return
	}
	// Count every registration attempt so open registration cannot be used for mass sign-ups.
	s.limiter.recordFailure(ip)

	var req authReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	email, ok := validateEmail(req.Email)
	if !ok {
		writeErr(w, http.StatusBadRequest, "invalid_email", "enter a valid email address")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	u, err := s.store.CreateUser(r.Context(), email, req.Name, hash, "user")
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "email_taken", "an account with that email already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to create user")
		return
	}
	if err := s.issueSessionCookie(w, r, u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, "session_error", "failed to create session")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleUILogin(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.limiter.allow(ip) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "too many failed sign-in attempts, try again in a minute")
		return
	}
	var req authReq
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	u, err := s.store.GetUserByEmail(r.Context(), req.Email)
	if err != nil {
		// Burn the same Argon2id cost for unknown accounts so response timing
		// does not reveal which email addresses are registered.
		auth.VerifyPassword(req.Password, dummyPasswordHash)
	}
	if err != nil || !auth.VerifyPassword(req.Password, u.PasswordHash) {
		s.limiter.recordFailure(ip)
		writeErr(w, http.StatusUnauthorized, "invalid_credentials", "invalid email or password")
		return
	}
	_ = s.store.PurgeExpiredSessions(r.Context())
	if err := s.issueSessionCookie(w, r, u.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, "session_error", "failed to create session")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"user": u})
}

func (s *Server) handleUILogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookieName); err == nil && c.Value != "" {
		_ = s.store.DeleteSessionByHash(r.Context(), auth.HashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUIMe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	settings, _ := s.store.GetSettings(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"user":     u,
		"settings": settings,
		"version":  version.Version,
	})
}

func (s *Server) handleUIChangePassword(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if !auth.VerifyPassword(req.CurrentPassword, u.PasswordHash) {
		writeErr(w, http.StatusUnauthorized, "invalid_password", "current password is incorrect")
		return
	}
	newHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "weak_password", err.Error())
		return
	}
	if err := s.store.UpdateUserPassword(r.Context(), u.ID, newHash); err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to update password")
		return
	}
	// Sign out every other session (e.g. a stolen cookie) but keep the current one.
	if c, err := r.Cookie(sessionCookieName); err == nil {
		_ = s.store.DeleteOtherSessions(r.Context(), u.ID, auth.HashToken(c.Value))
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// dummyPasswordHash is a valid Argon2id hash of a random throwaway password, used to
// equalize login timing for unknown accounts.
var dummyPasswordHash = func() string {
	h, err := auth.HashPassword(auth.NewID("dummy-password"))
	if err != nil {
		panic(err)
	}
	return h
}()

func (s *Server) issueSessionCookie(w http.ResponseWriter, r *http.Request, userID string) error {
	plain, _, hash, err := auth.NewToken("cb_ses")
	if err != nil {
		return err
	}
	ttl := time.Duration(s.cfg.SessionTTLHours) * time.Hour
	if _, err := s.store.CreateSession(r.Context(), userID, hash, r.UserAgent(), s.clientIP(r), ttl); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    plain,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.isSecureRequest(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
	return nil
}
