package localsetup

import (
	"bytes"
	"regexp"
	"strconv"

	"github.com/sergeymakinen/go-crypt/hash"
	s5 "github.com/sergeymakinen/go-crypt/sha256"
	s6 "github.com/sergeymakinen/go-crypt/sha512"
)

// Only a public crypt(3) prefix is sent to the app. Cap the work factor
// before any password-dependent work, even when the locator is malicious.
var saltFormat = regexp.MustCompile(`^\$([56])\$(?:rounds=([1-9][0-9]{3,5})\$)?([./a-zA-Z0-9]{8,16})\$$`)
var digestFormat = regexp.MustCompile(`^[./a-zA-Z0-9]+$`)

func parameters(prefix []byte) (byte, []byte, uint32, bool) {
	m := saltFormat.FindSubmatch(prefix)
	if m == nil {
		return 0, nil, 0, false
	}
	n := s5.ImplicitRounds
	if len(m[2]) > 0 {
		v, err := strconv.Atoi(string(m[2]))
		if err != nil || v < s5.MinRounds || v > 600000 {
			return 0, nil, 0, false
		}
		n = v
	}
	return m[1][0], m[3], uint32(n), true
}

func PrefixOf(record []byte) ([]byte, error) {
	if len(record) > 128 {
		return nil, ErrDenied
	}
	i := bytes.LastIndexByte(record, '$') + 1
	prefix, digest := record[:i], record[i:]
	alg, _, _, ok := parameters(prefix)
	if !ok || !digestFormat.Match(digest) || (alg == '5' && len(digest) != 43) || (alg == '6' && len(digest) != 86) {
		return nil, ErrDenied
	}
	// Do not retain the backing array of a system password record.
	return bytes.Clone(prefix), nil
}

func derive(password, prefix []byte) ([]byte, error) {
	if len(password) < 1 || len(password) > 256 || bytes.IndexByte(password, 0) >= 0 {
		return nil, ErrInvalid
	}
	alg, salt, n, ok := parameters(prefix)
	if !ok {
		return nil, ErrDenied
	}
	key := s5.Key
	if alg == '6' {
		key = s6.Key
	}
	b, err := key(password, salt, n)
	if err != nil {
		return nil, ErrDenied
	}
	defer clear(b)
	out := make([]byte, len(prefix)+hash.LittleEndianEncoding.EncodedLen(len(b)))
	copy(out, prefix)
	hash.LittleEndianEncoding.Encode(out[len(prefix):], b)
	return out, nil
}
