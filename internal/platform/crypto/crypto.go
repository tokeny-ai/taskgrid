package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/hkdf"
)

const (
	// MinMasterKeyBytes enforces TKG_MASTER_KEY >= 32 bytes (D01 §7.2 S-04).
	MinMasterKeyBytes = 32

	// DefaultStaticSalt is the domain-separation HKDF salt for global subkeys (D01 §4.3 & §6.4).
	DefaultStaticSalt = "taskgrid-salt-v1"

	// Domain-separated HKDF info labels across D01 / D05 / D08.
	InfoTokenyGatewayKey = "tkg:tokeny-gw-key:v1"
	InfoSessionCSRF      = "tkg:csrf:v1"
	InfoAuditMAC         = "tkg:audit-mac:v1"
	InfoBridgePhgAPIKey  = "tkg:bridge:phg-api-key:v1"
	InfoBridgeWebhookSec = "tkg:bridge:webhook-secret:v1"

	cipherVersionPrefix = "v1:"
	gcmNonceSize        = 12
	base62Alphabet      = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	ErrWeakMasterKey       = errors.New("crypto: master key must be at least 32 bytes")
	ErrInvalidKeyLength    = errors.New("crypto: derived key length must be between 16 and 64 bytes")
	ErrMalformedCiphertext = errors.New("crypto: malformed or unsupported v1 AEAD ciphertext")
	ErrAEADAuthFailed      = errors.New("crypto: AES-256-GCM authentication failed (wrong key or AAD mismatch)")
	ErrEmptyPlaintext      = errors.New("crypto: plaintext credential must not be empty")
	ErrEmptyPassword       = errors.New("crypto: password must not be empty")
	ErrMalformedArgon2Hash = errors.New("crypto: malformed argon2id PHC hash string")
)

// DeriveSubKey derives a cryptographic subkey of keyLen bytes via HKDF-SHA256 (RFC 5869).
func DeriveSubKey(masterKey, salt []byte, info string, keyLen int) ([]byte, error) {
	if len(masterKey) < MinMasterKeyBytes {
		return nil, ErrWeakMasterKey
	}
	if keyLen < 16 || keyLen > 64 {
		return nil, ErrInvalidKeyLength
	}
	if strings.TrimSpace(info) == "" {
		return nil, errors.New("crypto: HKDF info label must not be empty")
	}
	r := hkdf.New(sha256.New, masterKey, salt, []byte(info))
	subKey := make([]byte, keyLen)
	if _, err := io.ReadFull(r, subKey); err != nil {
		return nil, fmt.Errorf("crypto: hkdf read: %w", err)
	}
	return subKey, nil
}

// KeyRing manages HKDF-SHA256 derived subkeys and AAD-bound AES-256-GCM encryption
// without exposing the raw master key outside process memory.
type KeyRing struct {
	masterKey   []byte
	csrfSubKey  []byte
	auditMACKey []byte
}

// NewKeyRing validates masterKey (>= 32 bytes) and pre-derives hot-path CSRF and Audit MAC subkeys.
func NewKeyRing(masterKey []byte) (*KeyRing, error) {
	if len(masterKey) < MinMasterKeyBytes {
		return nil, ErrWeakMasterKey
	}
	mk := make([]byte, len(masterKey))
	copy(mk, masterKey)

	salt := []byte(DefaultStaticSalt)
	csrfKey, err := DeriveSubKey(mk, salt, InfoSessionCSRF, 32)
	if err != nil {
		return nil, err
	}
	auditKey, err := DeriveSubKey(mk, salt, InfoAuditMAC, 32)
	if err != nil {
		return nil, err
	}
	return &KeyRing{
		masterKey:   mk,
		csrfSubKey:  csrfKey,
		auditMACKey: auditKey,
	}, nil
}

// NewKeyRingFromString parses TKG_MASTER_KEY from 64+ hex chars, base64 (>=32 decoded bytes), or raw >=32-byte string.
func NewKeyRingFromString(raw string) (*KeyRing, error) {
	trimmed := strings.TrimSpace(raw)
	if len(trimmed) >= 64 && len(trimmed)%2 == 0 {
		if decoded, err := hex.DecodeString(trimmed); err == nil && len(decoded) >= MinMasterKeyBytes {
			return NewKeyRing(decoded)
		}
	}
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(decoded) >= MinMasterKeyBytes {
		return NewKeyRing(decoded)
	}
	if decoded, err := base64.RawURLEncoding.DecodeString(trimmed); err == nil && len(decoded) >= MinMasterKeyBytes {
		return NewKeyRing(decoded)
	}
	return NewKeyRing([]byte(trimmed))
}

