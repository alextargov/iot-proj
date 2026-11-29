package certmanager

import (
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestPersistentCARequiresMatchingPair(t *testing.T) {
	if _, err := NewManager(Config{CACertFile: "/only-cert"}); err == nil {
		t.Fatal("partial CA configuration accepted")
	}
	first, err := newEphemeralManager(365)
	if err != nil {
		t.Fatal(err)
	}
	second, err := newEphemeralManager(365)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key")
	if err := os.WriteFile(certFile, []byte(first.caCertPEM), 0600); err != nil {
		t.Fatal(err)
	}
	for _, matching := range []bool{true, false} {
		key := first.caKey
		if !matching {
			key = second.caKey
		}
		encoded, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: encoded}), 0600); err != nil {
			t.Fatal(err)
		}
		_, err = NewManager(Config{CACertFile: certFile, CAKeyFile: keyFile})
		if matching && err != nil {
			t.Fatal(err)
		}
		if !matching && err == nil {
			t.Fatal("mismatched persistent CA accepted")
		}
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(first.caKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewManager(Config{CACertFile: certFile, CAKeyFile: keyFile}); err != nil {
		t.Fatal("PKCS8 ECDSA key rejected", err)
	}
}
