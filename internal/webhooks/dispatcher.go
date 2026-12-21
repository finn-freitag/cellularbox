package webhooks

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/events"
	"github.com/finn-freitag/cellularbox/internal/store"
)

const maxInlineAttachmentBytes = 2 * 1024 * 1024 // 2 MB inline base64 cap per attachment

type WebhookAttachmentPayload struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	URL         string `json:"url"`
	DataBase64  string `json:"data_base64,omitempty"`
}

type WebhookEventPayload struct {
	Event     string `json:"event"`
	Timestamp string `json:"timestamp"`
	Phone     struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		PhoneNumber string `json:"phone_number"`
	} `json:"phone"`
	Message struct {
		ID          string                     `json:"id"`
		Type        string                     `json:"type"`
		Direction   string                     `json:"direction"`
		From        string                     `json:"from"`
		To          string                     `json:"to"`
		Subject     string                     `json:"subject,omitempty"`
		Body        string                     `json:"body"`
		CreatedAt   string                     `json:"created_at"`
		Attachments []WebhookAttachmentPayload `json:"attachments,omitempty"`
	} `json:"message"`
}

// BalanceEventPayload is sent for "balance.low".
type BalanceEventPayload struct {
	Event     string `json:"event"`
	Timestamp string `json:"timestamp"`
	Phone     struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		PhoneNumber string `json:"phone_number"`
	} `json:"phone"`
	Balance struct {
		Amount    string `json:"amount"`
		Currency  string `json:"currency"`
		Threshold string `json:"threshold"`
		Raw       string `json:"raw"`
		UpdatedAt string `json:"updated_at"`
	} `json:"balance"`
}

type Dispatcher struct {
	store       *store.Store
	events      *events.Broker
	mediaDir    string
	publicURL   string
	httpClient  *http.Client
	RetryDelays []time.Duration

	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

func NewDispatcher(st *store.Store, ev *events.Broker, mediaDir, publicURL string) *Dispatcher {
	ctx, cancel := context.WithCancel(context.Background())
	return &Dispatcher{
		store:       st,
		events:      ev,
		mediaDir:    mediaDir,
		publicURL:   strings.TrimRight(publicURL, "/"),
		httpClient:  newHTTPClient(false),
		RetryDelays: []time.Duration{0, 2 * time.Second, 6 * time.Second, 15 * time.Second},
		ctx:         ctx,
		cancel:      cancel,
	}
}

// SetAllowPrivateTargets permits webhook deliveries to loopback/LAN/private addresses.
// Only enable this on instances where every user is trusted (CELLULARBOX_WEBHOOK_ALLOW_PRIVATE).
func (d *Dispatcher) SetAllowPrivateTargets(allow bool) {
	d.httpClient = newHTTPClient(allow)
}

func (d *Dispatcher) Close() {
	d.cancel()
	d.wg.Wait()
}

// DispatchIncoming asynchronously triggers all matching webhooks for an incoming SMS or MMS.
func (d *Dispatcher) DispatchIncoming(phone store.Phone, msg store.Message) {
	hooks, err := d.store.ListWebhooksByUser(d.ctx, msg.UserID)
	if err != nil {
		slog.Error("list webhooks for incoming message", "err", err, "user_id", msg.UserID)
		return
	}
	eventName := "sms.received"
	if msg.Kind == "mms" {
		eventName = "mms.received"
	}

	for _, wh := range hooks {
		if !wh.MatchesIncoming(eventName, phone.ID, msg.FromNumber) {
			continue
		}
		whCopy := wh
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			payload := d.buildPayload(eventName, phone, msg, whCopy.IncludeInlineMedia)
			_, _ = d.deliverWithRetries(d.ctx, whCopy, msg.ID, eventName, payload, d.RetryDelays)
		}()
	}
}

// DispatchBalanceLow asynchronously triggers all webhooks subscribed to "balance.low" for this phone.
func (d *Dispatcher) DispatchBalanceLow(phone store.Phone) {
	hooks, err := d.store.ListWebhooksByUser(d.ctx, phone.UserID)
	if err != nil {
		slog.Error("list webhooks for low balance", "err", err, "user_id", phone.UserID)
		return
	}
	const eventName = "balance.low"
	var payload BalanceEventPayload
	payload.Event = eventName
	payload.Timestamp = time.Now().UTC().Format(time.RFC3339)
	payload.Phone.ID = phone.ID
	payload.Phone.Name = phone.Name
	payload.Phone.PhoneNumber = phone.PhoneNumber
	payload.Balance.Amount = phone.BalanceAmount
	payload.Balance.Currency = phone.BalanceCurrency
	payload.Balance.Threshold = phone.BalanceAlertThreshold
	payload.Balance.Raw = phone.BalanceRaw
	payload.Balance.UpdatedAt = phone.BalanceUpdatedAt

	for _, wh := range hooks {
		if !wh.MatchesPhoneEvent(eventName, phone.ID) {
			continue
		}
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			_, _ = d.deliverWithRetries(d.ctx, wh, "", eventName, payload, d.RetryDelays)
		}()
	}
}