// EncryptWithAAD derives a 32-byte AES-256 key via HKDF-SHA256(masterKey, salt, purposeInfo)
// and seals plaintext with 12-byte cryptographic random nonce + AAD, returning `"v1:<base64url>"`.
func (kr *KeyRing) EncryptWithAAD(salt []byte, purposeInfo string, aad []byte, plaintext string) (string, error) {
	if kr == nil || len(kr.masterKey) < MinMasterKeyBytes {
		return "", ErrWeakMasterKey
	}
	if plaintext == "" {
		return "", ErrEmptyPlaintext
	}
	subKey, err := DeriveSubKey(kr.masterKey, salt, purposeInfo, 32)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(subKey)
	if err != nil {
		return "", fmt.Errorf("crypto: aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("crypto: aes gcm: %w", err)
	}

	nonce := make([]byte, gcmNonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("crypto: nonce rand: %w", err)
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), aad)
	return cipherVersionPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// DecryptWithAAD verifies AAD and decrypts a `"v1:<base64>"` envelope (accepting both RawURLEncoding and RawStdEncoding).
func (kr *KeyRing) DecryptWithAAD(salt []byte, purposeInfo string, aad []byte, encoded string) (string, error) {
	if kr == nil || len(kr.masterKey) < MinMasterKeyBytes {
		return "", ErrWeakMasterKey
	}
	if !strings.HasPrefix(encoded, cipherVersionPrefix) {
		return "", ErrMalformedCiphertext
	}
	b64Payload := strings.TrimPrefix(encoded, cipherVersionPrefix)
	raw, err := decodeBase64Flexible(b64Payload)
	if err != nil {
		return "", ErrMalformedCiphertext
	}

	subKey, err := DeriveSubKey(kr.masterKey, salt, purposeInfo, 32)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(subKey)
	if err != nil {
		return "", fmt.Errorf("crypto: aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("crypto: aes gcm: %w", err)
	}

	minLen := gcmNonceSize + gcm.Overhead()
	if len(raw) <= minLen-1 {
		return "", ErrMalformedCiphertext
	}
	nonce := raw[:gcmNonceSize]
	ct := raw[gcmNonceSize:]
	plain, err := gcm.Open(nil, nonce, ct, aad)
	if err != nil {
		return "", ErrAEADAuthFailed
	}
	return string(plain), nil
}

// Encrypt encrypts a tenant-scoped record credential binding `salt=tenantID` and `aad=tenantID+":"+recordID`
// (D05 §4.3 & §6.1: protects against cross-row / cross-tenant ciphertext cut-and-paste).
func (kr *KeyRing) Encrypt(purposeInfo, tenantID, recordID, plaintext string) (string, error) {
	if tenantID == "" || recordID == "" {
		return "", errors.New("crypto: tenantID and recordID are required for AAD binding")
	}
	aad := []byte(tenantID + ":" + recordID)
	return kr.EncryptWithAAD([]byte(tenantID), purposeInfo, aad, plaintext)
}

// Decrypt decrypts a tenant-scoped record credential encrypted by Encrypt.
func (kr *KeyRing) Decrypt(purposeInfo, tenantID, recordID, encoded string) (string, error) {
	if tenantID == "" || recordID == "" {
		return "", errors.New("crypto: tenantID and recordID are required for AAD binding")
	}
	aad := []byte(tenantID + ":" + recordID)
	return kr.DecryptWithAAD([]byte(tenantID), purposeInfo, aad, encoded)
}

// EncryptTokenyKey encrypts `tk_...` per D01 §4.3 (`salt="taskgrid-salt-v1"`, `info="tkg:tokeny-gw-key:v1"`, `aad=tenantID+":"+userID+":tokeny_gw"`).
func (kr *KeyRing) EncryptTokenyKey(tenantID, userID, plainKey string) (string, error) {
	if tenantID == "" || userID == "" {
		return "", errors.New("crypto: tenantID and userID are required for Tokeny key AAD binding")
	}
	aad := []byte(tenantID + ":" + userID + ":tokeny_gw")
	return kr.EncryptWithAAD([]byte(DefaultStaticSalt), InfoTokenyGatewayKey, aad, plainKey)
}

// DecryptTokenyKey decrypts `tk_...` encrypted by EncryptTokenyKey.
func (kr *KeyRing) DecryptTokenyKey(tenantID, userID, encoded string) (string, error) {
	if tenantID == "" || userID == "" {
		return "", errors.New("crypto: tenantID and userID are required for Tokeny key AAD binding")
	}
	aad := []byte(tenantID + ":" + userID + ":tokeny_gw")
	return kr.DecryptWithAAD([]byte(DefaultStaticSalt), InfoTokenyGatewayKey, aad, encoded)
}

// DeriveSessionCSRFToken deterministically derives a stateless CSRF token bound to `(sessionID, tokenHash)` (D01 §5.2 & §6.4.2).
func (kr *KeyRing) DeriveSessionCSRFToken(sessionID, tokenHash string) string {
	return SignHMACSHA256Hex(kr.csrfSubKey, []byte(sessionID+":"+tokenHash))
}

// VerifySessionCSRFToken verifies candidateCSRF against DeriveSessionCSRFToken in constant time.
func (kr *KeyRing) VerifySessionCSRFToken(sessionID, tokenHash, candidateCSRF string) bool {
	expected := kr.DeriveSessionCSRFToken(sessionID, tokenHash)
	if len(expected) != len(candidateCSRF) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(candidateCSRF)) == 1
}

// AuditMACKey returns a defensive copy of the 32-byte `HKDF(MasterKey, "tkg:audit-mac:v1")` key (D08 §6.2).
func (kr *KeyRing) AuditMACKey() []byte {
	out := make([]byte, len(kr.auditMACKey))
	copy(out, kr.auditMACKey)
	return out
}

// --- Argon2id Password Hashing (D01 §7.2 S-11) ---

// Argon2Params configures Argon2id memory-hard password hashing.
type Argon2Params struct {
	MemoryKiB   uint32
	Iterations  uint32
	Parallelism uint8
	SaltLen     uint32
	KeyLen      uint32
}

// DefaultArgon2Params matches D01 §7.2 S-11 (`m=64MiB, t=3, p=2, salt=16B, key=32B`).
var DefaultArgon2Params = Argon2Params{
	MemoryKiB:   64 * 1024, // 65536 KiB = 64 MiB
	Iterations:  3,
	Parallelism: 2,
	SaltLen:     16,
	KeyLen:      32,
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// HashPassword hashes a plaintext password with DefaultArgon2Params in standard PHC `$argon2id$v=19$...` format.
func HashPassword(password string) (string, error) {
	return HashPasswordWithParams(password, DefaultArgon2Params)
}

// HashPasswordWithParams hashes a plaintext password with explicit Argon2Params.
func HashPasswordWithParams(password string, p Argon2Params) (string, error) {
	if password == "" {
		return "", ErrEmptyPassword
	}
	if p.MemoryKiB < 8*1024 || p.Iterations < 1 || p.Parallelism < 1 || p.SaltLen < 16 || p.KeyLen < 32 {
		return "", errors.New("crypto: argon2id parameters below minimum security floor")
	}
	salt := make([]byte, p.SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("crypto: argon2 salt rand: %w", err)
	}
	dk := argon2.IDKey([]byte(password), salt, p.Iterations, p.MemoryKiB, p.Parallelism, p.KeyLen)
	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(dk)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, p.MemoryKiB, p.Iterations, p.Parallelism, b64Salt, b64Hash), nil
}

// VerifyPassword verifies password against a `$argon2id$v=19$m=...,t=...,p=...$<salt>$<hash>` PHC string in constant time.
func VerifyPassword(password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, ErrMalformedArgon2Hash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, ErrMalformedArgon2Hash
	}
	var mem uint32
	var iter uint32
	var par uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &iter, &par); err != nil {
		return false, ErrMalformedArgon2Hash
	}
	// Guard against DoS parameter inflation in untrusted DB strings (cap 256 MiB, t<=16, p<=16).
	if mem < 1024 || mem > 256*1024 || iter < 1 || iter > 16 || par < 1 || par > 16 {
		return false, ErrMalformedArgon2Hash
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return false, ErrMalformedArgon2Hash
	}
	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expectedHash) < 16 {
		return false, ErrMalformedArgon2Hash
	}

	computed := argon2.IDKey([]byte(password), salt, iter, mem, par, uint32(len(expectedHash)))
	match := subtle.ConstantTimeCompare(computed, expectedHash) == 1
	return match, nil
}

