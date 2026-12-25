// Package go2link encodes and verifies deterministic, signed per-recipient
// SMS tracking tokens (13 chars of base62: C(4) | R(6) | M(3)).
//
//	C = campaign id, base62, width 4
//	R = 36-bit Feistel encryption of the phone's 9 national digits, base62, width 6
//	M = truncated HMAC over C||R, base62, width 3
//
// Both the encoder (gosms) and the verifier (go2) must compute byte-identical
// tokens, so the algorithm is frozen; see testdata/vectors.json.
package go2link

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"strconv"
)

const (
	TokenLen   = 13
	LinkPrefix = "go2.ge/"
	LinkLen    = len(LinkPrefix) + TokenLen // 20

	alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

	pow62_3 = 62 * 62 * 62
	pow62_4 = pow62_3 * 62
	pow62_6 = pow62_3 * pow62_3 // 56_800_235_584

	halfBits = 18
	halfMask = 1<<halfBits - 1
	rounds   = 8

	phoneMin = 500000000
	phoneMax = 599999999
)

var (
	ErrCampaignIDRange = errors.New("go2link: campaign id out of range")
	ErrInvalidPhone    = errors.New("go2link: invalid phone")
	ErrInvalidToken    = errors.New("go2link: invalid token")
)

// Keys holds the encryption key (Feistel) and the MAC key.
type Keys struct{ Enc, MAC []byte }

var decodeTable = func() [256]int8 {
	var t [256]int8
	for i := range t {
		t[i] = -1
	}
	for i := 0; i < len(alphabet); i++ {
		t[alphabet[i]] = int8(i)
	}
	return t
}()

func encodeBase62(v uint64, width int) string {
	b := make([]byte, width)
	for i := width - 1; i >= 0; i-- {
		b[i] = alphabet[v%62]
		v /= 62
	}
	return string(b)
}

// decodeBase62 decodes s; ok is false on any non-base62 char.
func decodeBase62(s string) (uint64, bool) {
	var v uint64
	for i := 0; i < len(s); i++ {
		d := decodeTable[s[i]]
		if d < 0 {
			return 0, false
		}
		v = v*62 + uint64(d)
	}
	return v, true
}

// LooksLikeToken reports whether s has the shape of a token (length + alphabet only).
func LooksLikeToken(s string) bool {
	if len(s) != TokenLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if decodeTable[s[i]] < 0 {
			return false
		}
	}
	return true
}

func roundFn(encKey []byte, campaignID int64, i int, x uint32) uint32 {
	m := hmac.New(sha256.New, encKey)
	var buf [8 + 1 + 4]byte
	binary.BigEndian.PutUint64(buf[0:8], uint64(campaignID))
	buf[8] = byte(i)
	binary.BigEndian.PutUint32(buf[9:13], x)
	m.Write([]byte("go2link-v1"))
	m.Write(buf[:])
	return binary.BigEndian.Uint32(m.Sum(nil)[0:4]) & halfMask
}

func feistelEnc(encKey []byte, campaignID int64, v uint64) uint64 {
	l, r := uint32(v>>halfBits), uint32(v&halfMask)
	for i := 0; i < rounds; i++ {
		l, r = r, l^roundFn(encKey, campaignID, i, r)
	}
	return uint64(l)<<halfBits | uint64(r)
}

func feistelDec(encKey []byte, campaignID int64, v uint64) uint64 {
	l, r := uint32(v>>halfBits), uint32(v&halfMask)
	for i := rounds - 1; i >= 0; i-- {
		// forward round was (l,r) -> (r, l^F(r)); invert it.
		l, r = r^roundFn(encKey, campaignID, i, l), l
	}
	return uint64(l)<<halfBits | uint64(r)
}

func permute(encKey []byte, campaignID int64, v uint64) uint64 {
	for {
		v = feistelEnc(encKey, campaignID, v)
		if v < pow62_6 {
			return v
		}
	}
}

func unpermute(encKey []byte, campaignID int64, v uint64) uint64 {
	for {
		v = feistelDec(encKey, campaignID, v)
		if v < pow62_6 {
			return v
		}
	}
}

func mac(macKey []byte, cr string) string {
	m := hmac.New(sha256.New, macKey)
	m.Write([]byte("go2link-mac-v1"))
	m.Write([]byte(cr))
	return encodeBase62(binary.BigEndian.Uint64(m.Sum(nil)[0:8])%pow62_3, 3)
}

// Encode builds the 13-char token for a campaign and a gosms-normalized phone ("9955XXXXXXXX").
func Encode(k Keys, campaignID int64, phone string) (string, error) {
	if campaignID < 1 || campaignID >= pow62_4 {
		return "", ErrCampaignIDRange
	}
	if len(phone) != 12 || phone[:4] != "9955" {
		return "", ErrInvalidPhone
	}
	for i := 4; i < 12; i++ {
		if phone[i] < '0' || phone[i] > '9' {
			return "", ErrInvalidPhone
		}
	}
	p, err := strconv.ParseUint(phone[3:], 10, 64)
	if err != nil {
		return "", ErrInvalidPhone
	}
	c := encodeBase62(uint64(campaignID), 4)
	r := encodeBase62(permute(k.Enc, campaignID, p), 6)
	return c + r + mac(k.MAC, c+r), nil
}

// Verify checks the MAC and returns the campaign id and the 6-char recipient part.
func Verify(macKey []byte, token string) (int64, string, error) {
	if !LooksLikeToken(token) {
		return 0, "", ErrInvalidToken
	}
	c, r, m := token[:4], token[4:10], token[10:]
	if !hmac.Equal([]byte(m), []byte(mac(macKey, c+r))) {
		return 0, "", ErrInvalidToken
	}
	cid, _ := decodeBase62(c)
	if cid == 0 {
		return 0, "", ErrInvalidToken
	}
	return int64(cid), r, nil
}

// DecryptRecipient recovers the phone ("9955XXXXXXXX") from the R part of a verified token.
func DecryptRecipient(encKey []byte, campaignID int64, recipient string) (string, error) {
	if len(recipient) != 6 || campaignID < 1 || campaignID >= pow62_4 {
		return "", ErrInvalidToken
	}
	v, ok := decodeBase62(recipient)
	if !ok || v >= pow62_6 {
		return "", ErrInvalidToken
	}
	p := unpermute(encKey, campaignID, v)
	if p < phoneMin || p > phoneMax {
		return "", ErrInvalidToken
	}
	return "995" + strconv.FormatUint(p, 10), nil
}