// SendTest synchronously sends a single test event to the specified webhook and records the delivery.
func (d *Dispatcher) SendTest(ctx context.Context, wh store.Webhook) (store.WebhookDelivery, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	var payload WebhookEventPayload
	payload.Event = "webhook.test"
	payload.Timestamp = now
	payload.Phone.ID = "phn_test00000000"
	payload.Phone.Name = "Test Phone"
	payload.Phone.PhoneNumber = "+4915100000000"
	payload.Message.ID = "msg_test00000000"
	payload.Message.Type = "sms"
	payload.Message.Direction = "inbound"
	payload.Message.From = "+491701234567"
	payload.Message.To = "+4915100000000"
	payload.Message.Body = "CellularBox test webhook delivery"
	payload.Message.CreatedAt = now
	return d.deliverWithRetries(ctx, wh, "", "webhook.test", payload, []time.Duration{0})
}

func (d *Dispatcher) buildPayload(eventName string, phone store.Phone, msg store.Message, includeInline bool) WebhookEventPayload {
	var p WebhookEventPayload
	p.Event = eventName
	p.Timestamp = time.Now().UTC().Format(time.RFC3339)
	p.Phone.ID = phone.ID
	p.Phone.Name = phone.Name
	p.Phone.PhoneNumber = phone.PhoneNumber
	p.Message.ID = msg.ID
	p.Message.Type = msg.Kind
	p.Message.Direction = msg.Direction
	p.Message.From = msg.FromNumber
	p.Message.To = msg.ToNumber
	p.Message.Subject = msg.Subject
	p.Message.Body = msg.Body
	p.Message.CreatedAt = msg.CreatedAt

	for _, a := range msg.Attachments {
		relURL := fmt.Sprintf("/api/v1/messages/%s/attachments/%s", msg.ID, a.ID)
		fullURL := relURL
		if d.publicURL != "" {
			fullURL = d.publicURL + relURL
		}
		ap := WebhookAttachmentPayload{
			ID:          a.ID,
			Filename:    a.Filename,
			ContentType: a.ContentType,
			SizeBytes:   a.SizeBytes,
			URL:         fullURL,
		}
		if includeInline && a.SizeBytes > 0 && a.SizeBytes <= maxInlineAttachmentBytes && a.StoragePath != "" {
			if raw, err := os.ReadFile(filepath.Join(d.mediaDir, a.StoragePath)); err == nil {
				ap.DataBase64 = base64.StdEncoding.EncodeToString(raw)
			}
		}
		p.Message.Attachments = append(p.Message.Attachments, ap)
	}
	return p
}

func (d *Dispatcher) deliverWithRetries(ctx context.Context, wh store.Webhook, msgID, eventName string, payload any, delays []time.Duration) (store.WebhookDelivery, error) {
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return store.WebhookDelivery{}, err
	}

	rec, err := d.store.RecordWebhookDelivery(context.Background(), store.WebhookDelivery{
		WebhookID: wh.ID,
		MessageID: msgID,
		Event:     eventName,
		Status:    "pending",
		Attempts:  0,
	})
	if err != nil {
		return store.WebhookDelivery{}, err
	}

	if len(delays) == 0 {
		delays = []time.Duration{0}
	}

	for i, wait := range delays {
		if wait > 0 {
			select {
			case <-ctx.Done():
				return rec, ctx.Err()
			case <-time.After(wait):
			}
		}

		start := time.Now()
		ts := strconv.FormatInt(start.Unix(), 10)
		sig := auth.SignWebhookHMAC(wh.Secret, ts, bodyBytes)

		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, wh.URL, bytes.NewReader(bodyBytes))
		if reqErr != nil {
			rec.Attempts = i + 1
			rec.Status = "failed"
			rec.ResponseBody = reqErr.Error()
			rec, _ = d.store.RecordWebhookDelivery(context.Background(), rec)
			break
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "CellularBox-Webhook/1.0")
		req.Header.Set("X-CellularBox-Event", eventName)
		req.Header.Set("X-CellularBox-Delivery", rec.ID)
		req.Header.Set("X-CellularBox-Timestamp", ts)
		req.Header.Set("X-CellularBox-Signature", sig)

		resp, doErr := d.httpClient.Do(req)
		rec.Attempts = i + 1
		rec.DurationMs = time.Since(start).Milliseconds()

		if doErr != nil {
			rec.ResponseCode = 0
			rec.ResponseBody = doErr.Error()
			rec.Status = "failed"
			rec, _ = d.store.RecordWebhookDelivery(context.Background(), rec)
			continue
		}

		respBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		_ = resp.Body.Close()
		rec.ResponseCode = resp.StatusCode
		rec.ResponseBody = string(respBytes)

		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			rec.Status = "delivered"
			rec, _ = d.store.RecordWebhookDelivery(context.Background(), rec)
			if d.events != nil {
				d.events.Publish(wh.UserID, "webhook.delivered", rec)
			}
			return rec, nil
		}

		rec.Status = "failed"
		rec, _ = d.store.RecordWebhookDelivery(context.Background(), rec)
		// Do not retry deterministic 4xx client errors (except 408 / 429).
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 && resp.StatusCode != 429 {
			break
		}
	}

	if d.events != nil {
		d.events.Publish(wh.UserID, "webhook.delivered", rec)
	}
	return rec, nil
}
