package phonehub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/events"
	"github.com/finn-freitag/cellularbox/internal/store"
	"github.com/finn-freitag/cellularbox/internal/ussd"
	"github.com/finn-freitag/cellularbox/internal/webhooks"
)

var (
	ErrPhoneOffline = errors.New("phone is offline")
	ErrUSSDTimeout  = errors.New("ussd request timed out")
)

type USSDResult struct {
	Raw      string `json:"raw"`
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
	Error    string `json:"error,omitempty"`
}

type phoneConn struct {
	phoneID string
	userID  string
	ws      *websocket.Conn
	writeMu sync.Mutex
	closed  chan struct{}
}

func (c *phoneConn) sendJSON(v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.ws.SetWriteDeadline(time.Now().Add(15 * time.Second))
	return c.ws.WriteJSON(v)
}

type inboundFrame struct {
	Type           string   `json:"type"`
	PhoneNumber    string   `json:"phone_number"`
	Carrier        string   `json:"carrier"`
	DeviceModel    string   `json:"device_model"`
	AndroidVersion string   `json:"android_version"`
	AppVersion     string   `json:"app_version"`
	SimSlot        int      `json:"sim_slot"`
	BatteryPct     int      `json:"battery_pct"`
	SignalDbm      int      `json:"signal_dbm"`
	Capabilities   []string `json:"capabilities"`

	// sms_received
	UID        string `json:"uid"`
	From       string `json:"from"`
	To         string `json:"to"`
	Body       string `json:"body"`
	PartsCount int    `json:"parts_count"`

	// message_status
	MessageID string `json:"message_id"`
	Status    string `json:"status"`
	Error     string `json:"error"`

	// ussd_result
	RequestID string `json:"request_id"`
	Raw       string `json:"raw"`

	// log
	Boot    string          `json:"boot"`
	Entries []logFrameEntry `json:"entries"`
}

type logFrameEntry struct {
	Seq  int64  `json:"seq"`
	TS   int64  `json:"ts"`
	Text string `json:"text"`
}

// serverLog appends a server-side line to a phone's activity log and streams it to the dashboard.
func (h *Hub) serverLog(phoneID, userID, format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	inserted, err := h.store.AppendPhoneLogs(context.Background(), phoneID, []store.PhoneLog{{Source: "server", Text: text}})
	if err != nil || len(inserted) == 0 {
		return
	}
	h.events.Publish(userID, "phone.log", map[string]any{"phone_id": phoneID, "logs": inserted})
}

