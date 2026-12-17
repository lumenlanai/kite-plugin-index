package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type signature struct {
	KeyID string `json:"keyId"`
	Sig   string `json:"sig"`
}

func readSigned(root, path, signaturePath string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	envelope, err := readJSON[signature](signaturePath)
	if err != nil {
		return nil, err
	}
	key, err := publicKey(root, envelope.KeyID)
	if err != nil {
		return nil, err
	}
	sig, err := base64.StdEncoding.DecodeString(envelope.Sig)
	if err != nil || !ed25519.Verify(key, data, sig) {
		return nil, fmt.Errorf("%s: invalid Ed25519 signature", signaturePath)
	}
	return data, nil
}

func publicKey(root, keyID string) (ed25519.PublicKey, error) {
	if !filepath.IsLocal(keyID) || filepath.Base(keyID) != keyID || keyID == "." ||
		strings.ContainsAny(keyID, "/\\") {
		return nil, fmt.Errorf("invalid keyId")
	}
	path := filepath.Join(root, "keys", keyID+".json")
	key, err := readJSON[struct {
		KeyID     string `json:"keyId"`
		PublicKey string `json:"publicKey"`
	}](path)
	if os.IsNotExist(err) {
		return nil, fmt.Errorf("unknown keyId %q", keyID)
	}
	if err != nil {
		return nil, err
	}
	decoded, err := base64.StdEncoding.DecodeString(key.PublicKey)
	if err != nil || len(decoded) != ed25519.PublicKeySize || key.KeyID != keyID {
		return nil, fmt.Errorf("%s: invalid Ed25519 public key or mismatched keyId", path)
	}
	return ed25519.PublicKey(decoded), nil
}

func signIndex(root, out string) error {
	keyID := os.Getenv("PLUGIN_SIGNING_KEY_ID")
	public, err := publicKey(root, keyID)
	if err != nil {
		return err
	}
	block, rest := pem.Decode([]byte(os.Getenv("PLUGIN_SIGNING_KEY")))
	if block == nil || block.Type != "PRIVATE KEY" || strings.TrimSpace(string(rest)) != "" {
		return fmt.Errorf("PLUGIN_SIGNING_KEY must contain one PKCS#8 PEM block")
	}
	defer clear(block.Bytes)
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return fmt.Errorf("PLUGIN_SIGNING_KEY contains an invalid PKCS#8 key")
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return fmt.Errorf("PLUGIN_SIGNING_KEY must be an Ed25519 key")
	}
	defer clear(key)
	if !key.Public().(ed25519.PublicKey).Equal(public) {
		return fmt.Errorf("PLUGIN_SIGNING_KEY does not match public key for keyId %q", keyID)
	}

	path := filepath.Join(root, "index.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	releases, _, err := loadSources(root)
	if err != nil {
		return err
	}
	writeSignature := func(target string, body []byte) error {
		envelope := signature{KeyID: keyID, Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(key, body))}
		return writeJSON(target, envelope)
	}
	for _, release := range releases {
		dir := release.outputDir(out)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
		if err := writeSignature(filepath.Join(dir, "release.json.sig"), release.JSON); err != nil {
			return err
		}
	}
	return writeSignature(path+".sig", data)
}
