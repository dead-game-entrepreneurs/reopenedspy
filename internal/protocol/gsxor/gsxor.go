// Package gsxor is GameSpy's repeating-key XOR obfuscation. The CD key
// service encodes every datagram with the key "gamespy" (upstream
// core/OS/gamespy/gamespy.cpp gamespyxor); gstats uses its own variant with
// \final\ framing (internal/protocol/gstats).
package gsxor

// GameSpy is the CD key service's key.
const GameSpy = "gamespy"

// XOR applies key cyclically to b in place, from the key's first byte. It is
// its own inverse.
func XOR(b []byte, key string) {
	if key == "" {
		return
	}
	for i := range b {
		b[i] ^= key[i%len(key)]
	}
}

// Encode returns a copy of s XORed with key.
func Encode(s, key string) []byte {
	b := []byte(s)
	XOR(b, key)
	return b
}
