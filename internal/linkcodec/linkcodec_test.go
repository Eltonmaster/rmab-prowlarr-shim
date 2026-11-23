package linkcodec

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/url"
	"strings"
	"testing"
)

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func testCodec(t *testing.T, hydra string) *Codec {
	t.Helper()
	return New(DeriveKey("0123456789abcdef-shim-key"), mustURL(t, hydra))
}

// sign builds a correctly signed token for an arbitrary payload, bypassing
// Encode's validation (to test Decode's own checks).
func sign(key []byte, payload string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return b64.EncodeToString([]byte(payload)) + "." + b64.EncodeToString(m.Sum(nil))
}

func TestDeriveKey(t *testing.T) {
	m := hmac.New(sha256.New, []byte("some-api-key-1234"))
	m.Write([]byte("rmab-prowlarr-shim/link/v1"))
	want := m.Sum(nil)
	if got := DeriveKey("some-api-key-1234"); !hmac.Equal(got, want) {
		t.Fatalf("DeriveKey = %x, want %x", got, want)
	}
	if hmac.Equal(DeriveKey("a"), DeriveKey("b")) {
		t.Fatal("different API keys derived the same key")
	}
}

func TestRoundTrip(t *testing.T) {
	tests := []struct {
		name, hydra, link, want string
	}{
		{
			name:  "plain",
			hydra: "http://nzbhydra2:5076",
			link:  "http://nzbhydra2:5076/getnzb/api/123?apikey=secret",
			want:  "http://nzbhydra2:5076/getnzb/api/123",
		},
		{
			name:  "host from link ignored",
			hydra: "http://nzbhydra2:5076",
			link:  "https://hydra.example.com:443/getnzb/api/123?apikey=secret",
			want:  "http://nzbhydra2:5076/getnzb/api/123",
		},
		{
			name:  "base path in Hydra URL",
			hydra: "https://media.lan/nzbhydra",
			link:  "http://external.example/nzbhydra/getnzb/api/9?apikey=secret",
			want:  "https://media.lan/nzbhydra/getnzb/api/9",
		},
		{
			name:  "apikey in middle of query",
			hydra: "http://h:5076",
			link:  "http://h:5076/getnzb/api/1?a=1&apikey=secret&b=2",
			want:  "http://h:5076/getnzb/api/1?a=1&b=2",
		},
		{
			name:  "uppercase APIKEY",
			hydra: "http://h:5076",
			link:  "http://h:5076/getnzb/api/1?APIKEY=secret&x=y",
			want:  "http://h:5076/getnzb/api/1?x=y",
		},
		{
			name:  "repeated and mixed-case apikey",
			hydra: "http://h:5076",
			link:  "http://h:5076/getnzb/api/1?apikey=a&t=get&ApiKey=b&id=7&apikey",
			want:  "http://h:5076/getnzb/api/1?t=get&id=7",
		},
		{
			name:  "escaped apikey name",
			hydra: "http://h:5076",
			link:  "http://h:5076/getnzb/api/1?api%4Bey=secret&id=7",
			want:  "http://h:5076/getnzb/api/1?id=7",
		},
		{
			name:  "rest of query kept byte-for-byte",
			hydra: "http://h:5076",
			link:  "http://h:5076/api?t=get&id=a%2Fb+c&apikey=k&title=%C3%A9",
			want:  "http://h:5076/api?t=get&id=a%2Fb+c&title=%C3%A9",
		},
		{
			name:  "escaped path kept",
			hydra: "http://h:5076",
			link:  "http://h:5076/getnzb/My%20Book%2FPart?apikey=k",
			want:  "http://h:5076/getnzb/My%20Book%2FPart",
		},
		{
			name:  "fragment and userinfo dropped",
			hydra: "http://h:5076",
			link:  "http://user:pw@other/getnzb/1?apikey=k#frag",
			want:  "http://h:5076/getnzb/1",
		},
		{
			name:  "empty path",
			hydra: "http://h:5076",
			link:  "http://other?apikey=k&id=1",
			want:  "http://h:5076/?id=1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := testCodec(t, tt.hydra)
			token, err := c.Encode(tt.link)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if strings.ContainsAny(token, "+/=&?#%") {
				t.Errorf("token %q is not URL-safe", token)
			}
			payload, _, _ := strings.Cut(token, ".")
			raw, _ := base64.RawURLEncoding.DecodeString(payload)
			if strings.Contains(strings.ToLower(string(raw)), "apikey") || strings.Contains(string(raw), "secret") {
				t.Errorf("token payload %q still holds the API key", raw)
			}
			got, err := c.Decode(token)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if got.String() != tt.want {
				t.Errorf("Decode = %q, want %q", got.String(), tt.want)
			}
		})
	}
}

