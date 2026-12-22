package httpguard

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"
	"strconv"
	"strings"
)

// Keys checks bearer tokens. Comparing SHA-256 digests in constant time hides both content and length.
type Keys struct{ digests [][32]byte }

func NewKeys(keys []string) Keys {
	k := Keys{}
	for _, key := range keys {
		k.digests = append(k.digests, sha256.Sum256([]byte(key)))
	}
	return k
}

func (k Keys) Empty() bool { return len(k.digests) == 0 }

// Match reports whether token is a configured key, returning a stable non-secret id for rate limiting.
func (k Keys) Match(token string) (id string, ok bool) {
	d := sha256.Sum256([]byte(token))
	match := -1
	for i, want := range k.digests {
		if subtle.ConstantTimeCompare(d[:], want[:]) == 1 {
			match = i
		}
	}
	if match < 0 {
		return "", false
	}
	return "key:" + strconv.Itoa(match), true
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}
