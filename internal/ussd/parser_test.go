package ussd

import "testing"

func TestParseBalance(t *testing.T) {
	cases := []struct {
		raw      string
		regex    string
		wantAmt  string
		wantCurr string
	}{
		{"Ihr aktuelles Guthaben beträgt 12,45 EUR. Gültig bis 12.12.2027.", "", "12.45", "EUR"},
		{"Prepaid Guthaben: 8,50 €", "", "8.50", "EUR"},
		{"Your current account balance is $15.30.", "", "15.30", "USD"},
		{"Saldo: CHF 14.20", "", "14.20", "CHF"},
		{"Aktuelles Guthaben: 9,90", "", "9.90", ""},
		{"Custom carrier: [BAL=42,10|CUR=eur]", `BAL=([0-9,]+)\|CUR=([a-zA-Z]+)`, "42.10", "EUR"},
		{"Named regex: credits 19,95 sek left", `(?P<amount>\d+,\d{2})\s*(?P<currency>[a-zA-Z]{3})`, "19.95", "SEK"},
	}
	for _, tc := range cases {
		amt, cur := ParseBalance(tc.raw, tc.regex)
		if amt != tc.wantAmt || cur != tc.wantCurr {
			t.Errorf("ParseBalance(%q, %q) = (%q, %q), want (%q, %q)",
				tc.raw, tc.regex, amt, cur, tc.wantAmt, tc.wantCurr)
		}
	}
}
