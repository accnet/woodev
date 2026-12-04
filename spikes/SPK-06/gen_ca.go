package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "usage: %s <out-dir> <domain> [extra-domains...]\n", os.Args[0])
		os.Exit(1)
	}
	outDir := os.Args[1]
	domains := os.Args[2:]
	if err := os.MkdirAll(outDir, 0o700); err != nil {
		panic(err)
	}

	// 1. Generate ECDSA P-256 Local Root CA (10 years)
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	caSerial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	now := time.Now().Add(-5 * time.Minute)
	caTmpl := &x509.Certificate{
		SerialNumber: caSerial,
		Subject: pkix.Name{
			Organization: []string{"WooDev Local Development"},
			CommonName:   "WooDev Local Root CA",
		},
		NotBefore:             now,
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLen:            0,
		MaxPathLenZero:        true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		panic(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		panic(err)
	}

	writePEM(filepath.Join(outDir, "ca.crt"), "CERTIFICATE", caDER, 0o644)
	caKeyDER, _ := x509.MarshalECPrivateKey(caKey)
	writePEM(filepath.Join(outDir, "ca.key"), "EC PRIVATE KEY", caKeyDER, 0o600)

	// 2. Issue leaf cert (397 days — strictly within browser 398-day limit)
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	leafSerial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	var sans []string
	for _, d := range domains {
		sans = append(sans, d, "*."+d)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: leafSerial,
		Subject: pkix.Name{
			Organization: []string{"WooDev Local Site"},
			CommonName:   domains[0],
		},
		NotBefore:             now,
		NotAfter:              now.Add(397 * 24 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              sans,
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		panic(err)
	}
	writePEM(filepath.Join(outDir, "site.crt"), "CERTIFICATE", leafDER, 0o644)
	leafKeyDER, _ := x509.MarshalECPrivateKey(leafKey)
	writePEM(filepath.Join(outDir, "site.key"), "EC PRIVATE KEY", leafKeyDER, 0o600)

	fmt.Printf("[OK] Generated ECDSA P-256 CA + leaf cert (SANs=%v) in %s\n", sans, outDir)
}

func writePEM(path, blockType string, data []byte, perm os.FileMode) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	if err := pem.Encode(f, &pem.Block{Type: blockType, Bytes: data}); err != nil {
		panic(err)
	}
}
