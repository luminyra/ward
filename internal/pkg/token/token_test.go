package token

import "testing"

func TestNew(t *testing.T) {
	a, da := New()
	b, _ := New()
	if a == b || len(a) != 43 {
		t.Fatalf("tokens %q and %q", a, b)
	}
	if Hash(a) != da || Hash(b) == da {
		t.Fatal("the digest does not identify the token")
	}
}