type Hub struct {
	store    *store.Store
	events   *events.Broker
	webhooks *webhooks.Dispatcher

	mu          sync.RWMutex
	conns       map[string]*phoneConn
	msgWaiters  map[string][]chan store.Message
	ussdWaiters map[string]chan USSDResult

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

func NewHub(st *store.Store, ev *events.Broker, wh *webhooks.Dispatcher) *Hub {
	ctx, cancel := context.WithCancel(context.Background())
	h := &Hub{
		store:       st,
		events:      ev,
		webhooks:    wh,
		conns:       make(map[string]*phoneConn),
		msgWaiters:  make(map[string][]chan store.Message),
		ussdWaiters: make(map[string]chan USSDResult),
		ctx:         ctx,
		cancel:      cancel,
	}
	h.wg.Add(1)
	go h.ussdSchedulerLoop()
	return h
}

func (h *Hub) Close() {
	h.cancel()
	h.mu.Lock()
	for _, c := range h.conns {
		_ = c.ws.Close()
	}
	h.mu.Unlock()
	h.wg.Wait()
}

func (h *Hub) IsOnline(phoneID string) bool {
	h.mu.RLock()
	_, ok := h.conns[phoneID]
	h.mu.RUnlock()
	return ok
}

func (h *Hub) AnnotatePhones(phones []store.Phone) []store.Phone {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for i := range phones {
		_, phones[i].Online = h.conns[phones[i].ID]
	}
	return phones
}

func (h *Hub) DisconnectPhone(phoneID string) {
	h.mu.Lock()
	c, ok := h.conns[phoneID]
	if ok {
		delete(h.conns, phoneID)
	}
	h.mu.Unlock()
	if ok {
		_ = c.ws.Close()
	}
}

// ServePhoneWS manages the lifecycle of a connected Android phone WebSocket session.
func (h *Hub) ServePhoneWS(phone store.Phone, ws *websocket.Conn) {
	pc := &phoneConn{
		phoneID: phone.ID,
		userID:  phone.UserID,
		ws:      ws,
		closed:  make(chan struct{}),
	}

	h.mu.Lock()
	old := h.conns[phone.ID]
	h.conns[phone.ID] = pc
	h.mu.Unlock()
	if old != nil {
		_ = old.ws.Close()
	}

	_ = h.store.TouchPhoneSeen(h.ctx, phone.ID, -1, 0)
	if refreshed, err := h.store.GetPhoneByIDAnyUser(h.ctx, phone.ID); err == nil {
		refreshed.Online = true
		h.events.Publish(phone.UserID, "phone.updated", refreshed)
	}

	_ = pc.sendJSON(map[string]any{
		"type":             "welcome",
		"phone_id":         phone.ID,
		"name":             phone.Name,
		"effective_number": phone.PhoneNumber,
		"ussd_code":        phone.USSDCode,
	})

	connectedAt := time.Now()
	h.serverLog(phone.ID, phone.UserID, "Phone connected (%s)", ws.RemoteAddr())

	// Drain any queued outbound SMS/MMS immediately upon connection.
	go h.drainQueuedOutbound(pc)

	ws.SetReadLimit(2 * 1024 * 1024)
	_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
	ws.SetPongHandler(func(string) error {
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		return nil
	})

	// Server-side ping ticker keeps NAT mappings alive on mobile carriers.
	pingDone := make(chan struct{})
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-h.ctx.Done():
				return
			case <-ticker.C:
				pc.writeMu.Lock()
				_ = ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
				err := ws.WriteMessage(websocket.PingMessage, nil)
				pc.writeMu.Unlock()
				if err != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()

	var readErr error
	defer func() {
		close(pingDone)
		close(pc.closed)
		_ = ws.Close()
		h.mu.Lock()
		stillCurrent := h.conns[phone.ID] == pc
		if stillCurrent {
			delete(h.conns, phone.ID)
		}
		h.mu.Unlock()
		reason := "replaced by a newer connection"
		if stillCurrent {
			reason = "connection lost"
			if readErr != nil {
				reason = readErr.Error()
			}
		}
		h.serverLog(phone.ID, phone.UserID, "Phone disconnected after %s (%s)", time.Since(connectedAt).Round(time.Second), reason)
		if stillCurrent {
			if p, err := h.store.GetPhoneByIDAnyUser(context.Background(), phone.ID); err == nil {
				p.Online = false
				h.events.Publish(phone.UserID, "phone.updated", p)
			}
		}
	}()

	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			readErr = err
			return
		}
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))

		var frame inboundFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			slog.Warn("invalid phone ws frame", "phone_id", phone.ID, "err", err)
			continue
		}
		h.handleFrame(pc, frame)
	}
}

