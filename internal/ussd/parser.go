package ussd

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// Number followed by currency symbol or ISO code, e.g. "12,45 EUR", "12.45 €", "0,00€", "25.00 USD"
	reAmountThenCurrency = regexp.MustCompile(`(?i)(?:^|[^\d])(\d{1,6}(?:[.,]\d{1,2})?)\s*(EUR|USD|GBP|CHF|PLN|CZK|SEK|NOK|DKK|CAD|AUD|€|\$|£)(?:$|[^\p{L}\d])`)
	// Currency symbol or ISO code followed by number, e.g. "€ 12,45", "$15.30.", "EUR 9.99", "CHF 14.20"
	reCurrencyThenAmount = regexp.MustCompile(`(?i)(?:^|[^\p{L}\d])(EUR|USD|GBP|CHF|PLN|CZK|SEK|NOK|DKK|CAD|AUD|€|\$|£)\s*(\d{1,6}(?:[.,]\d{1,2})?)(?:$|[^\d])`)
	// Fallback decimal number near balance keywords (Guthaben, Balance, Credit, Saldo, Kontostand)
	reKeywordBalance = regexp.MustCompile(`(?i)(?:guthaben|balance|credit|saldo|kontostand)[^0-9]{0,25}(\d{1,6}[.,]\d{2})`)
)

// ParseBalance extracts a prepaid balance amount (normalized with '.' decimal separator)
// and currency from a carrier USSD response string. If customRegex is non-empty, it is
// tried first (supporting named groups (?P<amount>...) / (?P<currency>...) or positional
// groups $1 = amount, $2 = currency).
func ParseBalance(raw string, customRegex string) (amount string, currency string) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", ""
	}

	if r := strings.TrimSpace(customRegex); r != "" {
		if re, err := regexp.Compile(r); err == nil {
			if m := re.FindStringSubmatch(text); len(m) > 0 {
				amtIdx := re.SubexpIndex("amount")
				curIdx := re.SubexpIndex("currency")
				if amtIdx > 0 && amtIdx < len(m) {
					amount = normalizeDecimal(m[amtIdx])
				} else if len(m) > 1 {
					amount = normalizeDecimal(m[1])
				}
				if curIdx > 0 && curIdx < len(m) {
					currency = normalizeCurrency(m[curIdx])
				} else if len(m) > 2 {
					currency = normalizeCurrency(m[2])
				}
				if amount != "" {
					return amount, currency
				}
			}
		}
	}

	if m := reAmountThenCurrency.FindStringSubmatch(text); len(m) == 3 {
		return normalizeDecimal(m[1]), normalizeCurrency(m[2])
	}
	if m := reCurrencyThenAmount.FindStringSubmatch(text); len(m) == 3 {
		return normalizeDecimal(m[2]), normalizeCurrency(m[1])
	}
	if m := reKeywordBalance.FindStringSubmatch(text); len(m) == 2 {
		return normalizeDecimal(m[1]), ""
	}
	return "", ""
}

// FormatBalance formats parsed amount and currency into a human-friendly display label.
func FormatBalance(amount, currency string) string {
	amount = strings.TrimSpace(amount)
	currency = strings.TrimSpace(currency)
	if amount == "" {
		return ""
	}
	if currency == "" {
		return amount
	}
	return amount + " " + currency
}

var reThreshold = regexp.MustCompile(`^\d{1,6}(?:[.,]\d{1,2})?$`)

// NormalizeThreshold validates a user-entered amount such as "5" or "2,50" and returns it with
// '.' as decimal separator. Zero and malformed amounts are rejected.
func NormalizeThreshold(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if !reThreshold.MatchString(s) {
		return "", false
	}
	s = normalizeDecimal(s)
	v, err := strconv.ParseFloat(s, 64)
	return s, err == nil && v > 0
}

// IsBelow reports whether amount is strictly less than threshold. It is false if either is not a number.
func IsBelow(amount, threshold string) bool {
	a, errA := strconv.ParseFloat(amount, 64)
	t, errT := strconv.ParseFloat(threshold, 64)
	return errA == nil && errT == nil && a < t
}

func normalizeDecimal(s string) string {
	s = strings.TrimSpace(s)
	return strings.ReplaceAll(s, ",", ".")
}

func normalizeCurrency(c string) string {
	c = strings.TrimSpace(c)
	switch c {
	case "€":
		return "EUR"
	case "$":
		return "USD"
	case "£":
		return "GBP"
	default:
		return strings.ToUpper(c)
	}
}
