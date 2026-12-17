package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/phonehub"
	"github.com/finn-freitag/cellularbox/internal/store"
)

type sendAttachmentInput struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	DataBase64  string `json:"data_base64"`
	rawBytes    []byte
}

type parsedSendReq struct {
	To            string                `json:"to"`
	From          string                `json:"from"`
	PhoneID       string                `json:"phone_id"`
	Type          string                `json:"type"`
	Subject       string                `json:"subject"`
	Body          string                `json:"body"`
	Wait          bool                  `json:"wait"`
	RequireOnline bool                  `json:"require_online"`
	Attachments   []sendAttachmentInput `json:"attachments"`
}

func (s *Server) parseSendRequest(r *http.Request) (parsedSendReq, error) {
	ct := r.Header.Get("Content-Type")
	var req parsedSendReq

	if strings.HasPrefix(ct, "multipart/form-data") {
		maxBytes := s.cfg.MaxAttachmentMB*1024*1024 + 2*1024*1024
		r.Body = http.MaxBytesReader(nil, r.Body, maxBytes)
		if err := r.ParseMultipartForm(8 * 1024 * 1024); err != nil {
			return req, fmt.Errorf("parse multipart form: %w", err)
		}
		req.To = strings.TrimSpace(r.FormValue("to"))
		req.From = strings.TrimSpace(r.FormValue("from"))
		req.PhoneID = strings.TrimSpace(r.FormValue("phone_id"))
		req.Type = strings.ToLower(strings.TrimSpace(r.FormValue("type")))
		req.Subject = strings.TrimSpace(r.FormValue("subject"))
		req.Body = r.FormValue("body")
		req.Wait, _ = strconv.ParseBool(r.FormValue("wait"))
		req.RequireOnline, _ = strconv.ParseBool(r.FormValue("require_online"))

		if r.MultipartForm != nil {
			for _, fieldName := range []string{"attachments", "file", "files"} {
				for _, fh := range r.MultipartForm.File[fieldName] {
					f, err := fh.Open()
					if err != nil {
						return req, fmt.Errorf("open uploaded file: %w", err)
					}
					data, err := io.ReadAll(io.LimitReader(f, s.cfg.MaxAttachmentMB*1024*1024+1))
					_ = f.Close()
					if err != nil {
						return req, fmt.Errorf("read uploaded file: %w", err)
					}
					req.Attachments = append(req.Attachments, sendAttachmentInput{
						Filename:    fh.Filename,
						ContentType: fh.Header.Get("Content-Type"),
						rawBytes:    data,
					})
				}
			}
		}
	} else {
		// base64 inflates attachments by ~4/3; allow that plus some headroom for text fields.
		jsonLimit := (s.cfg.MaxAttachmentMB*1024*1024)*4/3 + 2*1024*1024
		if err := decodeJSONLimit(r, &req, jsonLimit); err != nil {
			return req, fmt.Errorf("invalid JSON body: %w", err)
		}
		req.To = strings.TrimSpace(req.To)
		req.From = strings.TrimSpace(req.From)
		req.PhoneID = strings.TrimSpace(req.PhoneID)
		req.Type = strings.ToLower(strings.TrimSpace(req.Type))
		req.Subject = strings.TrimSpace(req.Subject)
		for i := range req.Attachments {
			raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(req.Attachments[i].DataBase64))
			if err != nil {
				return req, fmt.Errorf("attachment %d invalid base64: %w", i, err)
			}
			req.Attachments[i].rawBytes = raw
		}
	}
	var total int64
	for _, a := range req.Attachments {
		total += int64(len(a.rawBytes))
	}
	if total > s.cfg.MaxAttachmentMB*1024*1024 {
		return req, fmt.Errorf("attachments exceed maximum total size of %d MB", s.cfg.MaxAttachmentMB)
	}

	if qWait := r.URL.Query().Get("wait"); qWait != "" {
		req.Wait, _ = strconv.ParseBool(qWait)
	}
	if req.To == "" {
		return req, errors.New("'to' phone number is required")
	}
	if req.Type == "" {
		if len(req.Attachments) > 0 || req.Subject != "" {
			req.Type = "mms"
		} else {
			req.Type = "sms"
		}
	}
	if req.Type != "sms" && req.Type != "mms" {
		return req, errors.New("'type' must be 'sms' or 'mms'")
	}
	if req.Type == "sms" && len(req.Attachments) > 0 {
		req.Type = "mms"
	}
	if req.Body == "" && len(req.Attachments) == 0 {
		return req, errors.New("message must contain either 'body' text or at least one attachment")
	}
	return req, nil
}