func (h *Hub) handleFrame(pc *phoneConn, f inboundFrame) {
	ctx := context.Background()
	switch f.Type {
	case "hello", "telemetry":
		p, err := h.store.UpdatePhoneTelemetry(ctx, pc.phoneID, store.PhoneTelemetry{
			ReportedNumber: f.PhoneNumber,
			Carrier:        f.Carrier,
			DeviceModel:    f.DeviceModel,
			AndroidVersion: f.AndroidVersion,
			AppVersion:     f.AppVersion,
			SimSlot:        f.SimSlot,
			BatteryPct:     f.BatteryPct,
			SignalDbm:      f.SignalDbm,
			Capabilities:   f.Capabilities,
		})
		if err == nil {
			p.Online = true
			h.events.Publish(pc.userID, "phone.updated", p)
			go h.checkPhoneKeepalive(h.ctx, p, time.Now().UTC())
		}
		_ = pc.sendJSON(map[string]any{"type": "hello_ack", "effective_number": p.PhoneNumber})

	case "log":
		logs := make([]store.PhoneLog, 0, len(f.Entries))
		var maxSeq int64
		for _, e := range f.Entries {
			if e.Text == "" {
				continue
			}
			logs = append(logs, store.PhoneLog{Source: "phone", TS: store.FormatPhoneTS(e.TS), Boot: f.Boot, Seq: e.Seq, Text: e.Text})
			maxSeq = max(maxSeq, e.Seq)
		}
		inserted, err := h.store.AppendPhoneLogs(ctx, pc.phoneID, logs)
		if err != nil {
			slog.Warn("store phone log", "phone_id", pc.phoneID, "err", err)
			return
		}
		_ = pc.sendJSON(map[string]any{"type": "log_ack", "boot": f.Boot, "seq": maxSeq})
		if len(inserted) > 0 {
			h.events.Publish(pc.userID, "phone.log", map[string]any{"phone_id": pc.phoneID, "logs": inserted})
		}

	case "heartbeat", "ping":
		_ = h.store.TouchPhoneSeen(ctx, pc.phoneID, f.BatteryPct, f.SignalDbm)
		_ = pc.sendJSON(map[string]any{"type": "pong"})

	case "sms_received":
		p, err := h.store.GetPhoneByIDAnyUser(ctx, pc.phoneID)
		if err != nil {
			return
		}
		toNum := f.To
		if toNum == "" {
			toNum = p.PhoneNumber
		}
		msg, dup, err := h.store.CreateMessage(ctx, store.Message{
			UserID:      pc.userID,
			PhoneID:     pc.phoneID,
			PhoneMsgUID: f.UID,
			Direction:   "inbound",
			Kind:        "sms",
			FromNumber:  f.From,
			ToNumber:    toNum,
			Body:        f.Body,
			Status:      "received",
			PartsCount:  max(1, f.PartsCount),
		}, nil)
		if err != nil {
			slog.Error("save incoming sms", "phone_id", pc.phoneID, "err", err)
			return
		}
		_ = pc.sendJSON(map[string]any{
			"type":       "ack",
			"uid":        f.UID,
			"message_id": msg.ID,
		})
		if !dup {
			h.events.Publish(pc.userID, "message.created", msg)
			h.webhooks.DispatchIncoming(p, msg)
		}

	case "message_status":
		if f.MessageID == "" {
			return
		}
		status := f.Status
		switch status {
		case "sent", "delivered", "failed", "dispatched":
		default:
			return
		}
		msg, err := h.store.UpdateMessageStatus(ctx, pc.phoneID, f.MessageID, status, f.Error, f.PartsCount)
		if err != nil {
			return
		}
		if f.Error != "" {
			h.serverLog(pc.phoneID, pc.userID, "Phone reported %s for %s: %s", status, f.MessageID, f.Error)
		} else {
			h.serverLog(pc.phoneID, pc.userID, "Phone reported %s for %s", status, f.MessageID)
		}
		h.events.Publish(pc.userID, "message.updated", msg)
		if status == "sent" || status == "delivered" || status == "failed" {
			h.notifyMessageWaiters(msg)
			ok := status == "sent" || status == "delivered"
			if updatedPhone, matched, err := h.store.MarkPhoneKeepaliveResult(ctx, pc.phoneID, msg.ID, ok, f.Error); err == nil {
				if matched || (ok && updatedPhone.KeepaliveEnabled && updatedPhone.KeepaliveResetOnActivity) {
					updatedPhone.Online = h.IsOnline(pc.phoneID)
					h.events.Publish(pc.userID, "phone.updated", updatedPhone)
				}
			}
		}

	case "ussd_result":
		p, err := h.store.GetPhoneByIDAnyUser(ctx, pc.phoneID)
		if err != nil {
			return
		}
		amt, cur := ussd.ParseBalance(f.Raw, p.USSDRegex)
		if f.Error != "" {
			h.serverLog(pc.phoneID, pc.userID, "USSD result error: %s", f.Error)
		} else {
			h.serverLog(pc.phoneID, pc.userID, "USSD result received")
		}
		updated, err := h.store.UpdatePhoneBalance(ctx, pc.phoneID, amt, cur, f.Raw, f.Error)
		if err == nil {
			if f.Error == "" && amt != "" {
				updated = h.CheckBalanceAlert(ctx, updated)
			}
			updated.Online = h.IsOnline(pc.phoneID)
			h.events.Publish(pc.userID, "phone.updated", updated)
		}
		if f.RequestID != "" {
			h.mu.Lock()
			ch, ok := h.ussdWaiters[f.RequestID]
			if ok {
				delete(h.ussdWaiters, f.RequestID)
			}
			h.mu.Unlock()
			if ok {
				ch <- USSDResult{
					Raw:      f.Raw,
					Amount:   amt,
					Currency: cur,
					Error:    f.Error,
				}
			}
		}
	}
}

