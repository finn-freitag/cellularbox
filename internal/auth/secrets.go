package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/crypto/argon2"
)

const (
	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024
	argonThreads uint8  = 2
	argonKeyLen  uint32 = 32
	saltLen             = 16
)

// HashPassword hashes a plaintext password using Argon2id in PHC string format.
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password must be at least 8 characters")
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	hash := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, b64Salt, b64Hash), nil
}

// VerifyPassword verifies a plaintext password against a PHC Argon2id hash.
func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var mem, timeCost uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &timeCost, &threads); err != nil {
		return false
	}
	if mem == 0 || timeCost == 0 || threads == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, timeCost, mem, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// NewToken generates a random prefixed token (e.g. cb_pat_..., cb_key_...), returning
// the full plaintext secret, a short non-sensitive display prefix, and its SHA-256 hex digest.
func NewToken(prefix string) (plain string, displayPrefix string, sha256Hex string, err error) {
	buf := make([]byte, 28)
	if _, err := rand.Read(buf); err != nil {
		return "", "", "", fmt.Errorf("generate token: %w", err)
	}
	secret := base64.RawURLEncoding.EncodeToString(buf)
	plain = prefix + "_" + secret
	if len(plain) > len(prefix)+9 {
		displayPrefix = plain[:len(prefix)+9]
	} else {
		displayPrefix = plain
	}
	sha256Hex = HashToken(plain)
	return plain, displayPrefix, sha256Hex, nil
}

// NewID generates a URL-safe compact identifier with the given prefix (e.g. "phn_...").
func NewID(prefix string) string {
	buf := make([]byte, 12)
	_, _ = rand.Read(buf)
	return prefix + "_" + hex.EncodeToString(buf)
}

// HashToken returns the lowercase SHA-256 hex digest of a token.
func HashToken(plain string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(plain)))
	return hex.EncodeToString(sum[:])
}

// SignWebhookHMAC computes `sha256=<hex>` over `<timestamp>.<body>` using secret.
func SignWebhookHMAC(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// NormalizeAddress normalizes a phone number (e.g. "+49 (151) 123-456" -> "+49151123456",
// "0049151..." -> "+49151...") while preserving alphanumeric sender IDs (e.g. "DHL", "GitHub")
// in uppercase trimmed form.
func NormalizeAddress(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	hasAlpha := false
	for _, r := range s {
		if unicode.IsLetter(r) {
			hasAlpha = true
			break
		}
	}
	if hasAlpha {
		return strings.ToUpper(strings.Join(strings.Fields(s), " "))
	}

	var b strings.Builder
	for i, r := range s {
		if r == '+' && b.Len() == 0 && i == 0 {
			b.WriteRune('+')
		} else if r >= '0' && r <= '9' {
			b.WriteRune(r)
		} else if r == '*' && i == len(s)-1 {
			b.WriteRune('*')
		}
	}
	out := b.String()
	if strings.HasPrefix(out, "00") && len(out) > 4 {
		out = "+" + out[2:]
	}
	return out
}

const (
	ScopeNone      = "none"
	ScopeAll       = "all"
	ScopeAllowlist = "allowlist"
)

// ValidateScopeMode checks whether mode is one of none, all, allowlist.
func ValidateScopeMode(mode string) bool {
	return mode == ScopeNone || mode == ScopeAll || mode == ScopeAllowlist
}

// MatchesNumberScope checks if target phone number or sender ID is permitted by mode & patterns.
// Patterns support:
//   - "*" (matches everything)
//   - trailing "*" prefix wildcard (e.g. "+49*", "DHL*")
//   - exact normalized E.164 or alphanumeric sender match (e.g. "+491512345678", "PAYPAL")
func MatchesNumberScope(mode string, patterns []string, target string) bool {
	switch mode {
	case ScopeNone, "":
		return false
	case ScopeAll:
		return strings.TrimSpace(target) != ""
	case ScopeAllowlist:
		normTarget := NormalizeAddress(target)
		if normTarget == "" {
			return false
		}
		targetDigits := strings.TrimPrefix(normTarget, "+")
		for _, p := range patterns {
			rawP := strings.TrimSpace(p)
			if rawP == "" {
				continue
			}
			if rawP == "*" {
				return true
			}
			hasWildcard := strings.HasSuffix(rawP, "*")
			base := strings.TrimSuffix(rawP, "*")
			normBase := NormalizeAddress(base)
			if normBase == "" {
				continue
			}
			if hasWildcard {
				if strings.HasPrefix(normTarget, normBase) {
					return true
				}
				baseDigits := strings.TrimPrefix(normBase, "+")
				if baseDigits != "" && strings.HasPrefix(targetDigits, baseDigits) && isDigitsOnly(targetDigits) && isDigitsOnly(baseDigits) {
					return true
				}
			} else {
				if normTarget == normBase {
					return true
				}
				baseDigits := strings.TrimPrefix(normBase, "+")
				if len(baseDigits) >= 7 && targetDigits == baseDigits && isDigitsOnly(targetDigits) && isDigitsOnly(baseDigits) {
					return true
				}
			}
		}
		return false
	default:
		return false
	}
}

func isDigitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