func TestEncodeRejects(t *testing.T) {
	c := testCodec(t, "http://h:5076")
	for _, link := range []string{
		"",
		"getnzb/1",
		"/getnzb/1",
		"ftp://h/getnzb/1",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"http:opaque",
		"http:///nohost",
		"http://h/a/../admin",
		"http://h/a/%2e%2e/admin",
		"http://h/a%5C..%5Cadmin",
		"http://h/%2Fevil.host/x",
		"http://h/a?b c",
		"http://h/a\x7f",
	} {
		if tok, err := c.Encode(link); err == nil {
			t.Errorf("Encode(%q) = %q, want error", link, tok)
		}
	}
}

func TestDecodeRejects(t *testing.T) {
	c := testCodec(t, "http://h:5076")
	good, err := c.Encode("http://h:5076/getnzb/api/1?apikey=k")
	if err != nil {
		t.Fatal(err)
	}
	payload, sig, _ := strings.Cut(good, ".")
	forgedPayload := b64.EncodeToString([]byte("/getnzb/api/2"))
	flipped := []byte(sig)
	if flipped[0] == 'A' {
		flipped[0] = 'B'
	} else {
		flipped[0] = 'A'
	}

	tests := map[string]string{
		"empty":                     "",
		"no dot":                    payload,
		"empty mac":                 payload + ".",
		"empty payload":             "." + sig,
		"two dots":                  good + ".x",
		"forged payload, old mac":   forgedPayload + "." + sig,
		"flipped mac":               payload + "." + string(flipped),
		"truncated mac":             payload + "." + sig[:len(sig)-4],
		"truncated token":           good[:len(good)/2],
		"padded base64":             payload + "=." + sig,
		"std base64 chars":          strings.ReplaceAll(payload, "", "+") + "." + sig,
		"not base64":                "!!!." + sig,
		"wrong key":                 New(DeriveKey("another-key-0123456789"), mustURL(t, "http://h:5076")).mustEncode(t, "http://h:5076/getnzb/api/1"),
		"too long":                  strings.Repeat("A", maxTokenLen+1) + "." + sig,
		"signed traversal":          sign(c.key, "/getnzb/../admin"),
		"signed encoded traversal":  sign(c.key, "/getnzb/%2E%2E/admin"),
		"signed double slash":       sign(c.key, "//evil.host/x"),
		"signed encoded slash host": sign(c.key, "/%2Fevil.host/x"),
		"signed backslash":          sign(c.key, "/\\evil.host/x"),
		"signed encoded backslash":  sign(c.key, "/a%5Cb"),
		"signed relative":           sign(c.key, "getnzb/1"),
		"signed absolute URL":       sign(c.key, "http://evil.host/x"),
		"signed empty":              sign(c.key, ""),
		"signed fragment":           sign(c.key, "/a#b"),
		"signed newline":            sign(c.key, "/a\r\nHost: evil"),
		"signed encoded newline":    sign(c.key, "/a%0d%0aHost:%20evil"),
		"signed bad escape":         sign(c.key, "/a%zz"),
	}
	for name, token := range tests {
		t.Run(name, func(t *testing.T) {
			if u, err := c.Decode(token); err != ErrInvalidToken {
				t.Errorf("Decode = %v, %v; want ErrInvalidToken", u, err)
			}
		})
	}
}

func (c *Codec) mustEncode(t *testing.T, link string) string {
	t.Helper()
	tok, err := c.Encode(link)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestDecodeHostAlwaysFromConfig(t *testing.T) {
	c := testCodec(t, "https://hydra.internal:8443/base")
	for _, payload := range []string{"/x", "/x?host=evil.host", "/@evil.host/x", "/x:80@evil.host"} {
		u, err := c.Decode(sign(c.key, payload))
		if err != nil {
			t.Fatalf("Decode(%q): %v", payload, err)
		}
		if u.Scheme != "https" || u.Host != "hydra.internal:8443" || u.User != nil {
			t.Errorf("Decode(%q) = %q, want scheme https and host hydra.internal:8443", payload, u)
		}
	}
}

func TestDecodeDoesNotAlias(t *testing.T) {
	base := mustURL(t, "http://h:5076")
	c := New(DeriveKey("0123456789abcdef"), base)
	u, err := c.Decode(c.mustEncode(t, "http://h:5076/a?b=1"))
	if err != nil {
		t.Fatal(err)
	}
	u.RawQuery += "&apikey=x"
	u.Host = "changed"
	if base.String() != "http://h:5076" {
		t.Errorf("Decode result aliases the configured Hydra URL: %q", base)
	}
}