func (h *Hub) drainQueuedOutbound(pc *phoneConn) {
	msgs, err := h.store.ListQueuedOutboundForPhone(context.Background(), pc.phoneID)
	if err != nil {
		return
	}
	for _, m := range msgs {
		_ = h.pushOutboundToConn(pc, m)
	}
}

// DispatchOutbound pushes an already-persisted outbound SMS or MMS to the phone if online.
// If the phone is currently offline, the message stays in 'queued' state and will be sent automatically upon reconnect.
func (h *Hub) DispatchOutbound(msg store.Message) bool {
	h.mu.RLock()
	pc := h.conns[msg.PhoneID]
	h.mu.RUnlock()
	if pc == nil {
		h.serverLog(msg.PhoneID, msg.UserID, "Phone offline — %s %s queued until it reconnects", msg.Kind, msg.ID)
		return false
	}
	return h.pushOutboundToConn(pc, msg) == nil
}

func (h *Hub) pushOutboundToConn(pc *phoneConn, msg store.Message) error {
	var payload map[string]any
	if msg.Kind == "mms" {
		atts := make([]map[string]any, 0, len(msg.Attachments))
		for _, a := range msg.Attachments {
			atts = append(atts, map[string]any{
				"id":           a.ID,
				"filename":     a.Filename,
				"content_type": a.ContentType,
				"size_bytes":   a.SizeBytes,
				"download_url": fmt.Sprintf("/api/phone/media/%s", a.ID),
			})
		}
		payload = map[string]any{
			"type":        "send_mms",
			"message_id":  msg.ID,
			"to":          msg.ToNumber,
			"subject":     msg.Subject,
			"body":        msg.Body,
			"attachments": atts,
		}
	} else {
		payload = map[string]any{
			"type":       "send_sms",
			"message_id": msg.ID,
			"to":         msg.ToNumber,
			"body":       msg.Body,
		}
	}

	if err := pc.sendJSON(payload); err != nil {
		h.serverLog(pc.phoneID, pc.userID, "Push of %s %s failed: %v", msg.Kind, msg.ID, err)
		return err
	}
	if msg.Status == "queued" {
		h.serverLog(pc.phoneID, pc.userID, "Pushed %s %s to phone (-> %s)", msg.Kind, msg.ID, msg.ToNumber)
	} else {
		h.serverLog(pc.phoneID, pc.userID, "Re-pushed %s %s (still %s, no final status from phone yet)", msg.Kind, msg.ID, msg.Status)
	}
	if msg.Status == "queued" {
		if updated, err := h.store.UpdateMessageStatus(context.Background(), pc.phoneID, msg.ID, "dispatched", "", 0); err == nil {
			h.events.Publish(pc.userID, "message.updated", updated)
		}
	}
	return nil
}

// SubscribeMessage registers a waiter channel before dispatching so ultra-fast replies cannot race ahead.
func (h *Hub) SubscribeMessage(messageID string) (<-chan store.Message, func()) {
	ch := make(chan store.Message, 1)
	h.mu.Lock()
	h.msgWaiters[messageID] = append(h.msgWaiters[messageID], ch)
	h.mu.Unlock()

	cancel := func() {
		h.mu.Lock()
		list := h.msgWaiters[messageID]
		for i, c := range list {
			if c == ch {
				h.msgWaiters[messageID] = append(list[:i], list[i+1:]...)
				break
			}
		}
		if len(h.msgWaiters[messageID]) == 0 {
			delete(h.msgWaiters, messageID)
		}
		h.mu.Unlock()
	}
	return ch, cancel
}

// WaitForMessage blocks until the phone reports sent/delivered/failed for messageID or ctx expires.
func (h *Hub) WaitForMessage(ctx context.Context, messageID string) (store.Message, error) {
	ch, cancel := h.SubscribeMessage(messageID)
	defer cancel()

	// Check if already terminal after registering waiter to avoid race.
	if cur, err := h.store.GetMessageByIDAnyUser(ctx, messageID); err == nil {
		if cur.Status == "sent" || cur.Status == "delivered" || cur.Status == "failed" {
			return cur, nil
		}
	}

	select {
	case m := <-ch:
		return m, nil
	case <-ctx.Done():
		cur, err := h.store.GetMessageByIDAnyUser(context.Background(), messageID)
		return cur, err
	}
}

func (h *Hub) notifyMessageWaiters(msg store.Message) {
	h.mu.Lock()
	waiters := h.msgWaiters[msg.ID]
	delete(h.msgWaiters, msg.ID)
	h.mu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- msg:
		default:
		}
	}
}