// errMMSNotSupported is returned when an MMS is addressed to a phone marked as SMS-only.
var errMMSNotSupported = errors.New("this phone is set to SMS only and cannot send MMS")

func (s *Server) selectPhoneForSend(ctx context.Context, userID string, key *store.APIKey, phoneID, fromNumber string, needMMS bool) (store.Phone, error) {
	phones, err := s.store.ListPhonesByUser(ctx, userID)
	if err != nil {
		return store.Phone{}, err
	}
	phones = s.hub.AnnotatePhones(phones)

	allowed := make([]store.Phone, 0, len(phones))
	for _, p := range phones {
		if key != nil && !key.AllowsPhone(p.ID) {
			continue
		}
		allowed = append(allowed, p)
	}
	if len(allowed) == 0 {
		return store.Phone{}, errors.New("no phones are configured or permitted for this key")
	}

	pick := func(p store.Phone) (store.Phone, error) {
		if needMMS && !p.MMSSendEnabled {
			return store.Phone{}, fmt.Errorf("phone %q (%s) is set to SMS only and cannot send MMS: %w", p.Name, p.ID, errMMSNotSupported)
		}
		return p, nil
	}

	if phoneID != "" {
		for _, p := range allowed {
			if p.ID == phoneID {
				return pick(p)
			}
		}
		return store.Phone{}, fmt.Errorf("phone %q not found or not permitted", phoneID)
	}

	if fromNumber != "" {
		normFrom := auth.NormalizeAddress(fromNumber)
		for _, p := range allowed {
			if auth.NormalizeAddress(p.PhoneNumber) == normFrom && normFrom != "" {
				return pick(p)
			}
		}
		return store.Phone{}, fmt.Errorf("no permitted phone matches sender number %q", fromNumber)
	}

	// Automatic selection: only phones that can send this message type.
	candidates := allowed
	if needMMS {
		candidates = make([]store.Phone, 0, len(allowed))
		for _, p := range allowed {
			if p.MMSSendEnabled {
				candidates = append(candidates, p)
			}
		}
		if len(candidates) == 0 {
			return store.Phone{}, fmt.Errorf("none of the permitted phones can send MMS (all are set to SMS only): %w", errMMSNotSupported)
		}
	}
	for _, p := range candidates {
		if p.Online {
			return p, nil
		}
	}
	return candidates[0], nil
}

func (s *Server) enqueueAndDispatchSend(ctx context.Context, userID, apiKeyID string, phone store.Phone, req parsedSendReq) (store.Message, error) {
	if req.RequireOnline && !s.hub.IsOnline(phone.ID) {
		return store.Message{}, phonehub.ErrPhoneOffline
	}
	savedAtts := make([]store.Attachment, 0, len(req.Attachments))
	for _, in := range req.Attachments {
		att, err := s.saveAttachmentBytes(in.Filename, in.ContentType, in.rawBytes)
		if err != nil {
			return store.Message{}, err
		}
		savedAtts = append(savedAtts, att)
	}

	msg, _, err := s.store.CreateMessage(ctx, store.Message{
		UserID:     userID,
		PhoneID:    phone.ID,
		APIKeyID:   apiKeyID,
		Direction:  "outbound",
		Kind:       req.Type,
		FromNumber: phone.PhoneNumber,
		ToNumber:   req.To,
		Subject:    req.Subject,
		Body:       req.Body,
		Status:     "queued",
		PartsCount: 1,
	}, savedAtts)
	if err != nil {
		return store.Message{}, err
	}

	var waitCh <-chan store.Message
	var cancelWait func()
	if req.Wait {
		waitCh, cancelWait = s.hub.SubscribeMessage(msg.ID)
		defer cancelWait()
	}

	s.events.Publish(userID, "message.created", msg)
	dispatched := s.hub.DispatchOutbound(msg)
	if dispatched {
		if refreshed, err := s.store.GetMessageByID(ctx, userID, msg.ID); err == nil {
			msg = refreshed
		}
	}

	if req.Wait && dispatched && waitCh != nil {
		if msg.Status != "sent" && msg.Status != "delivered" && msg.Status != "failed" {
			waitCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
			defer cancel()
			select {
			case waited := <-waitCh:
				msg = waited
			case <-waitCtx.Done():
				if cur, err := s.store.GetMessageByID(context.Background(), userID, msg.ID); err == nil {
					msg = cur
				}
			}
		}
	}
	return msg, nil
}

