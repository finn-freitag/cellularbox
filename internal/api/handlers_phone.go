package api

import (
	"io"
	"net/http"
	"strings"

	"github.com/gorilla/websocket"

	"github.com/finn-freitag/cellularbox/internal/store"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  8192,
	WriteBufferSize: 8192,
	CheckOrigin: func(r *http.Request) bool {
		// Authenticated via Bearer phone token (cb_pat_...), not browser cookies.
		return true
	},
}

func (s *Server) handlePhoneWS(w http.ResponseWriter, r *http.Request) {
	phone := currentPhone(r)
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	s.hub.ServePhoneWS(phone, conn)
}

func (s *Server) handlePhoneDownloadMedia(w http.ResponseWriter, r *http.Request) {
	phone := currentPhone(r)
	att, err := s.store.GetAttachmentByID(r.Context(), r.PathValue("attId"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "not_found", "attachment not found")
		return
	}
	msg, err := s.store.GetMessageByIDAnyUser(r.Context(), att.MessageID)
	if err != nil || msg.PhoneID != phone.ID {
		writeErr(w, http.StatusForbidden, "forbidden", "attachment does not belong to this phone")
		return
	}
	s.serveAttachmentFile(w, r, att)
}

func (s *Server) handlePhoneIncomingMMS(w http.ResponseWriter, r *http.Request) {
	phone := currentPhone(r)
	maxBytes := s.cfg.MaxAttachmentMB*1024*1024 + 4*1024*1024
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	if err := r.ParseMultipartForm(8 * 1024 * 1024); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_multipart", "failed to parse incoming MMS multipart upload")
		return
	}

	uid := strings.TrimSpace(r.FormValue("uid"))
	from := strings.TrimSpace(r.FormValue("from"))
	to := strings.TrimSpace(r.FormValue("to"))
	if to == "" {
		to = phone.PhoneNumber
	}
	subject := strings.TrimSpace(r.FormValue("subject"))
	body := r.FormValue("body")

	var savedAtts []store.Attachment
	if r.MultipartForm != nil {
		for _, field := range []string{"files", "attachments", "file"} {
			for _, fh := range r.MultipartForm.File[field] {
				f, err := fh.Open()
				if err != nil {
					writeErr(w, http.StatusBadRequest, "file_open_error", err.Error())
					return
				}
				data, err := io.ReadAll(io.LimitReader(f, s.cfg.MaxAttachmentMB*1024*1024+1))
				_ = f.Close()
				if err != nil {
					writeErr(w, http.StatusBadRequest, "file_read_error", err.Error())
					return
				}
				att, err := s.saveAttachmentBytes(fh.Filename, fh.Header.Get("Content-Type"), data)
				if err != nil {
					writeErr(w, http.StatusBadRequest, "file_save_error", err.Error())
					return
				}
				savedAtts = append(savedAtts, att)
			}
		}
	}

	msg, dup, err := s.store.CreateMessage(r.Context(), store.Message{
		UserID:      phone.UserID,
		PhoneID:     phone.ID,
		PhoneMsgUID: uid,
		Direction:   "inbound",
		Kind:        "mms",
		FromNumber:  from,
		ToNumber:    to,
		Subject:     subject,
		Body:        body,
		Status:      "received",
		PartsCount:  max(1, len(savedAtts)),
	}, savedAtts)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "db_error", "failed to store incoming MMS")
		return
	}

	if !dup {
		s.events.Publish(phone.UserID, "message.created", msg)
		s.webhooks.DispatchIncoming(phone, msg)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"uid":        uid,
		"message_id": msg.ID,
		"duplicate":  dup,
	})
}
