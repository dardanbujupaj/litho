package signature

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"math/big"
	"testing"
	"time"

	"github.com/gotenberg/litho/pkg/internal/core/document"
)

// TestEvaluateMDP_TemplateDeepParents covers ISO 32000-1, 12.8.2.2, Table 254,
// which permits instantiating a page template from P=2. A copy is judged
// against what the template inherits (7.7.3.4 for its page, 12.7.3.1 for its
// fields), so a template whose /Parent chain goes on past what is read has no
// copy: what it inherits further up may differ.
func TestEvaluateMDP_TemplateDeepParents(t *testing.T) {
	t.Parallel()

	// parents returns levels nodes from object 100, each the parent of the one
	// before, the last with the entries top.
	parents := func(levels int, top string) []updatedObject {
		var out []updatedObject
		for i := range levels - 1 {
			out = append(out, updatedObject{100 + i, fmt.Sprintf("<< /Parent %d 0 R >>", 101+i)})
		}
		return append(out, updatedObject{99 + levels, "<< " + top + " >>"})
	}
	const (
		page  = "<< /Type /Page /Parent 100 0 R /MediaBox [0 0 612 792] /Contents 11 0 R /Annots [9 0 R 15 0 R] >>"
		field = "<< /Type /Annot /Subtype /Widget /FT /Tx /T (amount) /Parent 100 0 R /Rect [50 50 150 70] /P 8 0 R /DA (/Helv 12 Tf 0 g) /AA << /K 10 0 R >> >>"
	)

	for _, tc := range []struct {
		name   string
		node   updatedObject
		levels int
		top    string
		want   bool
	}{
		{"page inherits nothing", updatedObject{8, page}, 3, "", true},
		{"page inherits a rotation", updatedObject{8, page}, 3, "/Rotate 90", false},
		{"page inherits a rotation from afar", updatedObject{8, page}, document.MaxPageTreeDepth + 10, "/Rotate 90", false},
		{"field inherits nothing", updatedObject{9, field}, 3, "", true},
		{"field inherits a flag", updatedObject{9, field}, 3, "/Ff 1", false},
		{"field inherits a flag from afar", updatedObject{9, field}, maxFieldTreeDepth + 10, "/Ff 1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			base := appendUpdate(t, templateCertifiedPDF(2, true), append(parents(tc.levels, tc.top), tc.node)...)
			update := spawned(spawnedAmount(" /AA << /K 10 0 R >>"))
			result := mdpVerdict(t, appendUpdate(t, base, update...), len(base), 2)
			if result.MDPValid != tc.want {
				t.Errorf("MDPValid = %v, want %v (MDPInfo %q)", result.MDPValid, tc.want, result.MDPInfo)
			}
		})
	}
}

// TestCollectValidationData_ChainLength covers RFC 5280, 6.1: every
// certificate up to the trust anchor needs what vouches for it, so a chain is
// collected whole or refused, never cut.
func TestCollectValidationData_ChainLength(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		length  int
		refused bool
	}{{maxChainLength, false}, {maxChainLength + 1, true}} {
		t.Run(fmt.Sprint(tc.length), func(t *testing.T) {
			t.Parallel()
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			supplied := &ValidationData{}
			var chain []*x509.Certificate
			var issuer *x509.Certificate
			for i := range tc.length {
				tmpl := &x509.Certificate{
					SerialNumber:          big.NewInt(int64(i + 1)),
					Subject:               pkix.Name{CommonName: fmt.Sprintf("certificate %d", i)},
					NotBefore:             time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
					NotAfter:              time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC),
					KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
					BasicConstraintsValid: true,
					IsCA:                  true,
					SubjectKeyId:          []byte{byte(i + 1)},
				}
				parent := issuer
				if parent == nil {
					parent = tmpl
				}
				der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, key.Public(), key)
				if err != nil {
					t.Fatal(err)
				}
				if issuer, err = x509.ParseCertificate(der); err != nil {
					t.Fatal(err)
				}
				chain = append([]*x509.Certificate{issuer}, chain...)
				crl, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
					Number:     big.NewInt(1),
					ThisUpdate: time.Now().Add(-time.Hour),
					NextUpdate: time.Now().Add(time.Hour),
				}, issuer, key)
				if err != nil {
					t.Fatal(err)
				}
				supplied.CRLs = append(supplied.CRLs, crl)
			}

			s, err := NewCMSSigner(chain[0], key, chain)
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte("content"))
			der, err := s.Sign(digest[:], time.Now(), false)
			if err != nil {
				t.Fatal(err)
			}
			got, err := CollectValidationData(context.Background(), der, supplied)
			if tc.refused {
				if !errors.Is(err, ErrValidationData) {
					t.Fatalf("CollectValidationData = %v, want ErrValidationData", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Certs) != tc.length || len(got.CRLs) != tc.length-1 {
				t.Errorf("%d certificates and %d CRLs, want %d and %d", len(got.Certs), len(got.CRLs), tc.length, tc.length-1)
			}
		})
	}
}