// DummyVerifyPassword executes an equal-cost Argon2id derivation when an email does not exist,
// neutralizing timing-based account enumeration (D01 §7.2 S-11).
func DummyVerifyPassword(password string) {
	dummyOnce.Do(func() {
		dummyHash, _ = HashPassword("tkg-dummy-anti-enumeration-seed")
	})
	_, _ = VerifyPassword(password, dummyHash)
}

// --- HMAC-SHA256 Constant-Time Signing & Verification + High-Entropy Credential Generators ---

// SignHMACSHA256Hex returns the 64-character lowercase hex HMAC-SHA256 digest of message under secret.
func SignHMACSHA256Hex(secret, message []byte) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(message)
	return hex.EncodeToString(mac.Sum(nil))
}

// VerifyHMACSHA256 verifies a raw or `"sha256=<hex>"` HMAC-SHA256 signature in constant time (`hmac.Equal`).
// If valid, it also returns the normalized 64-char lowercase signatureHex for post-auth replay caching (D05 §4.3 & §5.2).
func VerifyHMACSHA256(secret, message []byte, candidateSig string) (signatureHex string, ok bool) {
	if len(secret) == 0 {
		return "", false
	}
	cleaned := strings.TrimSpace(candidateSig)
	if strings.HasPrefix(cleaned, "sha256=") {
		cleaned = strings.TrimPrefix(cleaned, "sha256=")
	} else if strings.HasPrefix(cleaned, "SHA256=") {
		cleaned = strings.TrimPrefix(cleaned, "SHA256=")
	}
	if len(cleaned) != 64 {
		return "", false
	}
	candidateBytes, err := hex.DecodeString(cleaned)
	if err != nil || len(candidateBytes) != sha256.Size {
		return "", false
	}

	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write(message)
	expectedBytes := mac.Sum(nil)
	if !hmac.Equal(expectedBytes, candidateBytes) {
		return "", false
	}
	return strings.ToLower(cleaned), true
}

