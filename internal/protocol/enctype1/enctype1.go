// Package enctype1 is the server-list encryption SB version 1 clients ask
// for with \enctype\1: the whole response is encrypted at once and sent
// with a 58-byte header (upstream enctype1_helper.cpp, after Luigi
// Auriemma's decoder). docs/services/sb.md describes the layout.
package enctype1

import (
	"encoding/binary"
	"errors"
	"io"
)

// HeaderLen is the size of the header before the encrypted data.
const HeaderLen = 58

// RandomLen is how many random bytes Encode reads.
const RandomLen = 4 + 16 + 13 + 1 + 18

// Encode encrypts data (modified in place) for the client whose \secure\
// challenge was validate, reading RandomLen bytes from rnd.
func Encode(validate string, data []byte, rnd io.Reader) ([]byte, error) {
	var r [RandomLen]byte
	if _, err := io.ReadFull(rnd, r[:]); err != nil {
		return nil, err
	}
	seed := r[0:4]
	if n := len(data)>>1 - 17; n >= 0 {
		var t tbuff
		encshare4(seed, &t)
		encshare1(&t, data[:n])
	}
	var scramble [16]byte
	for i := range scramble {
		scramble[i] = Table[r[4+i]]
	}
	key := func3(scramble[:])
	func2(data, &key)
	if n := len(data)>>2 - 5; n >= 0 && validate != "" {
		k := func4([]byte(validate))
		for i := 0; i < n; i++ {
			data[i] = func7e(data[i], &k)
		}
	}
	// Upstream replaces each key byte with its first index in Table.
	for i, b := range scramble {
		for j, t := range Table {
			if t == b {
				scramble[i] = byte(j)
				break
			}
		}
	}
	out := make([]byte, 0, HeaderLen+len(data))
	out = append(out, 0, 0, 0, 0, 42, 218)
	out = append(out, r[20:33]...)
	out = append(out, scramble[:]...)
	out = append(out, r[33])
	out = append(out, seed...)
	out = append(out, r[34:52]...)
	out = append(out, data...)
	binary.BigEndian.PutUint32(out, uint32(len(out)))
	return out, nil
}

// Decode decrypts a message Encode produced (the client side, for tests and
// server-list importers).
func Decode(validate string, msg []byte) ([]byte, error) {
	if len(msg) < HeaderLen {
		return nil, errors.New("enctype1: short message")
	}
	total := int(binary.BigEndian.Uint32(msg))
	if total > len(msg) {
		return nil, errors.New("enctype1: truncated message")
	}
	d4 := (msg[4] ^ 62) - 20
	d5 := (msg[5] ^ 205) - 5
	start := int(d5) + 40
	n := total - int(d4) - int(d5) - 40
	if n < 0 || start+n > len(msg) {
		return nil, errors.New("enctype1: bad header")
	}
	var scramble [16]byte
	for i := range scramble {
		scramble[i] = Table[msg[19+i]]
	}
	data := append([]byte(nil), msg[start:start+n]...)
	if m := n>>2 - 5; m >= 0 && validate != "" {
		k := func4([]byte(validate))
		for i := 0; i < m; i++ {
			data[i] = func7(data[i], &k)
		}
	}
	key := func3(scramble[:])
	func2(data, &key)
	if m := n>>1 - 17; m >= 0 {
		var t tbuff
		encshare4(msg[36:40], &t)
		encshare1(&t, data[:m])
	}
	return data, nil
}

func func2(data []byte, crypt *[258]byte) {
	n1, n2 := crypt[256], crypt[257]
	for i := range data {
		n1++
		t := crypt[n1]
		n2 += t
		crypt[n1] = crypt[n2]
		crypt[n2] = t
		t += crypt[n1]
		data[i] ^= crypt[t]
	}
	crypt[256], crypt[257] = n1, n2
}

func func3(data []byte) [258]byte {
	var buf [258]byte
	for i := 0; i < 256; i++ {
		buf[i] = byte(255 - i)
	}
	var pos byte
	for i := 0; i < 256; i++ {
		tmp := buf[i]
		pos += data[i%len(data)] + tmp
		buf[i] = buf[pos]
		buf[pos] = tmp
	}
	return buf
}

func func4(id []byte) [261]byte {
	var k [261]byte
	for i := 0; i < 256; i++ {
		k[i] = byte(i)
	}
	n1, n2 := 0, 0
	for i := 255; i >= 0; i-- {
		t1 := byte(func5(i, id, &n1, &n2, &k))
		k[i], k[t1] = k[t1], k[i]
	}
	k[256], k[257], k[258], k[259] = k[1], k[3], k[5], k[7]
	k[260] = k[n1&0xff]
	return k
}

func func5(cnt int, id []byte, n1, n2 *int, k *[261]byte) int {
	if cnt == 0 {
		return 0
	}
	mask := 1
	if cnt > 1 {
		for mask < cnt {
			mask = mask<<1 + 1
		}
	}
	i := 0
	for {
		*n1 = int(k[*n1&0xff]) + int(id[*n2])
		*n2++
		if *n2 >= len(id) {
			*n2 = 0
			*n1 += len(id)
		}
		tmp := *n1 & mask
		i++
		if i > 11 {
			tmp %= cnt
		}
		if tmp <= cnt {
			return tmp
		}
	}
}

