// Package enctype2 is the stream cipher SB version 1 clients ask for with
// \enctype\2 (GameSpy C Engine SDK gutil.c, upstream
// serverbrowsing/server/gutil.cpp).
package enctype2

const (
	height  = 16
	minLeaf = 1 << height
	nwords  = 16
)

// Cipher is one connection's keystream.
type Cipher struct {
	f          [256]uint32
	xs, ys, zs [height]uint32
	index      int
	x, y, z    uint32
	keydata    [nwords * 4]byte
	pos        int
}

// New keys a cipher (upstream init_crypt_key).
func New(key []byte) *Cipher {
	c := &Cipher{pos: -1}
	f := &c.f
	for j := 0; j < 4; j++ {
		for i := range f {
			f[i] = f[i]*256 + uint32(i)
		}
		index := uint32(j)
		for k := 0; k < 2; k++ {
			for i := range f {
				index += uint32(key[i%len(key)]) + f[i]
				index &= 255
				f[i], f[index] = f[index], f[i]
			}
		}
	}
	for i := range f {
		f[i] ^= uint32(i)
	}
	c.seek()
	return c
}

func rot8(x uint32) uint32  { return x<<8 | x>>24 }
func rot24(x uint32) uint32 { return x<<24 | x>>8 }

func (c *Cipher) left(x, y, z *uint32) {
	*y = rot24(*y)
	*x ^= c.f[*x&0xff]
	*y ^= c.f[*y&0xff]
	*y = rot24(*y)
	*x = rot8(*x)
	*x ^= c.f[*x&0xff]
	*y ^= c.f[*y&0xff]
	*x = rot8(*x)
	*z += *z
}

func (c *Cipher) right(x, y, z *uint32) {
	*x = ^*x
	*x = rot24(*x)
	*x ^= c.f[*x&0xff]
	*y ^= c.f[*y&0xff]
	*x = rot24(*x)
	*y = rot8(*y)
	*x ^= c.f[*x&0xff]
	*y ^= c.f[*y&0xff]
	*y = rot8(*y)
	*z += *z + 1
}

func mix(x, y, z *uint32) {
	*x += *z
	*y += *x
	*x += *y
}

// seek is upstream crypt_seek(L, 0, 0).
func (c *Cipher) seek() {
	var x, y, z uint32 = 0, 0, 1
	c.index = 0
	for i := 1 << (height - 1); i > 0; i >>= 1 {
		mix(&x, &y, &z)
		c.xs[c.index], c.ys[c.index], c.zs[c.index] = x, y, z
		c.index++
		c.left(&x, &y, &z)
	}
	c.x, c.y, c.z = x, y, z
}

func (c *Cipher) encrypt(dest *[nwords]uint32) {
	index := c.index
	x, y, z := c.x, c.y, c.z
	for d := range dest {
		for z < minLeaf {
			mix(&x, &y, &z)
			c.xs[index], c.ys[index], c.zs[index] = x, y, z
			index++
			c.left(&x, &y, &z)
		}
		dest[d] = x ^ y
		index--
		if index < 0 {
			index = 0
		}
		x, y, z = c.xs[index], c.ys[index], c.zs[index]
		c.right(&x, &y, &z)
	}
	c.index = index
	c.x, c.y, c.z = x, y, z
}

// XOR encrypts or decrypts data in place (upstream crypt_docrypt, which
// uses 63 of every 64 keystream bytes).
func (c *Cipher) XOR(data []byte) {
	for i := range data {
		if c.pos < 0 || c.pos >= len(c.keydata)-1 {
			var words [nwords]uint32
			c.encrypt(&words)
			for w, v := range words {
				c.keydata[w*4] = byte(v)
				c.keydata[w*4+1] = byte(v >> 8)
				c.keydata[w*4+2] = byte(v >> 16)
				c.keydata[w*4+3] = byte(v >> 24)
			}
			c.pos = 0
		}
		data[i] ^= c.keydata[c.pos]
		c.pos++
	}
}

// Header is the plaintext key header sent before the first encrypted byte:
// the key length XOR 0xEC, then the key XOR the game's secret key.
func Header(key []byte, secret string) []byte {
	out := make([]byte, 0, len(key)+1)
	out = append(out, byte(len(key))^0xEC)
	for i, b := range key {
		if i < len(secret) {
			b ^= secret[i]
		}
		out = append(out, b)
	}
	return out
}
