// Package tsa holt und prüft qualifizierte Zeitstempel nach RFC 3161 (Time-Stamp Protocol).
//
// Ein Zeitstempeldienst (TSA) bestätigt mit seiner Signatur, dass ein bestimmter Hashwert zu einem
// bestimmten Zeitpunkt existierte. fpt schickt nur den SHA-256 der Zertifikatsdatei – nie ihren Inhalt –
// und speichert die Antwort als .tsr neben dem Zertifikat. Die Antwort lässt sich auch mit
// „openssl ts -verify -in DATEI.tsr -data DATEI.json -CAfile …“ prüfen.
package tsa

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	_ "crypto/sha1"   // ESS-Angabe älterer Dienste (signingCertificate v1)
	_ "crypto/sha512" // SHA-384/512 in Antworten
)

var (
	oidSHA256     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidSHA384     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 2}
	oidSHA512     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
	oidSignedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	oidTSTInfo    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}
	oidContentTyp = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	oidMsgDigest  = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}

	oidSigningCertV1 = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 2, 12}
	oidSigningCertV2 = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 2, 47}

	oidRSA         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
	oidRSAPSS      = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 10}
	oidSHA256RSA   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 11}
	oidSHA384RSA   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 12}
	oidSHA512RSA   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 13}
	oidECPublicKey = asn1.ObjectIdentifier{1, 2, 840, 10045, 2, 1}
	oidECDSA256    = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}
	oidECDSA384    = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 3}
	oidECDSA512    = asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 4}
	oidEd25519     = asn1.ObjectIdentifier{1, 3, 101, 112}
)

// ErrMismatch: Der Zeitstempel gehört nicht zu dieser Datei (anderer Hash oder andere Anfrage).
var ErrMismatch = errors.New("Zeitstempel passt nicht zur Datei")

type messageImprint struct {
	HashAlgorithm pkix.AlgorithmIdentifier
	HashedMessage []byte
}

type timeStampReq struct {
	Version        int
	MessageImprint messageImprint
	Nonce          *big.Int `asn1:"optional"`
	CertReq        bool     `asn1:"optional"`
}

type pkiStatusInfo struct {
	Status       int
	StatusString []string       `asn1:"optional,utf8"`
	FailInfo     asn1.BitString `asn1:"optional"`
}

type timeStampResp struct {
	Status         pkiStatusInfo
	TimeStampToken asn1.RawValue `asn1:"optional"`
}

type contentInfo struct {
	ContentType asn1.ObjectIdentifier
	Content     asn1.RawValue `asn1:"explicit,tag:0"`
}

type encapContentInfo struct {
	EContentType asn1.ObjectIdentifier
	EContent     []byte `asn1:"explicit,optional,tag:0"`
}

type signerInfo struct {
	Version            int
	SID                asn1.RawValue
	DigestAlgorithm    pkix.AlgorithmIdentifier
	SignedAttrs        asn1.RawValue `asn1:"optional,tag:0"`
	SignatureAlgorithm pkix.AlgorithmIdentifier
	Signature          []byte
	UnsignedAttrs      asn1.RawValue `asn1:"optional,tag:1"`
}

type signedData struct {
	Version          int
	DigestAlgorithms []pkix.AlgorithmIdentifier `asn1:"set"`
	EncapContentInfo encapContentInfo
	Certificates     asn1.RawValue `asn1:"optional,tag:0"`
	CRLs             asn1.RawValue `asn1:"optional,tag:1"`
	SignerInfos      []signerInfo  `asn1:"set"`
}

type accuracy struct {
	Seconds int `asn1:"optional"`
	Millis  int `asn1:"optional,tag:0"`
	Micros  int `asn1:"optional,tag:1"`
}

type tstInfo struct {
	Version        int
	Policy         asn1.ObjectIdentifier
	MessageImprint messageImprint
	SerialNumber   *big.Int
	GenTime        time.Time     `asn1:"generalized"`
	Accuracy       accuracy      `asn1:"optional"`
	Ordering       bool          `asn1:"optional"`
	Nonce          *big.Int      `asn1:"optional"`
	TSA            asn1.RawValue `asn1:"optional,tag:0"`
	Extensions     asn1.RawValue `asn1:"optional,tag:1"`
}