func (s *Server) handleV1SendMessage(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	parsed, err := s.parseSendRequest(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if !key.CanSendTo(parsed.To) {
		writeErr(w, http.StatusForbidden, "recipient_forbidden", fmt.Sprintf("this API key is not permitted to send messages to %q", parsed.To))
		return
	}
	phone, err := s.selectPhoneForSend(r.Context(), key.UserID, &key, parsed.PhoneID, parsed.From, parsed.Type == "mms")
	if err != nil {
		if errors.Is(err, errMMSNotSupported) {
			writeErr(w, http.StatusUnprocessableEntity, "mms_not_supported", err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, "phone_unavailable", err.Error())
		return
	}
	msg, err := s.enqueueAndDispatchSend(r.Context(), key.UserID, key.ID, phone, parsed)
	if err != nil {
		if errors.Is(err, phonehub.ErrPhoneOffline) {
			writeErr(w, http.StatusConflict, "phone_offline", "selected phone is currently offline")
			return
		}
		writeErr(w, http.StatusBadRequest, "send_failed", err.Error())
		return
	}
	status := http.StatusAccepted
	if msg.Status == "sent" || msg.Status == "delivered" {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{"message": s.decorateMessageV1(msg)})
}

func (s *Server) handleV1ListIncoming(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	if key.ReceiveMode == auth.ScopeNone {
		writeErr(w, http.StatusForbidden, "receive_forbidden", "this API key does not have permission to receive messages")
		return
	}
	q := r.URL.Query()
	phoneID := strings.TrimSpace(q.Get("phone_id"))
	if phoneID != "" && !key.AllowsPhone(phoneID) {
		writeErr(w, http.StatusForbidden, "phone_forbidden", "this API key cannot access the requested phone")
		return
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	sinceSeq, _ := strconv.ParseInt(q.Get("since_seq"), 10, 64)

	// Over-fetch slightly when filtering by allowlist in Go so normalization rules match identically.
	raw, err := s.store.ListMessages(r.Context(), store.MessageFilter{
		UserID:    key.UserID,
		PhoneID:   phoneID,
		Direction: "inbound",
		Kind:      q.Get("type"),
		SinceSeq:  sinceSeq,
		SinceISO:  q.Get("since"),
		Search:    q.Get("q"),
		Limit:     min(500, limit*3),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to fetch incoming messages")
		return
	}

	fromFilter := strings.TrimSpace(q.Get("from"))
	normFromFilter := auth.NormalizeAddress(fromFilter)

	filtered := make([]store.Message, 0, len(raw))
	for _, m := range raw {
		if !key.AllowsPhone(m.PhoneID) {
			continue
		}
		if !key.CanReceiveFrom(m.FromNumber) {
			continue
		}
		if normFromFilter != "" && auth.NormalizeAddress(m.FromNumber) != normFromFilter {
			continue
		}
		filtered = append(filtered, s.decorateMessageV1(m))
		if len(filtered) >= limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": filtered})
}

func (s *Server) handleV1ListMessages(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	sinceSeq, _ := strconv.ParseInt(q.Get("since_seq"), 10, 64)
	raw, err := s.store.ListMessages(r.Context(), store.MessageFilter{
		UserID:    key.UserID,
		PhoneID:   q.Get("phone_id"),
		Direction: q.Get("direction"),
		Kind:      q.Get("type"),
		SinceSeq:  sinceSeq,
		SinceISO:  q.Get("since"),
		Limit:     min(500, limit*3),
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list messages")
		return
	}
	out := make([]store.Message, 0, len(raw))
	for _, m := range raw {
		if !s.apiKeyCanReadMessage(key, m) {
			continue
		}
		out = append(out, s.decorateMessageV1(m))
		if len(out) >= limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": out})
}

func (s *Server) handleV1GetMessage(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	m, err := s.store.GetMessageByID(r.Context(), key.UserID, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "message not found")
		return
	}
	if !s.apiKeyCanReadMessage(key, m) {
		writeErr(w, http.StatusForbidden, "forbidden", "this API key does not have permission to view this message")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"message": s.decorateMessageV1(m)})
}

func (s *Server) handleV1GetAttachment(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	m, err := s.store.GetMessageByID(r.Context(), key.UserID, r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "message not found")
		return
	}
	if !s.apiKeyCanReadMessage(key, m) {
		writeErr(w, http.StatusForbidden, "forbidden", "this API key does not have permission to view this attachment")
		return
	}
	att, err := s.store.GetAttachmentByID(r.Context(), r.PathValue("attId"))
	if err != nil || att.MessageID != m.ID {
		writeErr(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	s.serveAttachmentFile(w, r, att)
}

func (s *Server) handleV1ListPhones(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	phones, err := s.store.ListPhonesByUser(r.Context(), key.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list phones")
		return
	}
	phones = s.hub.AnnotatePhones(phones)
	allowed := make([]store.Phone, 0, len(phones))
	for _, p := range phones {
		if key.AllowsPhone(p.ID) {
			allowed = append(allowed, p)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"phones": allowed})
}

func (s *Server) handleV1TriggerUSSD(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	phoneID := r.PathValue("id")
	if !key.AllowUSSD || !key.AllowsPhone(phoneID) {
		writeErr(w, http.StatusForbidden, "ussd_forbidden", "this API key is not permitted to run USSD requests on this phone")
		return
	}
	p, err := s.store.GetPhoneByID(r.Context(), key.UserID, phoneID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "phone not found")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	res, err := s.hub.TriggerUSSD(ctx, p, "", true)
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
	updated, _ := s.store.GetPhoneByID(r.Context(), key.UserID, phoneID)
	updated.Online = s.hub.IsOnline(phoneID)
	writeJSON(w, http.StatusOK, map[string]any{"result": res, "phone": updated})
}

func (s *Server) apiKeyCanReadMessage(key store.APIKey, m store.Message) bool {
	if !key.AllowsPhone(m.PhoneID) {
		return false
	}
	if m.Direction == "inbound" {
		return key.CanReceiveFrom(m.FromNumber)
	}
	if m.APIKeyID == key.ID {
		return true
	}
	return key.CanSendTo(m.ToNumber)
}

func (s *Server) decorateMessageV1(m store.Message) store.Message {
	for i := range m.Attachments {
		rel := fmt.Sprintf("/api/v1/messages/%s/attachments/%s", m.ID, m.Attachments[i].ID)
		if s.cfg.PublicURL != "" {
			m.Attachments[i].URL = s.cfg.PublicURL + rel
		} else {
			m.Attachments[i].URL = rel
		}
	}
	return m
}

// handleV1ListPhoneLogs returns a phone's activity log. The log mentions every number the phone
// talks to, so only keys without number restrictions may read it.
func (s *Server) handleV1ListPhoneLogs(w http.ResponseWriter, r *http.Request) {
	key := currentAPIKey(r)
	phoneID := r.PathValue("id")
	if !key.AllowsPhone(phoneID) || key.SendMode != auth.ScopeAll || key.ReceiveMode != auth.ScopeAll {
		writeErr(w, http.StatusForbidden, "logs_forbidden", "reading phone logs requires an API key with unrestricted send and receive scope for this phone")
		return
	}
	p, err := s.store.GetPhoneByID(r.Context(), key.UserID, phoneID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "phone not found")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 300
	}
	logs, err := s.store.ListPhoneLogs(r.Context(), p.ID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to list phone logs")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}
