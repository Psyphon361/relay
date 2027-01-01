package federation

import (
	"strings"
	"testing"
)

func TestProofCoversEveryField(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	input := ProofInput{ViewerID: "viewer", SharerID: "sharer", Nonce: "nonce", SharerCert: "s-cert", ViewerCert: "v-cert", Address: "192.168.1.2:8080"}
	seen := map[string]string{Proof(key, input): "original"}
	check := func(name, proof string) {
		t.Helper()
		if other, ok := seen[proof]; ok {
			t.Errorf("%s has the same proof as %s", name, other)
		}
		seen[proof] = name
	}
	check("key", Proof([]byte(strings.Repeat("x", 32)), input))
	for name, change := range map[string]func(*ProofInput){
		"viewer ID":          func(p *ProofInput) { p.ViewerID = "other" },
		"sharer ID":          func(p *ProofInput) { p.SharerID = "other" },
		"nonce":              func(p *ProofInput) { p.Nonce = "other" },
		"sharer certificate": func(p *ProofInput) { p.SharerCert = "other" },
		"viewer certificate": func(p *ProofInput) { p.ViewerCert = "other" },
		"address":            func(p *ProofInput) { p.Address = "192.168.1.3:8080" },
		"moved boundary":     func(p *ProofInput) { p.ViewerID, p.SharerID = "viewers", "harer" },
	} {
		changed := input
		change(&changed)
		check(name, Proof(key, changed))
	}
}

func TestPairingCheckFormat(t *testing.T) {
	differs := false
	first := PairingCheck("000000", strings.Repeat("a", 64))
	for _, secret := range []string{"000000", "000001", "999999", "123456"} {
		check := PairingCheck(secret, strings.Repeat("a", 64))
		if gotSecret, gotCheck, ok := splitPairingCode(secret + check); !ok || gotSecret != secret || gotCheck != check {
			t.Fatalf("code %s%s does not split", secret, check)
		}
		differs = differs || check != first
	}
	if !differs {
		t.Fatal("check does not depend on the secret")
	}
	for _, code := range []string{"", "123456", "12345678901", "12345678 0", "123456789a", "１２３４"} {
		if _, _, ok := splitPairingCode(code); ok {
			t.Errorf("code accepted: %q", code)
		}
	}
}
