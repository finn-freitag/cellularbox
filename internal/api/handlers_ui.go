package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/phonehub"
	"github.com/finn-freitag/cellularbox/internal/store"
	"github.com/finn-freitag/cellularbox/internal/ussd"
)

func (s *Server) handleUIEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming_unsupported", "SSE streaming unsupported")
		return
	}
	u := currentUser(r)
	ch, unsub := s.events.Subscribe(u.ID)
	defer unsub()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()

	keepalive := time.NewTicker(20 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			_, _ = w.Write([]byte(": ping\n\n"))
			flusher.Flush()
		case msg := <-ch:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		}
	}
}

func (s *Server) handleUIOverview(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	phones, err := s.store.ListPhonesByUser(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list phones")
		return
	}
	phones = s.hub.AnnotatePhones(phones)
	onlineCount := 0
	for _, p := range phones {
		if p.Online {
			onlineCount++
		}
	}

	keys, _ := s.store.ListAPIKeysByUser(r.Context(), u.ID)
	hooks, _ := s.store.ListWebhooksByUser(r.Context(), u.ID)
	recent, _ := s.store.ListMessages(r.Context(), store.MessageFilter{UserID: u.ID, Limit: 20})
	recent = decorateAttachmentsUI(recent)

	since24h := time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	msgs24h, _ := s.store.ListMessages(r.Context(), store.MessageFilter{UserID: u.ID, SinceISO: since24h, Limit: 500})
	in24, out24, mms24 := 0, 0, 0
	for _, m := range msgs24h {
		if m.Direction == "inbound" {
			in24++
		} else {
			out24++
		}
		if m.Kind == "mms" {
			mms24++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"phones_total":    len(phones),
		"phones_online":   onlineCount,
		"api_keys_total":  len(keys),
		"webhooks_total":  len(hooks),
		"inbound_24h":     in24,
		"outbound_24h":    out24,
		"mms_24h":         mms24,
		"phones":          phones,
		"recent_messages": recent,
	})
}

