package api_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/finn-freitag/cellularbox/docs"
	"github.com/finn-freitag/cellularbox/internal/api"
	"github.com/finn-freitag/cellularbox/internal/auth"
	"github.com/finn-freitag/cellularbox/internal/config"
	"github.com/finn-freitag/cellularbox/internal/events"
	"github.com/finn-freitag/cellularbox/internal/phonehub"
	"github.com/finn-freitag/cellularbox/internal/store"
	"github.com/finn-freitag/cellularbox/internal/webhooks"
)

func TestFullEndToEndGateway(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Config{
		ListenAddr:      ":0",
		DataDir:         tmp,
		DBPath:          filepath.Join(tmp, "test.db"),
		MediaDir:        filepath.Join(tmp, "media"),
		MaxAttachmentMB: 10,
		SessionTTLHours: 24,
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ev := events.NewBroker()
	wh := webhooks.NewDispatcher(st, ev, cfg.MediaDir, "")
	wh.SetAllowPrivateTargets(true) // test receivers run on 127.0.0.1
	wh.RetryDelays = []time.Duration{0}
	defer wh.Close()

	hub := phonehub.NewHub(st, ev, wh)
	defer hub.Close()

	srvHandler, err := api.NewServer(cfg, st, ev, wh, hub, docs.OpenAPIYAML)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srvHandler)
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	uiClient := &http.Client{Jar: jar, Timeout: 10 * time.Second}

	uiReq := func(method, path string, body any) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, ts.URL+path, rdr)
		if err != nil {
			t.Fatal(err)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Requested-With", "CellularBox")
		resp, err := uiClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	// 1. Setup initial admin account
	resp, raw := uiReq(http.MethodPost, "/api/ui/setup", map[string]string{
		"email":    "finn@example.com",
		"name":     "Finn",
		"password": "super-secret-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed (%d): %s", resp.StatusCode, raw)
	}

	// 2. Create a Phone Access Token with USSD code *100#
	resp, raw = uiReq(http.MethodPost, "/api/ui/phones", map[string]string{
		"name":      "Nexus 5X (Android 6.0)",
		"ussd_code": "*100#",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create phone failed (%d): %s", resp.StatusCode, raw)
	}
	var createPhoneResp struct {
		Phone store.Phone `json:"phone"`
		Token string      `json:"token"`
	}
	_ = json.Unmarshal(raw, &createPhoneResp)
	if !strings.HasPrefix(createPhoneResp.Token, "cb_pat_") {
		t.Fatalf("unexpected phone token: %s", createPhoneResp.Token)
	}
	phoneID := createPhoneResp.Phone.ID

	// 3. Connect simulated Android 6.0 phone over WebSocket
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/phone/ws"
	wsHeaders := http.Header{}
	wsHeaders.Set("Authorization", "Bearer "+createPhoneResp.Token)
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, wsHeaders)
	if err != nil {
		t.Fatalf("phone ws dial: %v", err)
	}
	defer ws.Close()

	// Send hello reporting phone number
	if err := ws.WriteJSON(map[string]any{
		"type":            "hello",
		"phone_number":    "+4915199988877",
		"carrier":         "Telekom.de",
		"device_model":    "LGE Nexus 5X",
		"android_version": "6.0.1 (API 23)",
		"app_version":     "1.0.0",
		"battery_pct":     94,
		"capabilities":    []string{"sms", "mms", "ussd"},
	}); err != nil {
		t.Fatalf("send hello: %v", err)
	}

	// Background fake phone loop responding to send_sms, send_mms, and run_ussd!
	var wsWriteMu sync.Mutex
	wsSend := func(v any) {
		wsWriteMu.Lock()
		defer wsWriteMu.Unlock()
		_ = ws.WriteJSON(v)
	}
	downloadedMMS := make(chan []byte, 1)
	go func() {
		for {
			var frame map[string]any
			if err := ws.ReadJSON(&frame); err != nil {
				return
			}
			switch frame["type"] {
			case "send_sms":
				wsSend(map[string]any{
					"type":       "message_status",
					"message_id": frame["message_id"],
					"status":     "sent",
				})
			case "send_mms":
				atts, _ := frame["attachments"].([]any)
				if len(atts) > 0 {
					att0, _ := atts[0].(map[string]any)
					dlURL, _ := att0["download_url"].(string)
					req, _ := http.NewRequest(http.MethodGet, ts.URL+dlURL, nil)
					req.Header.Set("Authorization", "Bearer "+createPhoneResp.Token)
					if r, err := http.DefaultClient.Do(req); err == nil {
						b, _ := io.ReadAll(r.Body)
						_ = r.Body.Close()
						downloadedMMS <- b
					}
				}
				wsSend(map[string]any{
					"type":       "message_status",
					"message_id": frame["message_id"],
					"status":     "sent",
				})
			case "run_ussd":
				wsSend(map[string]any{
					"type":       "ussd_result",
					"request_id": frame["request_id"],
					"raw":        "Ihr aktuelles Guthaben beträgt 19,85 EUR.",
				})
			}
		}
	}()

	time.Sleep(80 * time.Millisecond)

	// 4. Trigger USSD balance refresh and verify parsed balance
	resp, raw = uiReq(http.MethodPost, "/api/ui/phones/"+phoneID+"/ussd", map[string]string{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ussd failed (%d): %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"19.85"`) || !strings.Contains(string(raw), `"EUR"`) {
		t.Fatalf("expected 19.85 EUR in ussd response, got: %s", raw)
	}

	// 5. Create scoped API key: send ONLY to +491701112223, receive ONLY from +491605556667
	resp, raw = uiReq(http.MethodPost, "/api/ui/api-keys", store.APIKeySpec{
		Name:           "Scoped App",
		SendMode:       "allowlist",
		SendNumbers:    []string{"+491701112223"},
		ReceiveMode:    "allowlist",
		ReceiveNumbers: []string{"+491605556667"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create api key failed (%d): %s", resp.StatusCode, raw)
	}
	var keyResp struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(raw, &keyResp)

	apiReq := func(method, path string, body any) (*http.Response, []byte) {
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("Authorization", "Bearer "+keyResp.Secret)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()
		return r, b
	}

	// 6. Attempt sending SMS to disallowed number -> 403 Forbidden
	resp, _ = apiReq(http.MethodPost, "/api/v1/messages/send", map[string]any{
		"to":   "+491709999999",
		"body": "Should be blocked",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed recipient, got %d", resp.StatusCode)
	}

	// 7. Send SMS to allowed number with wait=true -> 200 OK (confirmed sent by simulated phone!)
	resp, raw = apiReq(http.MethodPost, "/api/v1/messages/send", map[string]any{
		"to":   "+49 170 1112223",
		"body": "Hello via CellularBox!",
		"wait": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send allowed sms failed (%d): %s", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"status":"sent"`) {
		t.Fatalf("expected sent status, got %s", raw)
	}

	// 8. Send MMS with binary attachment -> phone downloads exact bytes
	imgBytes := []byte("FAKE_JPEG_DATA_FOR_MMS_TEST")
	resp, raw = apiReq(http.MethodPost, "/api/v1/messages/send", map[string]any{
		"to":      "+491701112223",
		"subject": "Test Photo",
		"body":    "See attached image",
		"wait":    true,
		"attachments": []map[string]string{
			{
				"filename":     "pic.jpg",
				"content_type": "image/jpeg",
				"data_base64":  base64.StdEncoding.EncodeToString(imgBytes),
			},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("send mms failed (%d): %s", resp.StatusCode, raw)
	}
	select {
	case got := <-downloadedMMS:
		if !bytes.Equal(got, imgBytes) {
			t.Fatalf("phone downloaded wrong mms bytes: %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for phone to download mms attachment")
	}

	// 8b. Mark the phone as SMS only: MMS are rejected (API + UI), SMS still work.
	resp, raw = uiReq(http.MethodPut, "/api/ui/phones/"+phoneID, map[string]any{
		"name":             "Nexus 5X (Android 6.0)",
		"ussd_code":        "*100#",
		"mms_send_enabled": false,
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"mms_send_enabled":false`) {
		t.Fatalf("disable mms failed (%d): %s", resp.StatusCode, raw)
	}
	mmsBody := map[string]any{
		"to":          "+491701112223",
		"attachments": []map[string]string{{"filename": "a.jpg", "content_type": "image/jpeg", "data_base64": base64.StdEncoding.EncodeToString(imgBytes)}},
	}
	resp, raw = apiReq(http.MethodPost, "/api/v1/messages/send", mmsBody)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(raw), "mms_not_supported") {
		t.Fatalf("expected 422 mms_not_supported via API, got %d: %s", resp.StatusCode, raw)
	}
	resp, raw = uiReq(http.MethodPost, "/api/ui/messages/send", map[string]any{"to": "+491701112223", "phone_id": phoneID, "subject": "x", "body": "y"})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for MMS via UI on SMS-only phone, got %d: %s", resp.StatusCode, raw)
	}
	resp, raw = apiReq(http.MethodPost, "/api/v1/messages/send", map[string]any{"to": "+491701112223", "body": "SMS still fine", "wait": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("sms on SMS-only phone failed (%d): %s", resp.StatusCode, raw)
	}
	// Settings saved without the field (older dashboards) keep the current value.
	resp, raw = uiReq(http.MethodPut, "/api/ui/phones/"+phoneID, map[string]any{"name": "Nexus 5X (Android 6.0)", "ussd_code": "*100#"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"mms_send_enabled":false`) {
		t.Fatalf("mms setting not preserved (%d): %s", resp.StatusCode, raw)
	}
	resp, raw = uiReq(http.MethodPut, "/api/ui/phones/"+phoneID, map[string]any{"name": "Nexus 5X (Android 6.0)", "ussd_code": "*100#", "mms_send_enabled": true})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"mms_send_enabled":true`) {
		t.Fatalf("re-enable mms failed (%d): %s", resp.StatusCode, raw)
	}

	// 9. Register incoming webhook and verify HMAC signature on incoming SMS & MMS
	type receivedHook struct {
		sig  string
		ts   string
		body []byte
	}
	hookCh := make(chan receivedHook, 4)
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		hookCh <- receivedHook{
			sig:  r.Header.Get("X-CellularBox-Signature"),
			ts:   r.Header.Get("X-CellularBox-Timestamp"),
			body: b,
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer hookSrv.Close()

	whSecret := "my-webhook-signing-secret"
	resp, raw = uiReq(http.MethodPost, "/api/ui/webhooks", store.WebhookSpec{
		Name:    "Test Receiver",
		URL:     hookSrv.URL,
		Secret:  whSecret,
		Enabled: true,
		Events:  []string{"sms.received", "mms.received"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create webhook failed (%d): %s", resp.StatusCode, raw)
	}

	// Simulate two incoming SMS: one from allowed sender, one from another sender
	wsSend(map[string]any{
		"type": "sms_received",
		"uid":  "sms-uid-1",
		"from": "+491605556667",
		"body": "OTP 482910",
	})
	wsSend(map[string]any{
		"type": "sms_received",
		"uid":  "sms-uid-2",
		"from": "+491600000000",
		"body": "Private SMS not for scoped key",
	})

	// Verify webhook received event with valid HMAC signature
	select {
	case hk := <-hookCh:
		wantSig := auth.SignWebhookHMAC(whSecret, hk.ts, hk.body)
		if hk.sig != wantSig {
			t.Fatalf("webhook signature mismatch: got %q, want %q", hk.sig, wantSig)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for webhook call")
	}
	// Drain second webhook call
	select {
	case <-hookCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for second webhook call")
	}

	// 10. Simulate incoming MMS via multipart upload from phone
	var mpBuf bytes.Buffer
	mpW := multipart.NewWriter(&mpBuf)
	_ = mpW.WriteField("uid", "mms-uid-1")
	_ = mpW.WriteField("from", "+491605556667")
	_ = mpW.WriteField("subject", "Holiday")
	_ = mpW.WriteField("body", "Greetings!")
	part, _ := mpW.CreateFormFile("files", "sunset.png")
	_, _ = part.Write([]byte("PNG_BINARY_CONTENT"))
	_ = mpW.Close()

	mmsReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/phone/mms/incoming", &mpBuf)
	mmsReq.Header.Set("Content-Type", mpW.FormDataContentType())
	mmsReq.Header.Set("Authorization", "Bearer "+createPhoneResp.Token)
	mmsResp, err := http.DefaultClient.Do(mmsReq)
	if err != nil || mmsResp.StatusCode != http.StatusOK {
		t.Fatalf("phone incoming mms upload failed: %v", err)
	}
	_ = mmsResp.Body.Close()

	// 11. Fetch latest incoming messages with the scoped API key: must ONLY return the 2 messages from +491605556667!
	resp, raw = apiReq(http.MethodGet, "/api/v1/messages/incoming", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get incoming failed (%d): %s", resp.StatusCode, raw)
	}
	var incResp struct {
		Messages []store.Message `json:"messages"`
	}
	_ = json.Unmarshal(raw, &incResp)
	if len(incResp.Messages) != 2 {
		t.Fatalf("expected exactly 2 permitted incoming messages, got %d: %s", len(incResp.Messages), raw)
	}
	if strings.Contains(string(raw), "Private SMS not for scoped key") {
		t.Fatal("scoped API key leaked incoming message from disallowed sender!")
	}
	// 12. Phone streams its activity log; a re-sent batch must not create duplicates.
	logFrame := map[string]any{
		"type": "log",
		"boot": "b1",
		"entries": []map[string]any{
			{"seq": 1, "ts": time.Now().UnixMilli(), "text": "Screen off [test]"},
			{"seq": 2, "ts": time.Now().UnixMilli(), "text": "SMS -> +49151 (1 part(s))"},
		},
	}
	wsSend(logFrame)
	wsSend(logFrame)
	time.Sleep(150 * time.Millisecond)
	resp, raw = uiReq(http.MethodGet, "/api/ui/phones/"+phoneID+"/logs", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list phone logs failed (%d): %s", resp.StatusCode, raw)
	}
	var logsResp struct {
		Logs []store.PhoneLog `json:"logs"`
	}
	_ = json.Unmarshal(raw, &logsResp)
	phoneLines, serverLines := 0, 0
	for _, l := range logsResp.Logs {
		switch l.Source {
		case "phone":
			phoneLines++
		case "server":
			serverLines++
		}
	}
	if phoneLines != 2 {
		t.Fatalf("expected 2 deduplicated phone log lines, got %d: %s", phoneLines, raw)
	}
	if serverLines == 0 || !strings.Contains(string(raw), "Pushed sms") || !strings.Contains(string(raw), "Phone connected") {
		t.Fatalf("expected server-side log lines (connect, push), got: %s", raw)
	}
	// A number-restricted API key must not read the log (it lists every number).
	resp, raw = apiReq(http.MethodGet, "/api/v1/phones/"+phoneID+"/logs", nil)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("scoped key read phone logs (%d): %s", resp.StatusCode, raw)
	}
	resp, raw = uiReq(http.MethodDelete, "/api/ui/phones/"+phoneID+"/logs", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear phone logs failed (%d): %s", resp.StatusCode, raw)
	}
}

func TestPhoneKeepaliveLifecycle(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Config{
		ListenAddr:      ":0",
		DataDir:         tmp,
		DBPath:          filepath.Join(tmp, "keepalive.db"),
		MediaDir:        filepath.Join(tmp, "media"),
		MaxAttachmentMB: 10,
		SessionTTLHours: 24,
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ev := events.NewBroker()
	wh := webhooks.NewDispatcher(st, ev, cfg.MediaDir, "")
	wh.SetAllowPrivateTargets(true) // test receivers run on 127.0.0.1
	defer wh.Close()
	hub := phonehub.NewHub(st, ev, wh)
	defer hub.Close()

	srvHandler, err := api.NewServer(cfg, st, ev, wh, hub, docs.OpenAPIYAML)
	if err != nil {
		t.Fatalf("new server: %v", err)
	}
	ts := httptest.NewServer(srvHandler)
	defer ts.Close()

	jar, _ := cookiejar.New(nil)
	uiClient := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	uiReq := func(method, path string, body any) (*http.Response, []byte) {
		t.Helper()
		var rdr io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("X-Requested-With", "CellularBox")
		resp, err := uiClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		return resp, raw
	}

	resp, raw := uiReq(http.MethodPost, "/api/ui/setup", map[string]string{
		"email":    "finn@example.com",
		"name":     "Finn",
		"password": "super-secret-password",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("setup failed: %s", raw)
	}

	// Create two phones to prove individual per-phone scheduling
	resp, raw = uiReq(http.MethodPost, "/api/ui/phones", map[string]string{"name": "Prepaid SIM 1"})
	var p1Resp struct {
		Phone store.Phone `json:"phone"`
		Token string      `json:"token"`
	}
	_ = json.Unmarshal(raw, &p1Resp)

	resp, raw = uiReq(http.MethodPost, "/api/ui/phones", map[string]string{"name": "Prepaid SIM 2"})
	var p2Resp struct {
		Phone store.Phone `json:"phone"`
		Token string      `json:"token"`
	}
	_ = json.Unmarshal(raw, &p2Resp)

	// Enable 6-month (180-day) life-sign SMS ONLY on Phone 1
	resetOnActivity := false
	resp, raw = uiReq(http.MethodPut, "/api/ui/phones/"+p1Resp.Phone.ID, store.PhoneSettingsUpdate{
		Name:                     "Prepaid SIM 1",
		KeepaliveEnabled:         true,
		KeepaliveIntervalDays:    180,
		KeepaliveTo:              "+491701234567",
		KeepaliveBody:            "Life-sign from {name} ({phone})",
		KeepaliveResetOnActivity: &resetOnActivity,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update phone1 keepalive failed (%d): %s", resp.StatusCode, raw)
	}
	var updResp struct {
		Phone store.Phone `json:"phone"`
	}
	_ = json.Unmarshal(raw, &updResp)
	if !updResp.Phone.KeepaliveEnabled || updResp.Phone.KeepaliveIntervalDays != 180 || updResp.Phone.KeepaliveNextAt == "" {
		t.Fatalf("expected active 180d keepalive schedule, got: %+v", updResp.Phone)
	}

	// Connect simulated Phone 1 over WebSocket
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/phone/ws"
	wsHeaders := http.Header{}
	wsHeaders.Set("Authorization", "Bearer "+p1Resp.Token)
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, wsHeaders)
	if err != nil {
		t.Fatalf("phone1 ws dial: %v", err)
	}
	defer ws.Close()

	_ = ws.WriteJSON(map[string]any{
		"type":         "hello",
		"phone_number": "+4915111112222",
	})

	sentFrames := make(chan map[string]any, 4)
	go func() {
		for {
			var frame map[string]any
			if err := ws.ReadJSON(&frame); err != nil {
				return
			}
			if frame["type"] == "send_sms" {
				sentFrames <- frame
				_ = ws.WriteJSON(map[string]any{
					"type":       "message_status",
					"message_id": frame["message_id"],
					"status":     "sent",
				})
			}
		}
	}()

	time.Sleep(60 * time.Millisecond)

	// 1. Trigger manual life-sign SMS now and verify placeholder expansion + updated keepalive_last_sent_at
	resp, raw = uiReq(http.MethodPost, "/api/ui/phones/"+p1Resp.Phone.ID+"/keepalive", nil)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("manual keepalive failed (%d): %s", resp.StatusCode, raw)
	}
	select {
	case fr := <-sentFrames:
		if fr["to"] != "+491701234567" {
			t.Fatalf("unexpected recipient: %v", fr["to"])
		}
		if fr["body"] != "Life-sign from Prepaid SIM 1 (+4915111112222)" {
			t.Fatalf("unexpected expanded body: %v", fr["body"])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for manual keepalive SMS")
	}

	time.Sleep(60 * time.Millisecond)
	p1After, err := st.GetPhoneByIDAnyUser(context.Background(), p1Resp.Phone.ID)
	if err != nil || p1After.KeepaliveLastSentAt == "" || p1After.KeepalivePendingMsgID != "" {
		t.Fatalf("expected keepalive_last_sent_at set and pending cleared, got: %+v (err=%v)", p1After, err)
	}

	// 2. Simulate 181 days elapsed (> 6 months) and run scheduler check -> should auto-send life-sign SMS
	oldTime := time.Now().UTC().Add(-181 * 24 * time.Hour).Format(time.RFC3339Nano)
	if err := st.SetPhoneKeepaliveTimestamps(context.Background(), p1Resp.Phone.ID, oldTime, oldTime, ""); err != nil {
		t.Fatalf("backdate keepalive: %v", err)
	}
	hub.CheckKeepalives(context.Background())

	select {
	case fr := <-sentFrames:
		if fr["to"] != "+491701234567" {
			t.Fatalf("unexpected scheduled recipient: %v", fr["to"])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for scheduled 6-month keepalive SMS")
	}

	// Phone 2 must remain unaffected
	p2After, _ := st.GetPhoneByIDAnyUser(context.Background(), p2Resp.Phone.ID)
	if p2After.KeepaliveEnabled || p2After.KeepaliveLastSentAt != "" {
		t.Fatalf("expected phone 2 keepalive untouched, got: %+v", p2After)
	}
}
