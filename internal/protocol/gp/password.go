package gp

// gslame is GameSpy's 31-bit Park-Miller step, in 32-bit wrapping arithmetic
// as upstream's gamespy.cpp.
func gslame(num int32) int32 {
	c := (num >> 16) & 0xffff
	a := num & 0xffff
	c *= 0x41a7
	a *= 0x41a7
	a += (c & 0x7fff) << 16
	if a < 0 {
		a &= 0x7fffffff
		a++
	}
	a += c >> 15
	if a < 0 {
		a &= 0x7fffffff
		a++
	}
	return a
}

// PassEnc XORs b with GameSpy's "gspy" keystream in place (gspassenc); it is
// its own inverse.
func PassEnc(b []byte) {
	num := int32(0x79707367 & 0x7fffffff)
	for i := range b {
		num = gslame(num)
		b[i] ^= byte(num % 0xff)
	}
}

const b64Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789[]"

var b64Decode = func() [128]byte {
	var t [128]byte
	for i := range len(b64Alphabet) {
		t[b64Alphabet[i]] = byte(i)
	}
	t['+'], t['/'] = 62, 63
	return t
}()

// Base64Decode decodes GameSpy's base64 ('[' ']' for 62 and 63, '_' or '='
// padding; standard '+' '/' too), skipping blanks, as upstream base64_decode.
func Base64Decode(s string) []byte {
	var out []byte
	var a, b byte
	step := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '=' || c == '_' {
			break
		}
		if c <= ' ' || c > 0x7f {
			continue
		}
		v := b64Decode[c]
		switch step & 3 {
		case 0:
			a = v
		case 1:
			b = v
			out = append(out, a<<2|b>>4)
		case 2:
			a = v
			out = append(out, (b&15)<<4|a>>2)
		case 3:
			out = append(out, (a&3)<<6|v)
		}
		step++
	}
	return out
}

// Base64Encode is GameSpy's base64 with '_' padding.
func Base64Encode(data []byte) string {
	var out []byte
	for i := 0; i < len(data); i += 3 {
		var c [3]byte
		n := copy(c[:], data[i:])
		out = append(out, b64Alphabet[c[0]>>2], b64Alphabet[(c[0]&3)<<4|c[1]>>4],
			b64Alphabet[(c[1]&15)<<2|c[2]>>6], b64Alphabet[c[2]&63])
		for j := n; j < 3; j++ {
			out[len(out)-3+j] = '_'
		}
	}
	return string(out)
}

// DecodePassword decodes a passenc/passwordenc/cdkeyenc value. Upstream reads
// the result as a C string, so it stops at the first NUL.
func DecodePassword(enc string) string {
	b := Base64Decode(enc)
	PassEnc(b)
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// EncodePassword is the client side of DecodePassword.
func EncodePassword(password string) string {
	b := []byte(password)
	PassEnc(b)
	return Base64Encode(b)
}
