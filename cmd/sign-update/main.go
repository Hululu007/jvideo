// Command sign-update generates Ed25519 key pairs for Jvideo in-app update
// verification and signs (or verifies) SHA256SUMS.txt raw bytes.
//
// Key & signature formats (all standard Base64, leading/trailing whitespace ignored):
//   - UPDATE_SIGNING_KEY (private key): 32-byte Ed25519 seed (recommended, output by -genkey)
//     or 64-byte full Ed25519 private key.
//   - Public key (defaultUpdatePublicKey in internal/app/update_release.go): 32-byte Ed25519 public key.
//   - Signature file (SHA256SUMS.txt.sig): 64-byte Ed25519 signature over the exact raw bytes of SHA256SUMS.txt.
package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const defaultKeyEnv = "UPDATE_SIGNING_KEY"

func main() {
	if err := run(os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "sign-update: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("sign-update", flag.ContinueOnError)
	fs.SetOutput(stderr)

	genKey := fs.Bool("genkey", false, "generate a new Ed25519 key pair (prints UPDATE_SIGNING_KEY seed and public key)")
	inPath := fs.String("in", "", "path to file to sign or verify (e.g. SHA256SUMS.txt)")
	outPath := fs.String("out", "", "path to write base64 signature (default: <in>.sig)")
	keyEnv := fs.String("key-env", defaultKeyEnv, "environment variable containing base64 Ed25519 private key or 32-byte seed")
	verifySig := fs.String("verify", "", "path to base64 signature file to verify against -in")
	pubKey := fs.String("pub", "", "base64 Ed25519 public key used with -verify")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if *genKey {
		seedB64, pubB64, err := generateKeyPair(rand.Reader)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "UPDATE_SIGNING_KEY=%s\n", seedB64)
		fmt.Fprintf(stdout, "PUBLIC_KEY=%s\n", pubB64)
		fmt.Fprintln(stderr, "提示：请将 UPDATE_SIGNING_KEY 配置为 GitHub Actions Secret（切勿提交进仓库），并将 PUBLIC_KEY 填入 internal/app/update_release.go 的 defaultUpdatePublicKey。")
		return nil
	}

	if *inPath == "" {
		return errors.New("missing -in path (or pass -genkey)")
	}

	data, err := os.ReadFile(*inPath)
	if err != nil {
		return fmt.Errorf("read %s: %w", *inPath, err)
	}

	if *verifySig != "" {
		if strings.TrimSpace(*pubKey) == "" {
			return errors.New("missing -pub for -verify")
		}
		pub, err := parsePublicKey(*pubKey)
		if err != nil {
			return err
		}
		sigRaw, err := os.ReadFile(*verifySig)
		if err != nil {
			return fmt.Errorf("read signature %s: %w", *verifySig, err)
		}
		if err := verifyBytes(pub, data, string(sigRaw)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "verified: %s (%d bytes)\n", *inPath, len(data))
		return nil
	}

	rawKey := ""
	if getenv != nil {
		rawKey = getenv(*keyEnv)
	}
	if strings.TrimSpace(rawKey) == "" {
		return fmt.Errorf("environment variable %s is empty", *keyEnv)
	}
	priv, err := parsePrivateKey(rawKey)
	if err != nil {
		return err
	}

	dst := *outPath
	if dst == "" {
		dst = *inPath + ".sig"
	}
	sigContent := signBytes(priv, data)
	if err := os.WriteFile(dst, []byte(sigContent), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", dst, err)
	}
	return nil
}

func generateKeyPair(rng io.Reader) (seedB64, pubB64 string, err error) {
	pub, priv, err := ed25519.GenerateKey(rng)
	if err != nil {
		return "", "", fmt.Errorf("generate ed25519 key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(priv.Seed()),
		base64.StdEncoding.EncodeToString(pub),
		nil
}

func parsePrivateKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("decode ed25519 private key: %w", err)
	}
	switch len(raw) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	case ed25519.PrivateKeySize:
		derived := ed25519.NewKeyFromSeed(raw[:ed25519.SeedSize])
		if !bytes.Equal(derived, raw) {
			return nil, errors.New("ed25519 private key public suffix does not match seed")
		}
		return ed25519.PrivateKey(raw), nil
	default:
		return nil, fmt.Errorf("invalid ed25519 private key size %d (want %d-byte seed or %d-byte key)",
			len(raw), ed25519.SeedSize, ed25519.PrivateKeySize)
	}
}

func parsePublicKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("decode ed25519 public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid ed25519 public key size %d (want %d)", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

func signBytes(priv ed25519.PrivateKey, data []byte) string {
	sig := ed25519.Sign(priv, data)
	return base64.StdEncoding.EncodeToString(sig) + "\n"
}

func verifyBytes(pub ed25519.PublicKey, data []byte, sigText string) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigText))
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return fmt.Errorf("invalid signature size %d (want %d)", len(sig), ed25519.SignatureSize)
	}
	if !ed25519.Verify(pub, data, sig) {
		return errors.New("ed25519 signature verification failed")
	}
	return nil
}