type attribute struct {
	Type   asn1.ObjectIdentifier
	Values asn1.RawValue `asn1:"set"`
}

// Info ist das geprüfte Ergebnis eines Zeitstempels.
type Info struct {
	Time     time.Time // vom Dienst bestätigter Zeitpunkt (UTC)
	Accuracy time.Duration
	Serial   string // Seriennummer des Zeitstempels beim Dienst
	Policy   string
	Signer   string // Name aus dem Zertifikat des Dienstes
	Trusted  bool   // Zertifikatskette führt zu einer vertrauenswürdigen Stelle (System oder roots)
	TrustErr string // warum nicht (die Signatur selbst ist trotzdem gültig)
	Nonce    *big.Int
}

// Request erzeugt eine DER-kodierte Anfrage für den SHA-256-Wert digest mit Zufallszahl (nonce).
func Request(digest []byte) (der []byte, nonce *big.Int, err error) {
	if len(digest) != sha256.Size {
		return nil, nil, fmt.Errorf("SHA-256 erwartet, %d Byte erhalten", len(digest))
	}
	nonce, err = rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 63))
	if err != nil {
		return nil, nil, err
	}
	der, err = asn1.Marshal(timeStampReq{Version: 1, MessageImprint: messageImprint{
		HashAlgorithm: pkix.AlgorithmIdentifier{Algorithm: oidSHA256, Parameters: asn1.NullRawValue}, HashedMessage: digest},
		Nonce: nonce, CertReq: true})
	return der, nonce, err
}

// Stamp holt beim Dienst url einen Zeitstempel für data und prüft ihn sofort (Hash, Zufallszahl, Signatur).
// Zurück kommt die Antwort (zum Speichern als .tsr) und ihr Inhalt.
func Stamp(url string, data []byte, client *http.Client) ([]byte, *Info, error) {
	sum := sha256.Sum256(data)
	req, nonce, err := Request(sum[:])
	if err != nil {
		return nil, nil, err
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	r, err := client.Post(url, "application/timestamp-query", bytes.NewReader(req))
	if err != nil {
		return nil, nil, fmt.Errorf("Zeitstempeldienst nicht erreichbar: %v", err)
	}
	defer r.Body.Close()
	resp, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, nil, err
	}
	if r.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("Zeitstempeldienst antwortet mit HTTP %d", r.StatusCode)
	}
	inf, err := Verify(resp, data, nil)
	if err != nil {
		return nil, nil, err
	}
	if inf.Nonce == nil || inf.Nonce.Cmp(nonce) != 0 {
		return nil, nil, fmt.Errorf("%w: Antwort gehört nicht zu dieser Anfrage (Zufallszahl)", ErrMismatch)
	}
	return resp, inf, nil
}

// Verify prüft eine gespeicherte Antwort (.tsr) gegen die Daten: Status, Hash, Signatur des Dienstes
// und – soweit möglich – seine Zertifikatskette (roots nil = Systemspeicher). Eine nicht vertrauenswürdige
// Kette ist kein Fehler, sondern steht in Info.Trusted/TrustErr.
func Verify(resp, data []byte, roots *x509.CertPool) (*Info, error) {
	var tr timeStampResp
	if rest, err := asn1.Unmarshal(resp, &tr); err != nil || len(rest) > 0 {
		return nil, fmt.Errorf("keine gültige Zeitstempel-Antwort (RFC 3161): %v", err)
	}
	if s := tr.Status.Status; s != 0 && s != 1 {
		return nil, fmt.Errorf("Zeitstempeldienst lehnt ab (Status %d %s)", s, strings.Join(tr.Status.StatusString, " "))
	}
	if len(tr.TimeStampToken.FullBytes) == 0 {
		return nil, errors.New("Antwort enthält keinen Zeitstempel")
	}
	return verifyToken(tr.TimeStampToken.FullBytes, data, roots)
}