// TriggerUSSD sends a USSD request to an online phone and optionally waits for the carrier response.
func (h *Hub) TriggerUSSD(ctx context.Context, phone store.Phone, overrideCode string, wait bool) (USSDResult, error) {
	code := overrideCode
	if code == "" {
		code = phone.USSDCode
	}
	if code == "" {
		return USSDResult{}, errors.New("no USSD code configured for this phone")
	}

	h.mu.RLock()
	pc := h.conns[phone.ID]
	h.mu.RUnlock()
	if pc == nil {
		return USSDResult{}, ErrPhoneOffline
	}

	reqID := auth.NewID("ussd")
	var ch chan USSDResult
	if wait {
		ch = make(chan USSDResult, 1)
		h.mu.Lock()
		h.ussdWaiters[reqID] = ch
		h.mu.Unlock()
		defer func() {
			h.mu.Lock()
			delete(h.ussdWaiters, reqID)
			h.mu.Unlock()
		}()
	}

	if err := pc.sendJSON(map[string]any{
		"type":       "run_ussd",
		"request_id": reqID,
		"code":       code,
	}); err != nil {
		h.serverLog(phone.ID, phone.UserID, "USSD %s push failed: %v", code, err)
		return USSDResult{}, err
	}
	h.serverLog(phone.ID, phone.UserID, "Pushed USSD request %s", code)

	if !wait {
		return USSDResult{}, nil
	}
	select {
	case res := <-ch:
		return res, nil
	case <-ctx.Done():
		return USSDResult{}, ErrUSSDTimeout
	}
}

// CheckBalanceAlert notifies the user once when the phone's prepaid balance is below the configured
// threshold (SMS and "balance.low" webhooks) and re-arms the alert once the balance has recovered.
func (h *Hub) CheckBalanceAlert(ctx context.Context, p store.Phone) store.Phone {
	if p.BalanceAlertThreshold == "" {
		return p
	}
	if !p.BalanceLow {
		if p.BalanceAlertSentAt != "" {
			if err := h.store.RearmBalanceAlert(ctx, p.ID); err != nil {
				slog.Error("re-arm low-balance alert", "phone_id", p.ID, "err", err)
				return p
			}
			p.BalanceAlertSentAt = ""
		}
		return p
	}
	claimed, err := h.store.ClaimBalanceAlert(ctx, p.ID)
	if err != nil {
		slog.Error("claim low-balance alert", "phone_id", p.ID, "err", err)
		return p
	}
	if !claimed {
		return p
	}

	balance := ussd.FormatBalance(p.BalanceAmount, p.BalanceCurrency)
	h.serverLog(p.ID, p.UserID, "Prepaid balance low: %s (alert below %s)", balance, p.BalanceAlertThreshold)
	h.webhooks.DispatchBalanceLow(p)

	if p.BalanceAlertTo != "" {
		label := p.Name
		if p.PhoneNumber != "" {
			label += " (" + p.PhoneNumber + ")"
		}
		msg, _, err := h.store.CreateMessage(ctx, store.Message{
			UserID:     p.UserID,
			PhoneID:    p.ID,
			Direction:  "outbound",
			Kind:       "sms",
			FromNumber: p.PhoneNumber,
			ToNumber:   p.BalanceAlertTo,
			Body:       fmt.Sprintf("CellularBox: low prepaid balance on %s: %s left (alert below %s).", label, balance, p.BalanceAlertThreshold),
			Status:     "queued",
			PartsCount: 1,
		}, nil)
		if err != nil {
			slog.Error("create low-balance alert SMS", "phone_id", p.ID, "err", err)
		} else {
			h.events.Publish(p.UserID, "message.created", msg)
			h.DispatchOutbound(msg)
		}
	}

	if refreshed, err := h.store.GetPhoneByIDAnyUser(ctx, p.ID); err == nil {
		return refreshed
	}
	return p
}

