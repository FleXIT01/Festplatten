// Package tsatest stellt einen kleinen RFC-3161-Zeitstempeldienst für Tests bereit (nur von Tests importiert).
package tsatest

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

var (
	oidSHA256     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSignedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidTSTInfo    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}
	oidContentTyp = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	oidMsgDigest  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
	oidECDSA256   = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}
)

type messageImprint struct {
	HashAlgorithm pkix.AlgorithmIdentifier
	HashedMessage []byte
}

type request struct {
	Version        int
	MessageImprint messageImprint
	Nonce          *big.Int `asn1:"optional"`
	CertReq        bool     `asn1:"optional"`
}

type tstInfo struct {
	Version        int
	Policy         asn1.ObjectIdentifier
	MessageImprint messageImprint
	SerialNumber   *big.Int
	GenTime        time.Time `asn1:"generalized"`
	Nonce          *big.Int  `asn1:"optional"`
}

type attribute struct {
	Type   asn1.ObjectIdentifier
	Values []asn1.RawValue `asn1:"set"`
}

type issuerAndSerial struct {
	Issuer asn1.RawValue
	Serial *big.Int
}

type signerInfo struct {
	Version            int
	SID                issuerAndSerial
	DigestAlgorithm    pkix.AlgorithmIdentifier
	SignedAttrs        asn1.RawValue
	SignatureAlgorithm pkix.AlgorithmIdentifier
	Signature          []byte
}

type encap struct {
	EContentType asn1.ObjectIdentifier
	EContent     asn1.RawValue
}

type signedData struct {
	Version          int
	DigestAlgorithms []pkix.AlgorithmIdentifier `asn1:"set"`
	Encap            encap
	Certificates     asn1.RawValue
	SignerInfos      []signerInfo `asn1:"set"`
}

type contentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue
}

type statusInfo struct{ Status int }

type response struct {
	Status statusInfo
	Token  asn1.RawValue `asn1:"optional"`
}

var ekuTimeStamping, _ = asn1.Marshal([]asn1.ObjectIdentifier{{1, 3, 6, 1, 5, 5, 7, 3, 8}})

// Authority ist ein Zeitstempeldienst mit eigener Stammstelle (Root) und Dienstzertifikat.
type Authority struct {
	Root     *x509.Certificate
	Cert     *x509.Certificate
	Server   *httptest.Server
	Now      func() time.Time
	Tamper   func(tstDER []byte) []byte // verändert die TSTInfo NACH dem Signieren (Manipulationstest)
	BadNonce bool                       // antwortet mit falscher Zufallszahl
	key      *ecdsa.PrivateKey
	mu       sync.Mutex
	serial   int64
	Requests int
}

// New startet einen Dienst; Close beendet ihn.
func New() *Authority {
	rootKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rootTmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fpt Test-Stammstelle"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign}
	rootDER, _ := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	root, _ := x509.ParseCertificate(rootDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "fpt Test-Zeitstempel"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		// RFC 3161 2.3: genau ein Verwendungszweck „timeStamping“, als kritische Erweiterung
		ExtraExtensions: []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 37}, Critical: true, Value: ekuTimeStamping}}}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, root, &key.PublicKey, rootKey)
	c, _ := x509.ParseCertificate(der)
	a := &Authority{Root: root, Cert: c, key: key, Now: time.Now}
	a.Server = httptest.NewServer(http.HandlerFunc(a.serve))
	return a
}

// URL des Dienstes.
func (a *Authority) URL() string { return a.Server.URL }

// Close beendet den Dienst.
func (a *Authority) Close() { a.Server.Close() }

// Roots enthält nur die Stammstelle dieses Dienstes.
func (a *Authority) Roots() *x509.CertPool {
	p := x509.NewCertPool()
	p.AddCert(a.Root)
	return p
}

