package webui

import (
	"crypto/sha256"
	"crypto/sha512"
	"errors"
	"hash"
	"strconv"
	"strings"
)

// SHA-crypt ($5$ SHA-256 and $6$ SHA-512), as glibc's crypt(3) makes them
// for /etc/shadow, following Ulrich Drepper's published specification
// ("Unix crypt using SHA-256 and SHA-512"). Only verifying is needed here.

const cryptAlphabet = "./0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

const (
	shaRoundsDefault = 5000
	shaRoundsMin     = 1000
	shaRoundsMax     = 999999999
	shaSaltMax       = 16
)

// sha256Order and sha512Order are the byte triples of the final digest in the
// order the specification encodes them; the last entry is the short tail.
var sha256Order = [][3]int{
	{0, 10, 20}, {21, 1, 11}, {12, 22, 2}, {3, 13, 23}, {24, 4, 14},
	{15, 25, 5}, {6, 16, 26}, {27, 7, 17}, {18, 28, 8}, {9, 19, 29},
}

var sha512Order = [][3]int{
	{0, 21, 42}, {22, 43, 1}, {44, 2, 23}, {3, 24, 45}, {25, 46, 4},
	{47, 5, 26}, {6, 27, 48}, {28, 49, 7}, {50, 8, 29}, {9, 30, 51},
	{31, 52, 10}, {53, 11, 32}, {12, 33, 54}, {34, 55, 13}, {56, 14, 35},
	{15, 36, 57}, {37, 58, 16}, {59, 17, 38}, {18, 39, 60}, {40, 61, 19},
	{62, 20, 41},
}

var errBadCryptSetting = errors.New("unsupported or damaged password hash")

// shaCrypt computes the crypt(3) string for password with the settings
// (magic, rounds, salt) of setting, a full hash or only its setting part.
func shaCrypt(password, setting string) (string, error) {
	var newHash func() hash.Hash
	var magic string
	switch {
	case strings.HasPrefix(setting, "$5$"):
		newHash, magic = sha256.New, "$5$"
	case strings.HasPrefix(setting, "$6$"):
		newHash, magic = sha512.New, "$6$"
	default:
		return "", errBadCryptSetting
	}
	rest := setting[len(magic):]
	rounds, custom := shaRoundsDefault, false
	if strings.HasPrefix(rest, "rounds=") {
		end := strings.IndexByte(rest, '$')
		if end < 0 {
			return "", errBadCryptSetting
		}
		n, err := strconv.ParseUint(rest[len("rounds="):end], 10, 64)
		if err != nil {
			return "", errBadCryptSetting
		}
		switch {
		case n < shaRoundsMin:
			rounds = shaRoundsMin
		case n > shaRoundsMax:
			rounds = shaRoundsMax
		default:
			rounds = int(n)
		}
		custom = true
		rest = rest[end+1:]
	}
	salt := rest
	if i := strings.IndexByte(salt, '$'); i >= 0 {
		salt = salt[:i]
	}
	if len(salt) > shaSaltMax {
		salt = salt[:shaSaltMax]
	}
	p, s := []byte(password), []byte(salt)

	// Digest B: password, salt, password.
	h := newHash()
	h.Write(p)
	h.Write(s)
	h.Write(p)
	b := h.Sum(nil)
	size := len(b)

	// Digest A.
	h = newHash()
	h.Write(p)
	h.Write(s)
	for n := len(p); n > 0; n -= size {
		h.Write(b[:min(n, size)])
	}
	for n := len(p); n > 0; n >>= 1 {
		if n&1 != 0 {
			h.Write(b)
		} else {
			h.Write(p)
		}
	}
	a := h.Sum(nil)

	// Sequence P: the password digest repeated to the password's length.
	h = newHash()
	for range p {
		h.Write(p)
	}
	dp := h.Sum(nil)
	pSeq := make([]byte, 0, len(p))
	for n := len(p); n > 0; n -= size {
		pSeq = append(pSeq, dp[:min(n, size)]...)
	}

	// Sequence S: the salt digest repeated to the salt's length.
	h = newHash()
	for i := 0; i < 16+int(a[0]); i++ {
		h.Write(s)
	}
	ds := h.Sum(nil)
	sSeq := make([]byte, 0, len(s))
	for n := len(s); n > 0; n -= size {
		sSeq = append(sSeq, ds[:min(n, size)]...)
	}

	c := a
	for i := 0; i < rounds; i++ {
		h = newHash()
		if i&1 != 0 {
			h.Write(pSeq)
		} else {
			h.Write(c)
		}
		if i%3 != 0 {
			h.Write(sSeq)
		}
		if i%7 != 0 {
			h.Write(pSeq)
		}
		if i&1 != 0 {
			h.Write(c)
		} else {
			h.Write(pSeq)
		}
		c = h.Sum(nil)
	}

	var out strings.Builder
	out.WriteString(magic)
	if custom {
		out.WriteString("rounds=" + strconv.Itoa(rounds) + "$")
	}
	out.WriteString(salt)
	out.WriteByte('$')
	order, tail := sha512Order, 2
	if magic == "$5$" {
		order = sha256Order
	}
	for _, t := range order {
		encode24(&out, c[t[0]], c[t[1]], c[t[2]], 4)
	}
	if magic == "$5$" {
		encode24(&out, 0, c[31], c[30], 3)
	} else {
		encode24(&out, 0, 0, c[63], tail)
	}
	return out.String(), nil
}

// encode24 writes n characters of the 24-bit group b2 b1 b0, lowest six bits
// first.
func encode24(out *strings.Builder, b2, b1, b0 byte, n int) {
	w := uint32(b2)<<16 | uint32(b1)<<8 | uint32(b0)
	for ; n > 0; n-- {
		out.WriteByte(cryptAlphabet[w&0x3f])
		w >>= 6
	}
}
