package crypto

import (
	"bytes"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
)

func TestHKDFAndKeyRingAEADWithAADBinding(t *testing.T) {
	// Reject weak master keys (< 32 bytes)
	if _, err := NewKeyRing([]byte("short-key-16byte")); !errors.Is(err, ErrWeakMasterKey) {
		t.Fatalf("expected ErrWeakMasterKey, got %v", err)
	}

	masterHex := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	kr, err := NewKeyRingFromString(masterHex)
	if err != nil {
		t.Fatalf("NewKeyRingFromString failed: %v", err)
	}

	// Domain separation check: distinct info labels yield distinct 32B subkeys
	k1, err := DeriveSubKey(kr.masterKey, []byte("tnt_1"), InfoBridgePhgAPIKey, 32)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := DeriveSubKey(kr.masterKey, []byte("tnt_1"), InfoBridgeWebhookSec, 32)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(k1, k2) {
		t.Fatal("HKDF subkeys with distinct info labels must never collide")
	}

	// Encrypt & decrypt PhaseGrid API key bound to (tenantID, connID)
	tenantA := "tnt_01je9t00000000000001"
	conn1 := "pgc_01je9y0000aabbccdde1"
	conn2 := "pgc_01je9y0000aabbccdde2"
	plainPhgKey := "phg_key_9fK3mP8xQ2vL7nR4wY6zB1cD5gH0jS3u"

	ct1, err := kr.Encrypt(InfoBridgePhgAPIKey, tenantA, conn1, plainPhgKey)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	if !strings.HasPrefix(ct1, "v1:") || strings.Contains(ct1, plainPhgKey) {
		t.Fatalf("unexpected ciphertext envelope: %q", ct1)
	}

	// Randomized nonce: encrypting same plaintext twice produces distinct ciphertexts
	ct2, err := kr.Encrypt(InfoBridgePhgAPIKey, tenantA, conn1, plainPhgKey)
	if err != nil {
		t.Fatal(err)
	}
	if ct1 == ct2 {
		t.Fatal("AES-256-GCM encryption must use fresh random 12-byte nonces")
	}

	got, err := kr.Decrypt(InfoBridgePhgAPIKey, tenantA, conn1, ct1)
	if err != nil || got != plainPhgKey {
		t.Fatalf("Decrypt = (%q, %v), want %q", got, err, plainPhgKey)
	}

	// Also verify compatibility with D05 RawStdEncoding envelope (`v1:<base64std>`)
	rawBytes, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(ct1, "v1:"))
	if err != nil {
		t.Fatal(err)
	}
	stdEnvelope := "v1:" + base64.RawStdEncoding.EncodeToString(rawBytes)
	if gotStd, err := kr.Decrypt(InfoBridgePhgAPIKey, tenantA, conn1, stdEnvelope); err != nil || gotStd != plainPhgKey {
		t.Fatalf("Decrypt RawStdEncoding envelope failed: (%q, %v)", gotStd, err)
	}

	// Adversarial X-06: Cross-row cut-and-paste attack (same tenant, different connID -> AAD mismatch!)
	if _, err := kr.Decrypt(InfoBridgePhgAPIKey, tenantA, conn2, ct1); !errors.Is(err, ErrAEADAuthFailed) {
		t.Fatalf("expected cross-row AAD mismatch ErrAEADAuthFailed, got %v", err)
	}
	// Cross-tenant cut-and-paste attack
	if _, err := kr.Decrypt(InfoBridgePhgAPIKey, "tnt_01je9t00000000000099", conn1, ct1); !errors.Is(err, ErrAEADAuthFailed) {
		t.Fatalf("expected cross-tenant AAD mismatch ErrAEADAuthFailed, got %v", err)
	}
	// Cross-purpose attack (trying to decrypt API key under webhook secret info)
	if _, err := kr.Decrypt(InfoBridgeWebhookSec, tenantA, conn1, ct1); !errors.Is(err, ErrAEADAuthFailed) {
		t.Fatalf("expected cross-purpose decryption failure, got %v", err)
	}

	// Tokeny SSO gateway key AAD binding check (D01 §4.3)
	tkEnc, err := kr.EncryptTokenyKey(tenantA, "usr_01je9v00000000000001", "tk_live_secret_1234567890")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := kr.DecryptTokenyKey(tenantA, "usr_01je9v00000000000002", tkEnc); !errors.Is(err, ErrAEADAuthFailed) {
		t.Fatalf("expected user-bound AAD rejection on Tokeny gateway key, got %v", err)
	}
	tkPlain, err := kr.DecryptTokenyKey(tenantA, "usr_01je9v00000000000001", tkEnc)
	if err != nil || tkPlain != "tk_live_secret_1234567890" {
		t.Fatalf("DecryptTokenyKey got (%q, %v)", tkPlain, err)
	}

	// Stateless CSRF token determinism & verification
	csrf := kr.DeriveSessionCSRFToken("ses_01je9t00000000000001", SHA256Hex("raw-cookie"))
	if !kr.VerifySessionCSRFToken("ses_01je9t00000000000001", SHA256Hex("raw-cookie"), csrf) {
		t.Fatal("expected valid session CSRF token to verify")
	}
	if kr.VerifySessionCSRFToken("ses_01je9t00000000000002", SHA256Hex("raw-cookie"), csrf) {
		t.Fatal("expected session-bound CSRF token to reject different sessionID")
	}
}

