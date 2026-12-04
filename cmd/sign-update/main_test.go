package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSignUpdateGenKeyAndRoundTrip(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if err := run([]string{"-genkey"}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("-genkey failed: %v", err)
	}

	var seedB64, pubB64 string
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if v, ok := strings.CutPrefix(line, "UPDATE_SIGNING_KEY="); ok {
			seedB64 = v
		}
		if v, ok := strings.CutPrefix(line, "PUBLIC_KEY="); ok {
			pubB64 = v
		}
	}
	if seedB64 == "" || pubB64 == "" {
		t.Fatalf("unexpected -genkey output: %q", stdout.String())
	}

	dir := t.TempDir()
	sumsPath := filepath.Join(dir, "SHA256SUMS.txt")
	sigPath := filepath.Join(dir, "SHA256SUMS.txt.sig")
	payload := []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef  jvideo-setup-0.4.0-amd64.exe\n")
	if err := os.WriteFile(sumsPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	env := func(k string) string {
		if k == defaultKeyEnv {
			return "  " + seedB64 + "\n"
		}
		return ""
	}
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"-in", sumsPath}, env, &stdout, &stderr); err != nil {
		t.Fatalf("sign failed: %v", err)
	}

	sigBytes, err := os.ReadFile(sigPath)
	if err != nil {
		t.Fatalf("read generated sig: %v", err)
	}
	if !strings.HasSuffix(string(sigBytes), "\n") {
		t.Fatalf("expected trailing newline in sig file: %q", string(sigBytes))
	}

	// Verify succeeds with generated public key.
	stdout.Reset()
	stderr.Reset()
	if err := run([]string{"-in", sumsPath, "-verify", sigPath, "-pub", pubB64}, nil, &stdout, &stderr); err != nil {
		t.Fatalf("verify failed: %v", err)
	}

	// Tampered SHA256SUMS.txt must fail verification.
	tampered := filepath.Join(dir, "SHA256SUMS.tampered.txt")
	if err := os.WriteFile(tampered, append(bytes.Clone(payload), ' '), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-in", tampered, "-verify", sigPath, "-pub", pubB64}, nil, &stdout, &stderr); err == nil {
		t.Fatal("expected verification failure for tampered payload")
	}

	// Wrong public key must fail verification.
	_, otherPubB64, err := generateKeyPair(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-in", sumsPath, "-verify", sigPath, "-pub", otherPubB64}, nil, &stdout, &stderr); err == nil {
		t.Fatal("expected verification failure for wrong public key")
	}
}

func TestSignUpdatePrivateKeyFormatsAndErrors(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("sample checksums\n")

	// Both 32-byte seed and 64-byte full private key must produce the same signature.
	fromSeed, err := parsePrivateKey(base64.StdEncoding.EncodeToString(priv.Seed()))
	if err != nil {
		t.Fatalf("parse 32-byte seed: %v", err)
	}
	fromFull, err := parsePrivateKey(base64.StdEncoding.EncodeToString(priv))
	if err != nil {
		t.Fatalf("parse 64-byte key: %v", err)
	}
	sig1 := signBytes(fromSeed, data)
	sig2 := signBytes(fromFull, data)
	if sig1 != sig2 {
		t.Fatalf("seed and full private key produced different signatures")
	}
	if err := verifyBytes(pub, data, sig1); err != nil {
		t.Fatalf("verifyBytes: %v", err)
	}

	// Reject corrupt 64-byte key whose public half does not match its seed.
	corruptFull := bytes.Clone(priv)
	corruptFull[len(corruptFull)-1] ^= 0xff
	if _, err := parsePrivateKey(base64.StdEncoding.EncodeToString(corruptFull)); err == nil {
		t.Fatal("expected error for mismatched 64-byte private key")
	}

	// Reject wrong length and invalid base64.
	if _, err := parsePrivateKey(base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatal("expected error for short private key")
	}
	if _, err := parsePrivateKey("!!!not-base64!!!"); err == nil {
		t.Fatal("expected error for invalid base64 private key")
	}

	// Missing env var must fail cleanly.
	dir := t.TempDir()
	in := filepath.Join(dir, "SHA256SUMS.txt")
	if err := os.WriteFile(in, data, 0o644); err != nil {
		t.Fatal(err)
	}
	var out, errBuf bytes.Buffer
	if err := run([]string{"-in", in}, func(string) string { return "" }, &out, &errBuf); err == nil {
		t.Fatal("expected error when UPDATE_SIGNING_KEY is empty")
	}
}
