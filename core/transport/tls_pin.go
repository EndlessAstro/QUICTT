package transport

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/EndlessAstro/QUICTT/core/protocol"
)

// GenerateSelfSignedCert creates an ECDSA P-256 certificate and returns its SHA-256 hex pin.
func GenerateSelfSignedCert() (tls.Certificate, string, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("generate ecdsa key: %w", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("generate serial: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    time.Now().Add(-1 * time.Hour),
		NotAfter:     time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("create certificate: %w", err)
	}
	sum := sha256.Sum256(derBytes)
	pin := hex.EncodeToString(sum[:])

	cert := tls.Certificate{
		Certificate: [][]byte{derBytes},
		PrivateKey:  priv,
	}
	return cert, pin, nil
}

// ServerTLSConfig returns a TLS 1.3 config for QUICTT server listeners.
func ServerTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{protocol.ALPN},
		MinVersion:   tls.VersionTLS13,
	}
}

// ClientTLSConfig builds a TLS 1.3 client config pinned strictly to certPinHex (64 hex chars).
// Uses a neutral ServerName to avoid leaking user domains over TLS SNI.
func ClientTLSConfig(certPinHex string) (*tls.Config, error) {
	expected, err := hex.DecodeString(strings.TrimSpace(certPinHex))
	if err != nil || len(expected) != 32 {
		return nil, errors.New("transport: cert_pin must be 64 hex characters")
	}
	return &tls.Config{
		ServerName:         "localhost",
		InsecureSkipVerify: true, // Verified strictly via VerifyPeerCertificate SHA-256 pin below.
		NextProtos:         []string{protocol.ALPN},
		MinVersion:         tls.VersionTLS13,
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(rawCerts) == 0 {
				return errors.New("transport: peer presented no certificate")
			}
			sum := sha256.Sum256(rawCerts[0])
			var mismatch byte
			for i := 0; i < 32; i++ {
				mismatch |= sum[i] ^ expected[i]
			}
			if mismatch != 0 {
				return errors.New("transport: server certificate pin mismatch")
			}
			return nil
		},
	}, nil
}