func TestArgon2idPasswordHashing(t *testing.T) {
	// Use lighter test params for unit speed, plus 1 round of production 64MiB DefaultArgon2Params!
	encoded, err := HashPassword("CorrectHorseBatteryStaple!2026")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$v=19$m=65536,t=3,p=2$") {
		t.Fatalf("unexpected PHC format: %s", encoded)
	}

	ok, err := VerifyPassword("CorrectHorseBatteryStaple!2026", encoded)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword valid password = (%v, %v), want (true, nil)", ok, err)
	}

	okWrong, err := VerifyPassword("WrongPassword!2026", encoded)
	if err != nil || okWrong {
		t.Fatalf("VerifyPassword wrong password = (%v, %v), want (false, nil)", okWrong, err)
	}

	if _, err := VerifyPassword("pw", "$bcrypt$invalid$hash"); !errors.Is(err, ErrMalformedArgon2Hash) {
		t.Fatalf("expected ErrMalformedArgon2Hash, got %v", err)
	}
}

func TestHMACSHA256AndBase62Credential(t *testing.T) {
	secret := []byte("whsec_phasegrid_inbound_32bytes_key!")
	payload := []byte(`1796950800.{"event":"task.status_changed","projectId":"prj_1"}`)

	sigHex := SignHMACSHA256Hex(secret, payload)
	normHex, ok := VerifyHMACSHA256(secret, payload, "sha256="+strings.ToUpper(sigHex))
	if !ok || normHex != sigHex {
		t.Fatalf("VerifyHMACSHA256 failed: ok=%v normHex=%q want=%q", ok, normHex, sigHex)
	}
	if VerifyHMACSHA256Hex(secret, []byte("tampered"), "sha256="+sigHex) {
		t.Fatal("expected tampered message to fail HMAC verification")
	}
	if VerifyHMACSHA256Hex([]byte("wrong-secret"), payload, "sha256="+sigHex) {
		t.Fatal("expected wrong secret to fail HMAC verification")
	}

	plain, prefix, hashHex, err := GenerateBase62Credential("tkg_key_", 32)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 40 || !strings.HasPrefix(plain, "tkg_key_") || len(prefix) != 12 || len(hashHex) != 64 {
		t.Fatalf("unexpected credential shape: plain=%q prefix=%q hash=%q", plain, prefix, hashHex)
	}
}

func TestComputeConfirmParamsHashDelimiterInjectionResistance(t *testing.T) {
	h1 := ComputeConfirmParamsHash("gov.offboard_transfer", "wsp_1", "wsp_1", map[string]string{
		"departingUserId": "usr_a",
		"targetUserId":    "usr_b",
	})
	// Attempt delimiter injection by embedding newline / colon in values
	h2 := ComputeConfirmParamsHash("gov.offboard_transfer", "wsp_1", "wsp_1", map[string]string{
		"departingUserId": "usr_a\n12:targetUserId\n5:usr_b",
	})
	if h1 == h2 {
		t.Fatal("length-prefixed ComputeConfirmParamsHash collided on delimiter injection attempt")
	}
	// Parameter map insertion order independence
	h3 := ComputeConfirmParamsHash("gov.offboard_transfer", "wsp_1", "wsp_1", map[string]string{
		"targetUserId":    "usr_b",
		"departingUserId": "usr_a",
	})
	if h1 != h3 {
		t.Fatalf("expected deterministic map sorting: %s != %s", h1, h3)
	}
}
