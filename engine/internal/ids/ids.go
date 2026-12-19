// Package ids generates the short random identifiers used by the API.
package ids

import "crypto/rand"

const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"

// New returns a 12 character [a-z0-9] identifier.
func New() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		// 256 % 36 bias is negligible for identifiers.
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}