func (s *Server) handleUIListPhones(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	phones, err := s.store.ListPhonesByUser(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list phones")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"phones": s.hub.AnnotatePhones(phones)})
}

func (s *Server) handleUICreatePhone(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Name     string `json:"name"`
		USSDCode string `json:"ussd_code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if c := strings.TrimSpace(req.USSDCode); c != "" && !validUSSDCode(c) {
		writeErr(w, http.StatusBadRequest, "invalid_ussd_code", "USSD code may only contain digits, * and # (e.g. *100#)")
		return
	}
	p, token, err := s.store.CreatePhone(r.Context(), u.ID, req.Name, req.USSDCode)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to create phone token")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"phone": p,
		"token": token,
	})
}

func (s *Server) handleUIUpdatePhone(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	phoneID := r.PathValue("id")
	var req store.PhoneSettingsUpdate
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if c := strings.TrimSpace(req.USSDCode); c != "" && !validUSSDCode(c) {
		writeErr(w, http.StatusBadRequest, "invalid_ussd_code", "USSD code may only contain digits, * and # (e.g. *100#)")
		return
	}
	if req.KeepaliveEnabled && strings.TrimSpace(req.KeepaliveTo) == "" {
		writeErr(w, http.StatusBadRequest, "missing_keepalive_to", "enter a recipient phone number to enable scheduled life-sign SMS")
		return
	}
	if req.BalanceAlertThreshold != nil && strings.TrimSpace(*req.BalanceAlertThreshold) != "" {
		threshold, ok := ussd.NormalizeThreshold(*req.BalanceAlertThreshold)
		if !ok {
			writeErr(w, http.StatusBadRequest, "invalid_balance_alert_threshold", "low-balance alert amount must be a positive number like 5 or 2.50")
			return
		}
		req.BalanceAlertThreshold = &threshold
	}
	p, err := s.store.UpdatePhoneSettings(r.Context(), u.ID, phoneID, req)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "phone not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to update phone")
		return
	}
	if !p.MMSSendEnabled {
		if n, err := s.store.FailPendingOutboundMMS(r.Context(), p.ID, "phone is set to SMS only (cannot send MMS)"); err == nil && n > 0 {
			s.events.Publish(u.ID, "message.updated", map[string]any{"phone_id": p.ID})
		}
	}
	p = s.hub.CheckBalanceAlert(r.Context(), p)
	p.Online = s.hub.IsOnline(p.ID)
	s.events.Publish(u.ID, "phone.updated", p)
	writeJSON(w, http.StatusOK, map[string]any{"phone": p})
}

func (s *Server) handleUIRotatePhoneToken(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	phoneID := r.PathValue("id")
	token, prefix, err := s.store.RotatePhoneToken(r.Context(), u.ID, phoneID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "phone not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to rotate phone token")
		return
	}
	s.hub.DisconnectPhone(phoneID)
	writeJSON(w, http.StatusOK, map[string]any{
		"token":        token,
		"token_prefix": prefix,
	})
}

func (s *Server) handleUITriggerUSSD(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	phoneID := r.PathValue("id")
	p, err := s.store.GetPhoneByID(r.Context(), u.ID, phoneID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "phone not found")
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	_ = decodeJSON(r, &req)
	req.Code = strings.TrimSpace(req.Code)
	if req.Code != "" && !validUSSDCode(req.Code) {
		writeErr(w, http.StatusBadRequest, "invalid_ussd_code", "USSD code may only contain digits, * and # (e.g. *100#)")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	res, err := s.hub.TriggerUSSD(ctx, p, strings.TrimSpace(req.Code), true)
	if err != nil {
		if errors.Is(err, phonehub.ErrPhoneOffline) {
			writeErr(w, http.StatusConflict, "phone_offline", "phone is offline")
			return
		}
		if errors.Is(err, phonehub.ErrUSSDTimeout) {
			writeErr(w, http.StatusGatewayTimeout, "ussd_timeout", "timed out waiting for carrier USSD reply")
			return
		}
		writeErr(w, http.StatusBadRequest, "ussd_failed", err.Error())
		return
	}
	updated, _ := s.store.GetPhoneByID(r.Context(), u.ID, phoneID)
	updated.Online = s.hub.IsOnline(phoneID)
	writeJSON(w, http.StatusOK, map[string]any{
		"result": res,
		"phone":  updated,
	})
}

func (s *Server) handleUITriggerKeepalive(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	phoneID := r.PathValue("id")
	p, err := s.store.GetPhoneByID(r.Context(), u.ID, phoneID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "phone not found")
		return
	}
	msg, err := s.hub.SendKeepaliveNow(r.Context(), p)
	if err != nil {
		if errors.Is(err, phonehub.ErrPhoneOffline) {
			writeErr(w, http.StatusConflict, "phone_offline", "phone is offline")
			return
		}
		writeErr(w, http.StatusBadRequest, "keepalive_failed", err.Error())
		return
	}
	updated, _ := s.store.GetPhoneByID(r.Context(), u.ID, phoneID)
	updated.Online = s.hub.IsOnline(phoneID)
	writeJSON(w, http.StatusAccepted, map[string]any{
		"message": msg,
		"phone":   updated,
	})
}

func (s *Server) handleUIDeletePhone(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	phoneID := r.PathValue("id")
	// Delete first (scoped to the owner) so users cannot disconnect phones they do not own.
	if err := s.store.DeletePhone(r.Context(), u.ID, phoneID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "phone not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to delete phone")
		return
	}
	s.hub.DisconnectPhone(phoneID)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUIListAPIKeys(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	keys, err := s.store.ListAPIKeysByUser(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list API keys")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"api_keys": keys})
}

func (s *Server) handleUICreateAPIKey(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var spec store.APIKeySpec
	if err := decodeJSON(r, &spec); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if !auth.ValidateScopeMode(spec.SendMode) || !auth.ValidateScopeMode(spec.ReceiveMode) {
		writeErr(w, http.StatusBadRequest, "invalid_scope", "send_mode and receive_mode must be none, all, or allowlist")
		return
	}
	k, secret, err := s.store.CreateAPIKey(r.Context(), u.ID, spec)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to create API key")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"api_key": k,
		"secret":  secret,
	})
}

func (s *Server) handleUIUpdateAPIKey(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	keyID := r.PathValue("id")
	var spec store.APIKeySpec
	if err := decodeJSON(r, &spec); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if !auth.ValidateScopeMode(spec.SendMode) || !auth.ValidateScopeMode(spec.ReceiveMode) {
		writeErr(w, http.StatusBadRequest, "invalid_scope", "send_mode and receive_mode must be none, all, or allowlist")
		return
	}
	k, err := s.store.UpdateAPIKey(r.Context(), u.ID, keyID, spec)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "API key not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to update API key")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"api_key": k})
}

func (s *Server) handleUIDeleteAPIKey(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if err := s.store.DeleteAPIKey(r.Context(), u.ID, r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "API key not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to delete API key")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func validateWebhookURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("webhook URL must start with http:// or https://")
	}
	return nil
}

func (s *Server) handleUIListWebhooks(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	hooks, err := s.store.ListWebhooksByUser(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list webhooks")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhooks": hooks})
}

func (s *Server) handleUICreateWebhook(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var spec store.WebhookSpec
	if err := decodeJSON(r, &spec); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if err := validateWebhookURL(spec.URL); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_url", err.Error())
		return
	}
	wh, err := s.store.CreateWebhook(r.Context(), u.ID, spec)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to create webhook")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"webhook": wh})
}

func (s *Server) handleUIUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var spec store.WebhookSpec
	if err := decodeJSON(r, &spec); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if err := validateWebhookURL(spec.URL); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid_url", err.Error())
		return
	}
	wh, err := s.store.UpdateWebhook(r.Context(), u.ID, r.PathValue("id"), spec)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "webhook not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to update webhook")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"webhook": wh})
}

func (s *Server) handleUIDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	if err := s.store.DeleteWebhook(r.Context(), u.ID, r.PathValue("id")); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "webhook not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to delete webhook")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleUITestWebhook(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	wh, err := s.store.GetWebhookByID(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "webhook not found")
		return
	}
	del, err := s.webhooks.SendTest(r.Context(), wh)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "webhook_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"delivery": del})
}

func (s *Server) handleUIListWebhookDeliveries(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	list, err := s.store.ListWebhookDeliveries(r.Context(), u.ID, r.PathValue("id"), 40)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "webhook not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list deliveries")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deliveries": list})
}

func (s *Server) handleUIListMessages(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	sinceSeq, _ := strconv.ParseInt(q.Get("since_seq"), 10, 64)
	msgs, err := s.store.ListMessages(r.Context(), store.MessageFilter{
		UserID:    u.ID,
		PhoneID:   q.Get("phone_id"),
		Direction: q.Get("direction"),
		Kind:      q.Get("type"),
		Search:    q.Get("q"),
		SinceSeq:  sinceSeq,
		Limit:     limit,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list messages")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": decorateAttachmentsUI(msgs)})
}

func (s *Server) handleUISendMessage(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	parsed, err := s.parseSendRequest(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	phone, err := s.selectPhoneForSend(r.Context(), u.ID, nil, parsed.PhoneID, parsed.From, parsed.Type == "mms")
	if err != nil {
		if errors.Is(err, errMMSNotSupported) {
			writeErr(w, http.StatusUnprocessableEntity, "mms_not_supported", err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, "no_phone_available", err.Error())
		return
	}
	msg, err := s.enqueueAndDispatchSend(r.Context(), u.ID, "", phone, parsed)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "send_failed", err.Error())
		return
	}
	msgs := decorateAttachmentsUI([]store.Message{msg})
	writeJSON(w, http.StatusAccepted, map[string]any{"message": msgs[0]})
}

func (s *Server) handleUIGetAttachment(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	msg, err := s.store.GetMessageByID(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "message not found")
		return
	}
	att, err := s.store.GetAttachmentByID(r.Context(), r.PathValue("attId"))
	if err != nil || att.MessageID != msg.ID {
		writeErr(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	s.serveAttachmentFile(w, r, att)
}

func (s *Server) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list users")
		return
	}
	settings, _ := s.store.GetSettings(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"users":    users,
		"settings": settings,
	})
}

func (s *Server) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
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
	u, err := s.store.CreateUser(r.Context(), email, req.Name, hash, req.Role)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			writeErr(w, http.StatusConflict, "email_taken", "an account with that email already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to create user")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	me := currentUser(r)
	target := r.PathValue("id")
	if target == me.ID {
		writeErr(w, http.StatusBadRequest, "cannot_delete_self", "you cannot delete your own account")
		return
	}
	phones, _ := s.store.ListPhonesByUser(r.Context(), target)
	if err := s.store.DeleteUser(r.Context(), target); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "not_found", "user not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to delete user")
		return
	}
	// Drop live gateway connections of the deleted user's phones (their tokens are gone too).
	for _, p := range phones {
		s.hub.DisconnectPhone(p.ID)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAdminUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req store.InstanceSettings
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if err := s.store.SetAllowRegistration(r.Context(), req.AllowRegistration); err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to save settings")
		return
	}
	settings, _ := s.store.GetSettings(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"settings": settings})
}

// validUSSDCode accepts short USSD/MMI strings made of digits, '*' and '#'.
// This blocks injecting other dial strings or URI syntax into the phone's dialer.
func validUSSDCode(code string) bool {
	if len(code) < 2 || len(code) > 64 {
		return false
	}
	for _, r := range code {
		if !(r >= '0' && r <= '9') && r != '*' && r != '#' {
			return false
		}
	}
	return strings.ContainsAny(code, "*#")
}

func decorateAttachmentsUI(msgs []store.Message) []store.Message {
	for i := range msgs {
		for j := range msgs[i].Attachments {
			msgs[i].Attachments[j].URL = fmt.Sprintf("/api/ui/messages/%s/attachments/%s", msgs[i].ID, msgs[i].Attachments[j].ID)
		}
	}
	return msgs
}

func (s *Server) handleUIListPhoneLogs(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	p, err := s.store.GetPhoneByID(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "phone not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 1000
	}
	logs, err := s.store.ListPhoneLogs(r.Context(), p.ID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list phone logs")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) handleUIClearPhoneLogs(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	p, err := s.store.GetPhoneByID(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "phone not found")
		return
	}
	if err := s.store.ClearPhoneLogs(r.Context(), p.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to clear phone logs")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
