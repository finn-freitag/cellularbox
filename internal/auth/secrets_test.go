package auth

import "testing"

func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !VerifyPassword("correct-horse-battery", hash) {
		t.Fatal("expected password to verify")
	}
	if VerifyPassword("wrong-password", hash) {
		t.Fatal("expected wrong password to fail")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected short password to fail")
	}
}

func TestTokens(t *testing.T) {
	plain, prefix, digest, err := NewToken("cb_pat")
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	if len(plain) < 30 || prefix == "" || digest != HashToken(plain) {
		t.Fatalf("unexpected token output: plain=%q prefix=%q digest=%q", plain, prefix, digest)
	}
}

func TestMatchesNumberScope(t *testing.T) {
	if MatchesNumberScope(ScopeNone, []string{"*"}, "+491512345678") {
		t.Fatal("ScopeNone must reject everything")
	}
	if !MatchesNumberScope(ScopeAll, nil, "+491512345678") {
		t.Fatal("ScopeAll must allow valid numbers")
	}

	patterns := []string{"+49 151 1112223", "+43*", "DHL", "GitHub*"}
	cases := []struct {
		target string
		want   bool
	}{
		{"+491511112223", true},
		{"0049-151-1112223", true},
		{"+491519999999", false},
		{"+43 664 1234567", true},
		{"dhl", true},
		{"GITHUB", true},
		{"GitHub Verify", true},
		{"PayPal", false},
	}
	for _, tc := range cases {
		got := MatchesNumberScope(ScopeAllowlist, patterns, tc.target)
		if got != tc.want {
			t.Errorf("MatchesNumberScope(%q) = %v, want %v", tc.target, got, tc.want)
		}
	}
}