func hashFor(oid asn1.ObjectIdentifier) (crypto.Hash, bool) {
	switch {
	case oid.Equal(oidSHA256):
		return crypto.SHA256, true
	case oid.Equal(oidSHA384):
		return crypto.SHA384, true
	case oid.Equal(oidSHA512):
		return crypto.SHA512, true
	}
	return 0, false
}

// sigAlgo bildet Signatur- und Hashverfahren der SignerInfo auf x509 ab.
func sigAlgo(sig asn1.ObjectIdentifier, h crypto.Hash) x509.SignatureAlgorithm {
	pick := func(a256, a384, a512 x509.SignatureAlgorithm) x509.SignatureAlgorithm {
		switch h {
		case crypto.SHA256:
			return a256
		case crypto.SHA384:
			return a384
		case crypto.SHA512:
			return a512
		}
		return x509.UnknownSignatureAlgorithm
	}
	switch {
	case sig.Equal(oidRSA), sig.Equal(oidSHA256RSA), sig.Equal(oidSHA384RSA), sig.Equal(oidSHA512RSA):
		return pick(x509.SHA256WithRSA, x509.SHA384WithRSA, x509.SHA512WithRSA)
	case sig.Equal(oidRSAPSS):
		return pick(x509.SHA256WithRSAPSS, x509.SHA384WithRSAPSS, x509.SHA512WithRSAPSS)
	case sig.Equal(oidECPublicKey), sig.Equal(oidECDSA256), sig.Equal(oidECDSA384), sig.Equal(oidECDSA512):
		return pick(x509.ECDSAWithSHA256, x509.ECDSAWithSHA384, x509.ECDSAWithSHA512)
	case sig.Equal(oidEd25519):
		return x509.PureEd25519
	}
	return x509.UnknownSignatureAlgorithm
}

func verifyToken(token, data []byte, roots *x509.CertPool) (*Info, error) {
	var ci contentInfo
	if _, err := asn1.Unmarshal(token, &ci); err != nil || !ci.ContentType.Equal(oidSignedData) {
		return nil, fmt.Errorf("Zeitstempel ist keine CMS-Signatur: %v", err)
	}
	var sd signedData
	if _, err := asn1.Unmarshal(ci.Content.Bytes, &sd); err != nil {
		return nil, fmt.Errorf("Zeitstempel-Signatur unlesbar: %v", err)
	}
	if !sd.EncapContentInfo.EContentType.Equal(oidTSTInfo) || len(sd.EncapContentInfo.EContent) == 0 {
		return nil, errors.New("Zeitstempel enthält keine TSTInfo")
	}
	var ti tstInfo
	if _, err := asn1.Unmarshal(sd.EncapContentInfo.EContent, &ti); err != nil {
		return nil, fmt.Errorf("TSTInfo unlesbar: %v", err)
	}
	// 1. Gehört der Zeitstempel zu diesen Daten?
	h, ok := hashFor(ti.MessageImprint.HashAlgorithm.Algorithm)
	if !ok {
		return nil, fmt.Errorf("Hashverfahren %v im Zeitstempel nicht unterstützt", ti.MessageImprint.HashAlgorithm.Algorithm)
	}
	hh := h.New()
	hh.Write(data)
	if !bytes.Equal(hh.Sum(nil), ti.MessageImprint.HashedMessage) {
		return nil, fmt.Errorf("%w: Datei wurde nach dem Zeitstempel verändert oder ist eine andere", ErrMismatch)
	}
	// 2. Hat der Dienst genau diese TSTInfo signiert?
	if len(sd.SignerInfos) != 1 {
		return nil, fmt.Errorf("Zeitstempel hat %d Unterzeichner, erwartet 1", len(sd.SignerInfos))
	}
	si := sd.SignerInfos[0]
	if len(si.SignedAttrs.FullBytes) == 0 {
		return nil, errors.New("Zeitstempel ohne signierte Attribute")
	}
	dh, ok := hashFor(si.DigestAlgorithm.Algorithm)
	if !ok {
		return nil, fmt.Errorf("Hashverfahren %v der Signatur nicht unterstützt", si.DigestAlgorithm.Algorithm)
	}
	ess, err := readAttrs(si, dh, sd.EncapContentInfo.EContent)
	if err != nil {
		return nil, err
	}
	signer, certs, err := findSigner(si, dh, sd.Certificates.Bytes)
	if err != nil {
		return nil, err
	}
	if err := checkSigner(signer, ess); err != nil {
		return nil, err
	}
	inf := &Info{Time: ti.GenTime.UTC(), Serial: ti.SerialNumber.Text(16), Policy: ti.Policy.String(), Signer: signer.Subject.String(), Nonce: ti.Nonce,
		Accuracy: time.Duration(ti.Accuracy.Seconds)*time.Second + time.Duration(ti.Accuracy.Millis)*time.Millisecond + time.Duration(ti.Accuracy.Micros)*time.Microsecond}
	// 3. Ist der Dienst vertrauenswürdig?
	inf.checkTrust(signer, certs, roots)
	return inf, nil
}

