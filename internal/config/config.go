package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Config holds runtime configuration for the CellularBox dashboard.
type Config struct {
	ListenAddr       string
	DataDir          string
	DBPath           string
	MediaDir         string
	PublicURL        string
	AdminEmail       string
	AdminPassword    string
	AllowSignupInit  *bool
	MaxAttachmentMB  int64
	SessionTTLHours  int
	TrustProxyHeader bool
	// WebhookAllowPrivate allows webhook URLs that resolve to loopback/LAN/private IPs.
	WebhookAllowPrivate bool
}

// FromEnv loads dashboard configuration from environment variables with sensible defaults.
func FromEnv() (Config, error) {
	listen := envOr("CELLULARBOX_LISTEN", ":8080")
	dataDir := envOr("CELLULARBOX_DATA_DIR", "./data")
	dbPath := envOr("CELLULARBOX_DB_PATH", filepath.Join(dataDir, "cellularbox.db"))
	mediaDir := envOr("CELLULARBOX_MEDIA_DIR", filepath.Join(dataDir, "media"))
	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("CELLULARBOX_PUBLIC_URL")), "/")

	maxMB := int64(15)
	if v := strings.TrimSpace(os.Getenv("CELLULARBOX_MAX_ATTACHMENT_MB")); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 || n > 100 {
			return Config{}, fmt.Errorf("invalid CELLULARBOX_MAX_ATTACHMENT_MB %q (must be 1..100)", v)
		}
		maxMB = n
	}

	sessHours := 24 * 30 // 30 days
	if v := strings.TrimSpace(os.Getenv("CELLULARBOX_SESSION_TTL_HOURS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return Config{}, fmt.Errorf("invalid CELLULARBOX_SESSION_TTL_HOURS %q", v)
		}
		sessHours = n
	}

	var allowSignup *bool
	if v := strings.TrimSpace(os.Getenv("CELLULARBOX_ALLOW_REGISTRATION")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid CELLULARBOX_ALLOW_REGISTRATION %q", v)
		}
		allowSignup = &b
	}

	trustProxy := false
	if v := strings.TrimSpace(os.Getenv("CELLULARBOX_TRUST_PROXY")); v != "" {
		b, err := strconv.ParseBool(v)
		if err == nil {
			trustProxy = b
		}
	}

	webhookAllowPrivate := false
	if v := strings.TrimSpace(os.Getenv("CELLULARBOX_WEBHOOK_ALLOW_PRIVATE")); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid CELLULARBOX_WEBHOOK_ALLOW_PRIVATE %q", v)
		}
		webhookAllowPrivate = b
	}

	return Config{
		ListenAddr:          listen,
		DataDir:             dataDir,
		DBPath:              dbPath,
		MediaDir:            mediaDir,
		PublicURL:           publicURL,
		AdminEmail:          strings.TrimSpace(os.Getenv("CELLULARBOX_ADMIN_EMAIL")),
		AdminPassword:       os.Getenv("CELLULARBOX_ADMIN_PASSWORD"),
		AllowSignupInit:     allowSignup,
		MaxAttachmentMB:     maxMB,
		SessionTTLHours:     sessHours,
		TrustProxyHeader:    trustProxy,
		WebhookAllowPrivate: webhookAllowPrivate,
	}, nil
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
