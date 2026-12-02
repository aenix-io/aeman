// Package extension is the wire contract between aeman and an extension — a
// separate service aeman shows as part of itself, under its sign-in, its
// address, its header and its MCP endpoint (docs/design/extensions.md).
//
// aeman signs who the visitor is into the X-Aeman-Identity header of every
// request it forwards; an extension written in Go imports this package to
// check it, one in any other language reproduces Verify from the design
// document — it is base64url, JSON and HMAC-SHA256, nothing else.
package extension

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

// The headers aeman sets on every forwarded request, after removing any copy
// the caller sent. Every header beginning with X-Aeman- is aeman's to set:
// the incoming request loses all of them, not just these.
const (
	HeaderIdentity   = "X-Aeman-Identity"
	HeaderForgeToken = "X-Aeman-Forge-Token" //nolint:gosec // a header name, not a credential
	HeaderForge      = "X-Aeman-Forge"
	HeaderForgeHost  = "X-Aeman-Forge-Host"
	// HeaderPrefix is the prefix aeman strips from every incoming request.
	HeaderPrefix = "X-Aeman-"
)

// Lifetime is how long a signed identity is good for. One request needs
// seconds; a minute absorbs clock skew between the two hosts.
const Lifetime = 60 * time.Second

// DescriptorPath is where aeman asks an extension what it is called.
const DescriptorPath = "/.well-known/aeman-extension"

// ErrBadIdentity is every refusal Verify makes: a malformed header, a wrong
// signature, another audience, an expired or nameless identity. An extension
// answers 401 to all of them alike.
var ErrBadIdentity = errors.New("extension: bad identity")

// Identity is the payload of X-Aeman-Identity.
type Identity struct {
	// Login is the visitor's login on the board's forge.
	Login string `json:"login"`
	// Name is the visitor's display name; empty when the forge has none.
	Name string `json:"name"`
	// Exp is the end of the identity's life, in unix seconds.
	Exp int64 `json:"exp"`
	// Aud is the name of the extension the identity was signed for, so a
	// header one extension received is worth nothing at another.
	Aud string `json:"aud"`
}

// Descriptor is what an extension answers at DescriptorPath.
type Descriptor struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	// Entry is the page the header link opens, under /x/<name>/.
	Entry string `json:"entry"`
}

// Access is what an extension answers at /api/x/<name>/access for the
// visitor the identity names.
type Access struct {
	Read  bool `json:"read"`
	Write bool `json:"write"`
}

var nameRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// ValidName reports whether name may name an extension: a lowercase letter,
// then lowercase letters, digits and dashes. It is a path segment and a
// header value, so nothing else is allowed into it.
func ValidName(name string) bool { return nameRe.MatchString(name) }

// NewIdentity is the identity aeman signs for one forwarded request: login
// and name for the extension called aud, alive for Lifetime from now.
func NewIdentity(login, name, aud string, now time.Time) Identity {
	return Identity{Login: login, Name: name, Aud: aud, Exp: now.Add(Lifetime).Unix()}
}

// Sign renders id as the X-Aeman-Identity value under secret.
func Sign(secret []byte, id Identity) string {
	raw, _ := json.Marshal(id) // a struct of strings and an integer cannot fail
	payload := base64.RawURLEncoding.EncodeToString(raw)
	return payload + "." + base64.RawURLEncoding.EncodeToString(mac(secret, payload))
}

// Verify checks an X-Aeman-Identity value: the signature under secret
// (compared in constant time), the audience, the expiry against now, and a
// login present. It returns the identity it carries.
func Verify(secret []byte, header, audience string, now time.Time) (Identity, error) {
	payload, sig, ok := strings.Cut(header, ".")
	if !ok || payload == "" || strings.Contains(sig, ".") {
		return Identity{}, ErrBadIdentity
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, mac(secret, payload)) {
		return Identity{}, ErrBadIdentity
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Identity{}, ErrBadIdentity
	}
	var id Identity
	if err := json.Unmarshal(raw, &id); err != nil {
		return Identity{}, ErrBadIdentity
	}
	if id.Login == "" || id.Aud != audience || id.Exp <= now.Unix() {
		return Identity{}, ErrBadIdentity
	}
	return id, nil
}

func mac(secret []byte, payload string) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(payload))
	return m.Sum(nil)
}