// essCert nennt das Dienstzertifikat im signierten Attribut (ESS, RFC 5035).
type essCert struct {
	hash []byte
	alg  crypto.Hash
}

// readAttrs prüft die signierten Attribute: richtiger Inhaltstyp, und der Hash gehört zu content.
func readAttrs(si signerInfo, dh crypto.Hash, content []byte) (*essCert, error) {
	var attrs []attribute
	if _, err := asn1.UnmarshalWithParams(si.SignedAttrs.FullBytes, &attrs, "set,tag:0"); err != nil {
		return nil, fmt.Errorf("signierte Attribute unlesbar: %v", err)
	}
	var gotType, gotDigest bool
	var ess *essCert
	for _, a := range attrs {
		switch {
		case a.Type.Equal(oidContentTyp):
			var ct asn1.ObjectIdentifier
			if _, err := asn1.Unmarshal(a.Values.Bytes, &ct); err != nil || !ct.Equal(oidTSTInfo) {
				return nil, errors.New("signierter Inhaltstyp ist keine TSTInfo")
			}
			gotType = true
		case a.Type.Equal(oidSigningCertV2):
			var err error
			if ess, err = essV2(a.Values.Bytes); err != nil {
				return nil, err
			}
		case a.Type.Equal(oidSigningCertV1):
			var err error
			if ess, err = essV1(a.Values.Bytes); err != nil {
				return nil, err
			}
		case a.Type.Equal(oidMsgDigest):
			var md []byte
			if _, err := asn1.Unmarshal(a.Values.Bytes, &md); err != nil {
				return nil, errors.New("signierter Hash unlesbar")
			}
			e := dh.New()
			e.Write(content)
			if !bytes.Equal(md, e.Sum(nil)) {
				return nil, errors.New("Zeitstempel manipuliert: TSTInfo passt nicht zur Signatur")
			}
			gotDigest = true
		}
	}
	if !gotType || !gotDigest {
		return nil, errors.New("signierte Attribute unvollständig (Inhaltstyp/Hash fehlen)")
	}
	return ess, nil
}

func essV2(b []byte) (*essCert, error) {
	var sc struct {
		Certs []struct {
			HashAlgorithm pkix.AlgorithmIdentifier `asn1:"optional"`
			CertHash      []byte
			IssuerSerial  asn1.RawValue `asn1:"optional"`
		}
		Policies asn1.RawValue `asn1:"optional"`
	}
	if _, err := asn1.Unmarshal(b, &sc); err != nil || len(sc.Certs) == 0 {
		return nil, errors.New("Angabe des Dienstzertifikats (ESS) unlesbar")
	}
	e := &essCert{sc.Certs[0].CertHash, crypto.SHA256}
	if alg := sc.Certs[0].HashAlgorithm.Algorithm; len(alg) > 0 {
		h, ok := hashFor(alg)
		if !ok {
			return nil, fmt.Errorf("Hashverfahren %v der ESS-Angabe nicht unterstützt", alg)
		}
		e.alg = h
	}
	return e, nil
}