// step is the shared state update of upstream enctype1_func7/func7e; it
// returns the keystream byte.
func step(k *[261]byte) byte {
	a := k[256]
	b := k[257]
	c := k[a]
	k[256] = a + 1
	k[257] = b + c
	a = k[260]
	b = k[257]
	b = k[b]
	c = k[a]
	k[a] = b
	a = k[259]
	b = k[257]
	a = k[a]
	k[b] = a
	a = k[256]
	b = k[259]
	a = k[a]
	k[b] = a
	a = k[256]
	k[a] = c
	b = k[258]
	a = k[c]
	c = k[259]
	b = b + a
	k[258] = b
	a = b
	c = k[c]
	b = k[257]
	b = k[b]
	a = k[a]
	c += b
	b = k[260]
	b = k[b]
	c += b
	b = k[c]
	c = k[256]
	c = k[c]
	a += c
	c = k[b]
	b = k[a]
	return c ^ b
}

func func7e(v byte, k *[261]byte) byte {
	c := step(k) ^ v
	k[260] = c
	k[259] = v
	return c
}

func func7(v byte, k *[261]byte) byte {
	c := step(k) ^ v
	k[260] = v
	k[259] = c
	return c
}

type tbuff [326]uint32

func encshare2(t *tbuff, out []uint32) {
	t2, t1, t3, t5 := t[304], t[305], t[306], t[307]
	for o := range out {
		p := int(t2) + 272
		for t5 < 65536 {
			t1 += t5
			p++
			t3 += t1
			t1 += t3
			t[p-17] = t1
			t[p-1] = t3
			t4 := t3<<24 | t3>>8
			t[p+15] = t5
			t5 <<= 1
			t2++
			t1 ^= t[t1&0xff]
			t4 ^= t[t4&0xff]
			t3 = t4<<24 | t4>>8
			t4 = t1>>24 | t1<<8
			t4 ^= t[t4&0xff]
			t3 ^= t[t3&0xff]
			t1 = t4>>24 | t4<<8
		}
		t3 ^= t1
		out[o] = t3
		t2--
		t1 = t[t2+256]
		t5 = t[t2+272]
		t1 = ^t1
		t3 = t1<<24 | t1>>8
		t3 ^= t[t3&0xff]
		t5 ^= t[t5&0xff]
		t1 = t3<<24 | t3>>8
		t4 := t5>>24 | t5<<8
		t1 ^= t[t1&0xff]
		t4 ^= t[t4&0xff]
		t3 = t4>>24 | t4<<8
		t5 = t[t2+288]<<1 + 1
	}
	t[304], t[305], t[306], t[307] = t2, t1, t3, t5
}

func encshare1(t *tbuff, data []byte) {
	var words [16]uint32
	var stream [64]byte
	refill := func() {
		encshare2(t, words[:])
		for i, w := range words {
			binary.LittleEndian.PutUint32(stream[i*4:], w)
		}
	}
	refill()
	p := 0
	for i := range data {
		if p == 63 {
			p = 0
			refill()
		}
		data[i] ^= stream[p]
		p++
	}
}

func encshare3(d *tbuff, n1, n2 uint32) {
	t2 := n1
	var t1 uint32
	t4 := uint32(1)
	d[304] = 0
	for i := uint32(32768); i != 0; i >>= 1 {
		t2 += t4
		t1 += t2
		t2 += t1
		if n2&i != 0 {
			t2 = ^t2
			t4 = t4<<1 + 1
			t3 := t2<<24 | t2>>8
			t3 ^= d[t3&0xff]
			t1 ^= d[t1&0xff]
			t2 = t3<<24 | t3>>8
			t3 = t1>>24 | t1<<8
			t2 ^= d[t2&0xff]
			t3 ^= d[t3&0xff]
			t1 = t3>>24 | t3<<8
		} else {
			d[d[304]+256] = t2
			d[d[304]+272] = t1
			d[d[304]+288] = t4
			d[304]++
			t3 := t1<<24 | t1>>8
			t2 ^= d[t2&0xff]
			t3 ^= d[t3&0xff]
			t1 = t3<<24 | t3>>8
			t3 = t2>>24 | t2<<8
			t3 ^= d[t3&0xff]
			t1 ^= d[t1&0xff]
			t2 = t3>>24 | t3<<8
			t4 <<= 1
		}
	}
	d[305], d[306], d[307], d[308] = t2, t1, t4, n1
}

func encshare4(src []byte, d *tbuff) {
	for i := 0; i < 256; i++ {
		d[i] = 0
	}
	for y := 0; y < 4; y++ {
		for i := 0; i < 256; i++ {
			d[i] = d[i]<<8 + uint32(i)
		}
		pos := byte(y)
		for x := 0; x < 2; x++ {
			for i := 0; i < 256; i++ {
				tmp := d[i]
				pos += byte(tmp) + src[i%len(src)]
				d[i] = d[pos]
				d[pos] = tmp
			}
		}
	}
	for i := 0; i < 256; i++ {
		d[i] ^= uint32(i)
	}
	encshare3(d, 0, 0)
}