// VerifyHMACSHA256Hex reports whether candidateSig is a valid HMAC-SHA256 signature for message under secret.
func VerifyHMACSHA256Hex(secret, message []byte, candidateSig string) bool {
	_, ok := VerifyHMACSHA256(secret, message, candidateSig)
	return ok
}

// SHA256Hex computes the 64-character lowercase hexadecimal SHA-256 digest of s.
func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// SHA256HexString is an alias for SHA256Hex.
func SHA256HexString(s string) string {
	return SHA256Hex(s)
}

// GeneratePrefixedCredential mints `<fullPrefix><randomLen-char-Base62>` and returns (plainText, displayPrefix, err).
func GeneratePrefixedCredential(fullPrefix string, randomLen int) (plainText, displayPrefix string, err error) {
	plainText, displayPrefix, _, err = GenerateBase62Credential(fullPrefix, randomLen)
	return plainText, displayPrefix, err
}

// RandomHex generates numBytes of cryptographic randomness encoded as `2*numBytes` lowercase hex chars.
func RandomHex(numBytes int) (string, error) {
	if numBytes <= 0 {
		return "", errors.New("crypto: numBytes must be positive")
	}
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("crypto: rand read: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// GenerateBase62Credential mints `<fullPrefix><32-char-Base62>` credentials (e.g. `tkg_key_`, `tkg_ics_`, `tkg_cfm_`)
// using unbiased rejection sampling (~190.5 bits of entropy) and returns `(plainText, prefix12, sha256Hex)`.
func GenerateBase62Credential(fullPrefix string, randomLen int) (plainText, displayPrefix, secretHash string, err error) {
	if randomLen <= 0 {
		randomLen = 32
	}
	// Largest multiple of 62 <= 256 is 248 (62 * 4); reject bytes >= 248 to eliminate modulo bias.
	const maxUnbiased = byte(248)
	out := make([]byte, 0, len(fullPrefix)+randomLen)
	out = append(out, fullPrefix...)

	var rndBuf [64]byte
	for len(out) < len(fullPrefix)+randomLen {
		if _, err := rand.Read(rndBuf[:]); err != nil {
			return "", "", "", fmt.Errorf("crypto: base62 rand: %w", err)
		}
		for _, b := range rndBuf {
			if b < maxUnbiased {
				out = append(out, base62Alphabet[b%62])
				if len(out) == len(fullPrefix)+randomLen {
					break
				}
			}
		}
	}
	plainText = string(out)
	prefLen := 12
	if len(plainText) < prefLen {
		prefLen = len(plainText)
	}
	displayPrefix = plainText[:prefLen]
	secretHash = SHA256Hex(plainText)
	return plainText, displayPrefix, secretHash, nil
}

func decodeBase64Flexible(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

var _ = strconv.Itoa
