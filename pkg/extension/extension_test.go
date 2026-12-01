package extension

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var (
	secret = []byte("0123456789abcdef0123456789abcdef")
	now    = time.Unix(1_800_000_000, 0)
)

// The header is base64url(JSON) "." base64url(HMAC-SHA256(payload)), both
// without padding: an extension in any language can check it with nothing
// but a base64 decoder and an HMAC, so the test spells the wire out by hand.
func TestSignWritesTheWireFormatTheContractNames(t *testing.T) {
	h := Sign(secret, Identity{Login: "tym83", Name: "Timur", Aud: "sales", Exp: now.Unix() + 60})
	payload, sig, ok := strings.Cut(h, ".")
	if !ok || strings.Contains(sig, ".") {
		t.Fatalf("header %q is not payload.signature", h)
	}
	if strings.ContainsAny(h, "=+/") {
		t.Fatalf("header %q is not unpadded base64url", h)
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"login": "tym83", "name": "Timur", "aud": "sales", "exp": float64(now.Unix() + 60)}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("payload %s = %v, want %v", k, got[k], v)
		}
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(payload))
	if sig != base64.RawURLEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("signature is not HMAC-SHA256 of the payload text")
	}
}

func TestVerifyAcceptsWhatSignWrote(t *testing.T) {
	h := Sign(secret, Identity{Login: "tym83", Aud: "sales", Exp: now.Unix() + 60})
	id, err := Verify(secret, h, "sales", now)
	if err != nil {
		t.Fatal(err)
	}
	if id.Login != "tym83" || id.Aud != "sales" {
		t.Fatalf("identity = %+v", id)
	}
}

// Every way a header can be wrong is a refusal, and the same one: an
// extension answers 401 to all of them and need not tell them apart.
func TestVerifyRefuses(t *testing.T) {
	good := Identity{Login: "tym83", Aud: "sales", Exp: now.Unix() + 60}
	tamper := func(h string) string {
		p, s, _ := strings.Cut(h, ".")
		raw, _ := base64.RawURLEncoding.DecodeString(p)
		raw = []byte(strings.Replace(string(raw), "tym83", "admin", 1))
		return base64.RawURLEncoding.EncodeToString(raw) + "." + s
	}
	cases := map[string]string{
		"empty":                     "",
		"no dot":                    "abc",
		"three parts":               Sign(secret, good) + ".x",
		"another key":               Sign([]byte("another-key-another-key-another-k"), good),
		"payload changed":           tamper(Sign(secret, good)),
		"another audience":          Sign(secret, Identity{Login: "tym83", Aud: "billing", Exp: now.Unix() + 60}),
		"expired":                   Sign(secret, Identity{Login: "tym83", Aud: "sales", Exp: now.Unix() - 1}),
		"expiring this very second": Sign(secret, Identity{Login: "tym83", Aud: "sales", Exp: now.Unix()}),
		"nobody":                    Sign(secret, Identity{Aud: "sales", Exp: now.Unix() + 60}),
		"signature not base64":      strings.Split(Sign(secret, good), ".")[0] + ".***",
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Verify(secret, h, "sales", now); !errors.Is(err, ErrBadIdentity) {
				t.Fatalf("err = %v, want ErrBadIdentity", err)
			}
		})
	}
}

func TestNewIdentityExpiresAMinuteAhead(t *testing.T) {
	id := NewIdentity("tym83", "Timur", "sales", now)
	if id.Exp != now.Unix()+60 {
		t.Fatalf("exp = %d, want now+60", id.Exp)
	}
}

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{
		"sales": true, "s": true, "sales-2": true, "a-b-c": true,
		"": false, "Sales": false, "2sales": false, "-sales": false, "sa_les": false, "sa les": false, "sales/x": false,
	} {
		if got := ValidName(name); got != want {
			t.Errorf("ValidName(%q) = %v, want %v", name, got, want)
		}
	}
}
