// Package contentaddress owns the one grammar for a canonical SHA-256 content
// address used by the queue ledger exporter and the object store.
//
// A canonical address is exactly 64 lowercase hexadecimal characters. Uppercase
// hex and prefixed/suffixed spellings are rejected rather than normalized, so
// one digest has exactly one address and a store cannot grow two entries for
// the same bytes.
package contentaddress

// SHA256HexLen is the length of a canonical SHA-256 content address: the full
// digest, hex encoded, lowercase.
const SHA256HexLen = 64

// IsCanonical reports whether value is a canonical content address.
func IsCanonical(value string) bool {
	if len(value) != SHA256HexLen {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