func essV1(b []byte) (*essCert, error) {
	var sc struct {
		Certs []struct {
			CertHash     []byte
			IssuerSerial asn1.RawValue `asn1:"optional"`
		}
		Policies asn1.RawValue `asn1:"optional"`
	}
	if _, err := asn1.Unmarshal(b, &sc); err != nil || len(sc.Certs) == 0 {
		return nil, errors.New("Angabe des Dienstzertifikats (ESS) unlesbar")
	}
	return &essCert{sc.Certs[0].CertHash, crypto.SHA1}, nil
}

// findSigner sucht unter den mitgelieferten Zertifikaten das, dessen Schlüssel die Attribute signiert hat.
func findSigner(si signerInfo, dh crypto.Hash, raw []byte) (*x509.Certificate, []*x509.Certificate, error) {
	signed := append([]byte(nil), si.SignedAttrs.FullBytes...)
	signed[0] = 0x31 // signiert wird die Kodierung als SET, gespeichert als [0] IMPLICIT
	algo := sigAlgo(si.SignatureAlgorithm.Algorithm, dh)
	if algo == x509.UnknownSignatureAlgorithm {
		return nil, nil, fmt.Errorf("Signaturverfahren %v nicht unterstützt", si.SignatureAlgorithm.Algorithm)
	}
	var certs []*x509.Certificate
	if len(raw) > 0 {
		cs, err := x509.ParseCertificates(raw)
		if err != nil {
			return nil, nil, fmt.Errorf("Zertifikate im Zeitstempel unlesbar: %v", err)
		}
		certs = cs
	}
	for _, c := range certs {
		if c.CheckSignature(algo, signed, si.Signature) == nil {
			return c, certs, nil
		}
	}
	if len(certs) == 0 {
		return nil, nil, errors.New("Zeitstempel ohne Zertifikat des Dienstes – Signatur nicht prüfbar")
	}
	return nil, nil, errors.New("Signatur des Zeitstempels ungültig")
}

func checkSigner(signer *x509.Certificate, ess *essCert) error {
	// Das signierte Attribut nennt das Zertifikat, mit dem signiert wurde – ein anderes mit demselben
	// Schlüssel (oder ein untergeschobenes) wird nicht akzeptiert.
	if ess != nil {
		e := ess.alg.New()
		e.Write(signer.Raw)
		if !bytes.Equal(e.Sum(nil), ess.hash) {
			return errors.New("Zeitstempel nennt ein anderes Dienstzertifikat als das, mit dem signiert wurde")
		}
	}
	// RFC 3161 2.3: einziger Verwendungszweck „timeStamping“, als kritische Erweiterung.
	critical := false
	for _, e := range signer.Extensions {
		if e.Id.Equal(asn1.ObjectIdentifier{2, 5, 29, 37}) {
			critical = e.Critical
		}
	}
	if len(signer.ExtKeyUsage) != 1 || signer.ExtKeyUsage[0] != x509.ExtKeyUsageTimeStamping || len(signer.UnknownExtKeyUsage) > 0 || !critical {
		return fmt.Errorf("Zertifikat %q ist nicht (ausschließlich) für Zeitstempel bestimmt", signer.Subject.CommonName)
	}
	return nil
}

// checkTrust prüft die Kette bis zu einer Stammstelle, und zwar zum Zeitpunkt des Stempels.
func (inf *Info) checkTrust(signer *x509.Certificate, certs []*x509.Certificate, roots *x509.CertPool) {
	inter := x509.NewCertPool()
	for _, c := range certs {
		if c != signer {
			inter.AddCert(c)
		}
	}
	if _, err := signer.Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter, CurrentTime: inf.Time,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping}}); err != nil {
		inf.TrustErr = err.Error()
	} else {
		inf.Trusted = true
	}
}
