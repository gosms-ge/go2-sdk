package go2link

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"strings"
	"testing"
)

var testKeys = Keys{Enc: []byte("test-enc-key-0001"), MAC: []byte("test-mac-key-0001")}

func randPhone(r *rand.Rand) string {
	return fmt.Sprintf("995%09d", 500000000+r.Intn(100000000))
}

func TestRoundTrip(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, cid := range []int64{1, 85835, 14776335} {
		for i := 0; i < 1000; i++ {
			phone := randPhone(r)
			tok, err := Encode(testKeys, cid, phone)
			if err != nil {
				t.Fatal(err)
			}
			if len(tok) != TokenLen {
				t.Fatalf("len %d", len(tok))
			}
			gotCID, rec, err := Verify(testKeys.MAC, tok)
			if err != nil || gotCID != cid {
				t.Fatalf("verify: %v cid=%d", err, gotCID)
			}
			got, err := DecryptRecipient(testKeys.Enc, gotCID, rec)
			if err != nil || got != phone {
				t.Fatalf("decrypt: %v got=%s want=%s", err, got, phone)
			}
		}
	}
}

func TestVectors(t *testing.T) {
	b, err := os.ReadFile("testdata/vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		CampaignID int64  `json:"campaign_id"`
		Phone      string `json:"phone"`
		Token      string `json:"token"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 5 {
		t.Fatalf("want 5 rows, got %d", len(rows))
	}
	for _, row := range rows {
		tok, err := Encode(testKeys, row.CampaignID, row.Phone)
		if err != nil || tok != row.Token {
			t.Errorf("cid=%d phone=%s got %q (%v) want %q", row.CampaignID, row.Phone, tok, err, row.Token)
		}
	}
}

func TestVerifyRejectsTamper(t *testing.T) {
	tok, err := Encode(testKeys, 85835, "995599123456")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(tok); i++ {
		for _, c := range []byte{'0', 'z'} {
			if tok[i] == c {
				continue
			}
			bad := tok[:i] + string(c) + tok[i+1:]
			if _, _, err := Verify(testKeys.MAC, bad); !errors.Is(err, ErrInvalidToken) {
				t.Errorf("pos %d -> %q: want ErrInvalidToken, got %v", i, bad, err)
			}
		}
	}
	for _, bad := range []string{"", "short", tok + "0", strings.Repeat("-", 13)} {
		if _, _, err := Verify(testKeys.MAC, bad); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%q: want ErrInvalidToken, got %v", bad, err)
		}
	}
	// wrong MAC key
	if _, _, err := Verify([]byte("other"), tok); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("wrong key accepted")
	}
}

func TestEncodeRejects(t *testing.T) {
	for _, cid := range []int64{0, 14776336, -1} {
		if _, err := Encode(testKeys, cid, "995599123456"); !errors.Is(err, ErrCampaignIDRange) {
			t.Errorf("cid %d: got %v", cid, err)
		}
	}
	for _, p := range []string{"995322123456", "5991234567", "9955991234567", "99559912345a", ""} {
		if _, err := Encode(testKeys, 1, p); !errors.Is(err, ErrInvalidPhone) {
			t.Errorf("phone %q: got %v", p, err)
		}
	}
}

func TestDecryptRecipientRejects(t *testing.T) {
	for _, rec := range []string{"", "abc", "zzzzzz", "ZZZZZZ", "00000-", "0000000"} {
		if _, err := DecryptRecipient(testKeys.Enc, 1, rec); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%q: got %v", rec, err)
		}
	}
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

func TestRecipientHidesPhone(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	bad := 0
	for i := 0; i < 100; i++ {
		p := 500000000 + r.Intn(100000000)
		if p%10 == 9 {
			p--
		}
		p1 := fmt.Sprintf("995%09d", p)
		p2 := fmt.Sprintf("995%09d", p+1)
		t1, _ := Encode(testKeys, 85835, p1)
		t2, _ := Encode(testKeys, 85835, p2)
		if commonPrefix(t1[4:10], t2[4:10]) > 2 {
			bad++
		}
	}
	if bad != 0 {
		t.Fatalf("%d pairs share >2-char R prefix", bad)
	}
}

func TestLooksLikeToken(t *testing.T) {
	for s, want := range map[string]bool{"myapp": false, "Kx3a9Bf2Q01ab": true, "Kx3a9Bf2Q01a-": false} {
		if LooksLikeToken(s) != want {
			t.Errorf("%q want %v", s, want)
		}
	}
}
