package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/finn-freitag/cellularbox/docs"
	"github.com/finn-freitag/cellularbox/internal/api"
	"github.com/finn-freitag/cellularbox/internal/config"
	"github.com/finn-freitag/cellularbox/internal/events"
	"github.com/finn-freitag/cellularbox/internal/phonehub"
	"github.com/finn-freitag/cellularbox/internal/store"
	"github.com/finn-freitag/cellularbox/internal/webhooks"
)

func TestLowBalanceAlert(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Config{
		DataDir:         tmp,
		DBPath:          filepath.Join(tmp, "balance.db"),
		MediaDir:        filepath.Join(tmp, "media"),
		MaxAttachmentMB: 10,
		SessionTTLHours: 24,
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ev := events.NewBroker()
	wh := webhooks.NewDispatcher(st, ev, cfg.MediaDir, "")
	wh.SetAllowPrivateTargets(true)
	defer wh.Close()
	hub := phonehub.NewHub(st, ev, wh)
	defer hub.Close()
	handler, err := api.NewServer(cfg, st, ev, wh, hub, docs.OpenAPIYAML)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(handler)
	defer ts.Close()

	hooks := make(chan webhooks.BalanceEventPayload, 8)
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		var p webhooks.BalanceEventPayload
		_ = json.NewDecoder(r.Body).Decode(&p)
		hooks <- p
	}))
	defer receiver.Close()

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	uiReq := func(method, path string, body any, wantStatus int, out any) {
		t.Helper()
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, ts.URL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Requested-With", "CellularBox")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != wantStatus {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, resp.StatusCode, wantStatus, raw)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatal(err)
			}
		}
	}

	uiReq(http.MethodPost, "/api/ui/setup", map[string]string{
		"email": "user@example.com", "name": "User", "password": "super-secret-password",
	}, http.StatusCreated, nil)
	var created struct {
		Phone store.Phone `json:"phone"`
		Token string      `json:"token"`
	}
	uiReq(http.MethodPost, "/api/ui/phones", map[string]string{"name": "Prepaid", "ussd_code": "*100#"}, http.StatusCreated, &created)
	phonePath := "/api/ui/phones/" + created.Phone.ID

	// The second webhook only wants messages and must stay silent (a hit would show up as an extra event).
	uiReq(http.MethodPost, "/api/ui/webhooks", store.WebhookSpec{
		Name: "balance", URL: receiver.URL, Enabled: true, Events: []string{"balance.low"},
		FromMode: "allowlist", FromNumbers: []string{"+49170*"}, // sender filter must not block balance events
	}, http.StatusCreated, nil)
	uiReq(http.MethodPost, "/api/ui/webhooks", store.WebhookSpec{Name: "sms", URL: receiver.URL, Enabled: true}, http.StatusCreated, nil)

	header := http.Header{"Authorization": {"Bearer " + created.Token}}
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/api/phone/ws", header)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()

	replies := make(chan string, 1)
	sms := make(chan map[string]any, 8)
	go func() {
		for {
			var frame map[string]any
			if ws.ReadJSON(&frame) != nil {
				return
			}
			switch frame["type"] {
			case "run_ussd":
				result := map[string]any{"type": "ussd_result", "request_id": frame["request_id"]}
				if raw := <-replies; raw == "ERROR" {
					result["error"] = "carrier error"
				} else {
					result["raw"] = raw
				}
				_ = ws.WriteJSON(result)
			case "send_sms":
				sms <- frame
			}
		}
	}()
	check := func(raw string) store.Phone {
		t.Helper()
		replies <- raw
		var res struct {
			Phone store.Phone `json:"phone"`
		}
		uiReq(http.MethodPost, phonePath+"/ussd", map[string]any{}, http.StatusOK, &res)
		return res.Phone
	}
	expectAlert := func(amount string) {
		t.Helper()
		select {
		case p := <-hooks:
			if p.Event != "balance.low" || p.Balance.Amount != amount || p.Phone.ID != created.Phone.ID {
				t.Fatalf("unexpected webhook payload: %+v", p)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no balance.low webhook")
		}
		select {
		case f := <-sms:
			if f["to"] != "+491701234567" || !strings.Contains(f["body"].(string), amount+" EUR") {
				t.Fatalf("unexpected alert SMS: %v", f)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no alert SMS")
		}
	}
	expectSilence := func() {
		t.Helper()
		select {
		case p := <-hooks:
			t.Fatalf("unexpected webhook: %+v", p)
		case f := <-sms:
			t.Fatalf("unexpected SMS: %v", f)
		case <-time.After(150 * time.Millisecond):
		}
	}
	save := func(threshold string, wantStatus int) {
		t.Helper()
		uiReq(http.MethodPut, phonePath, map[string]any{
			"name": "Prepaid", "ussd_code": "*100#",
			"balance_alert_threshold": threshold, "balance_alert_to": "+491701234567",
		}, wantStatus, nil)
	}

	check("Guthaben: 1,00 EUR") // alert is off by default
	expectSilence()
	check("Guthaben: 20,00 EUR")

	for _, bad := range []string{"abc", "-5", "0", "1.234,56"} {
		save(bad, http.StatusBadRequest)
	}
	save("5,00", http.StatusOK)
	expectSilence()

	if p := check("Guthaben: 5,00 EUR"); p.BalanceLow { // exactly the threshold is not below it
		t.Fatal("balance equal to the threshold reported as low")
	}
	expectSilence()
	if p := check("Guthaben: 4,99 EUR"); !p.BalanceLow || p.BalanceAlertSentAt == "" {
		t.Fatalf("expected low balance state, got %+v", p)
	}
	expectAlert("4.99")

	check("Guthaben: 4,50 EUR") // still low: notify only once
	check("ERROR")
	check("Service unavailable")
	expectSilence()

	// Saving without the alert fields keeps them; saving them unchanged does not notify again.
	uiReq(http.MethodPut, phonePath, map[string]any{"name": "Prepaid", "ussd_code": "*100#"}, http.StatusOK, nil)
	save("5.00", http.StatusOK)
	expectSilence()

	if p := check("Guthaben: 19,00 EUR"); p.BalanceLow || p.BalanceAlertSentAt != "" { // top-up re-arms
		t.Fatalf("expected re-armed alert, got %+v", p)
	}
	expectSilence()
	check("Guthaben: 0,80 EUR")
	expectAlert("0.80")

	save("", http.StatusOK)
	check("Guthaben: 0,10 EUR")
	expectSilence()

	save("2", http.StatusOK) // enabling while the known balance is already low notifies right away
	expectAlert("0.10")
}