func (a *Authority) serve(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var req request
	if _, err := asn1.Unmarshal(b, &req); err != nil {
		http.Error(w, "bad request", 400)
		return
	}
	a.mu.Lock()
	a.serial++
	a.Requests++
	serial := a.serial
	a.mu.Unlock()
	nonce := req.Nonce
	if a.BadNonce && nonce != nil {
		nonce = new(big.Int).Add(nonce, big.NewInt(1))
	}
	resp, err := a.Sign(req.MessageImprint.HashedMessage, nonce, serial)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/timestamp-reply")
	w.Write(resp)
}

// Sign erzeugt eine vollständige Zeitstempel-Antwort für einen SHA-256-Wert.
func (a *Authority) Sign(digest []byte, nonce *big.Int, serial int64) ([]byte, error) {
	ti := tstInfo{Version: 1, Policy: asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 1},
		MessageImprint: messageImprint{HashAlgorithm: pkix.AlgorithmIdentifier{Algorithm: oidSHA256, Parameters: asn1.NullRawValue}, HashedMessage: digest},
		SerialNumber:   big.NewInt(serial), GenTime: a.Now().UTC().Truncate(time.Second), Nonce: nonce}
	tst, err := asn1.Marshal(ti)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(tst)
	ct, _ := asn1.Marshal(oidTSTInfo)
	md, _ := asn1.Marshal(sum[:])
	certHash := sha256.Sum256(a.Cert.Raw)
	type essCertIDv2 struct{ CertHash []byte } // Hashverfahren SHA-256 = Vorgabe, entfällt
	ess, _ := asn1.Marshal(struct{ Certs []essCertIDv2 }{[]essCertIDv2{{certHash[:]}}})
	attrs, err := asn1.MarshalWithParams([]attribute{
		{Type: oidContentTyp, Values: []asn1.RawValue{{FullBytes: ct}}},
		{Type: oidMsgDigest, Values: []asn1.RawValue{{FullBytes: md}}},
		{Type: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 2, 47}, Values: []asn1.RawValue{{FullBytes: ess}}},
	}, "set")
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(attrs)
	sig, err := a.key.Sign(rand.Reader, h[:], crypto.SHA256)
	if err != nil {
		return nil, err
	}
	signedAttrs := append([]byte(nil), attrs...)
	signedAttrs[0] = 0xA0 // [0] IMPLICIT
	if a.Tamper != nil {
		tst = a.Tamper(tst)
	}
	eContent, _ := asn1.Marshal(tst)
	sd := signedData{Version: 3,
		DigestAlgorithms: []pkix.AlgorithmIdentifier{{Algorithm: oidSHA256, Parameters: asn1.NullRawValue}},
		Encap:            encap{EContentType: oidTSTInfo, EContent: asn1.RawValue{Class: 2, Tag: 0, IsCompound: true, Bytes: eContent}},
		Certificates:     asn1.RawValue{Class: 2, Tag: 0, IsCompound: true, Bytes: append(append([]byte(nil), a.Cert.Raw...), a.Root.Raw...)},
		SignerInfos: []signerInfo{{Version: 1, SID: issuerAndSerial{Issuer: asn1.RawValue{FullBytes: a.Cert.RawIssuer}, Serial: a.Cert.SerialNumber},
			DigestAlgorithm:    pkix.AlgorithmIdentifier{Algorithm: oidSHA256, Parameters: asn1.NullRawValue},
			SignedAttrs:        asn1.RawValue{FullBytes: signedAttrs},
			SignatureAlgorithm: pkix.AlgorithmIdentifier{Algorithm: oidECDSA256}, Signature: sig}},
	}
	sdDER, err := asn1.Marshal(sd)
	if err != nil {
		return nil, err
	}
	tok, err := asn1.Marshal(contentInfo{ContentType: oidSignedData, Content: asn1.RawValue{Class: 2, Tag: 0, IsCompound: true, Bytes: sdDER}})
	if err != nil {
		return nil, err
	}
	return asn1.Marshal(response{Status: statusInfo{Status: 0}, Token: asn1.RawValue{FullBytes: tok}})
}