// SendKeepaliveNow creates and dispatches a SIM life-sign SMS for phone immediately.
func (h *Hub) SendKeepaliveNow(ctx context.Context, phone store.Phone) (store.Message, error) {
	to := strings.TrimSpace(phone.KeepaliveTo)
	if to == "" {
		return store.Message{}, errors.New("no life-sign recipient phone number configured for this phone")
	}
	if !h.IsOnline(phone.ID) {
		return store.Message{}, ErrPhoneOffline
	}
	body := strings.TrimSpace(phone.KeepaliveBody)
	if body == "" {
		body = store.DefaultKeepaliveBody
	}
	body = strings.NewReplacer(
		"{phone}", phone.PhoneNumber,
		"{name}", phone.Name,
		"{date}", time.Now().UTC().Format("2006-01-02"),
	).Replace(body)

	msg, _, err := h.store.CreateMessage(ctx, store.Message{
		UserID:     phone.UserID,
		PhoneID:    phone.ID,
		Direction:  "outbound",
		Kind:       "sms",
		FromNumber: phone.PhoneNumber,
		ToNumber:   to,
		Body:       body,
		Status:     "queued",
		PartsCount: 1,
	}, nil)
	if err != nil {
		return store.Message{}, err
	}

	updatedPhone, err := h.store.MarkPhoneKeepaliveDispatched(ctx, phone.ID, msg.ID)
	if err == nil {
		updatedPhone.Online = h.IsOnline(phone.ID)
		h.events.Publish(phone.UserID, "phone.updated", updatedPhone)
	}

	h.events.Publish(phone.UserID, "message.created", msg)
	if h.DispatchOutbound(msg) {
		if refreshed, err := h.store.GetMessageByIDAnyUser(ctx, msg.ID); err == nil {
			msg = refreshed
		}
	}
	return msg, nil
}

// CheckKeepalives evaluates all connected phones and dispatches any overdue SIM life-sign SMS.
func (h *Hub) CheckKeepalives(ctx context.Context) {
	phones, err := h.store.ListAllPhones(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, p := range phones {
		h.checkPhoneKeepalive(ctx, p, now)
	}
}

func (h *Hub) checkPhoneKeepalive(ctx context.Context, p store.Phone, now time.Time) {
	if !p.KeepaliveEnabled || strings.TrimSpace(p.KeepaliveTo) == "" || !h.IsOnline(p.ID) {
		return
	}
	nextDue, ok := p.KeepaliveNextDueTime()
	if !ok || now.Before(nextDue) {
		return
	}

	// Avoid duplicate dispatches while an earlier life-sign SMS is still in flight (< 24h)
	// or within the 6-hour retry cooldown after a failed attempt.
	if p.KeepaliveLastAttemptAt != "" {
		if lastAttempt, err := time.Parse(time.RFC3339Nano, p.KeepaliveLastAttemptAt); err == nil {
			if p.KeepalivePendingMsgID != "" && now.Sub(lastAttempt) < 24*time.Hour {
				return
			}
			if p.KeepalivePendingMsgID == "" && now.Sub(lastAttempt) < 6*time.Hour {
				return
			}
		}
	}

	slog.Info("dispatching scheduled SIM life-sign SMS", "phone_id", p.ID, "name", p.Name, "to", p.KeepaliveTo)
	if _, err := h.SendKeepaliveNow(ctx, p); err != nil {
		slog.Warn("scheduled SIM life-sign SMS failed to dispatch", "phone_id", p.ID, "err", err)
	}
}

// ussdRetryDelay spaces out scheduled USSD checks that fail or never answer; without it an
// overdue check would be repeated on every scheduler tick.
const ussdRetryDelay = 15 * time.Minute

func (h *Hub) ussdSchedulerLoop() {
	defer h.wg.Done()
	lastAttempt := make(map[string]time.Time)
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-h.ctx.Done():
			return
		case <-ticker.C:
			phones, err := h.store.ListAllPhones(h.ctx)
			if err != nil {
				continue
			}
			now := time.Now().UTC()
			for _, p := range phones {
				h.checkPhoneKeepalive(h.ctx, p, now)
				if p.USSDIntervalMin <= 0 || p.USSDCode == "" || !h.IsOnline(p.ID) {
					continue
				}
				interval := time.Duration(p.USSDIntervalMin) * time.Minute
				if last, ok := lastAttempt[p.ID]; ok && now.Sub(last) < min(interval, ussdRetryDelay) {
					continue
				}
				due := false
				if p.BalanceUpdatedAt == "" {
					due = true
				} else if last, err := time.Parse(time.RFC3339Nano, p.BalanceUpdatedAt); err == nil {
					if now.Sub(last) >= interval {
						due = true
					}
				}
				if due {
					lastAttempt[p.ID] = now
					_, _ = h.TriggerUSSD(h.ctx, p, "", false)
				}
			}
		}
	}
}
