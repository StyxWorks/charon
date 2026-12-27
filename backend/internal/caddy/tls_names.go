package caddy

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"slices"
	"strings"
)

// internalSuffixes are the name endings Caddy never requests a public certificate for.
var internalSuffixes = []string{".localhost", ".local", ".internal", ".home.arpa"}

// hasInternalSuffix mirrors the suffix rule of CertMagic's SubjectIsInternal. Use it for plain names.
func hasInternalSuffix(name string) bool {
	return name == "localhost" || slices.ContainsFunc(internalSuffixes, func(suffix string) bool {
		return strings.HasSuffix(name, suffix)
	})
}

// isInternalWildcard mirrors CertMagic's SubjectQualifiesForPublicCert: a wildcard with an internal suffix, or with
// only one dot (*.lan), gets no public certificate, so Caddy's local authority issues it.
func isInternalWildcard(name string) bool {
	return isWildcard(name) && (hasInternalSuffix(name) || strings.Count(name, ".") == 1)
}

func isWildcard(name string) bool {
	return strings.HasPrefix(name, "*.")
}

// parentWildcard returns the wildcard that covers a plain name: "*.example.com" for "app.example.com". It is empty for
// a name with a single label.
func parentWildcard(name string) string {
	_, parent, found := strings.Cut(name, ".")
	if !found {
		return ""
	}
	return "*." + parent
}

// automatedNames returns, sorted, the plain names of the enabled hosts that one of the kept wildcards covers and no
// loaded custom certificate serves. Caddy takes a managed wildcard as covering these names and does not request them
// unless certificates.automate lists them. It ignores custom certificates there, so those are left out here
// (GitHub #2488).
func automatedNames(cands []*tlsCandidate, kept, customNames []string) []string {
	if len(kept) == 0 {
		return nil
	}
	var names []string
	for _, c := range cands {
		for _, name := range tlsDomains(c.domainNames) {
			if isWildcard(name) || net.ParseIP(name) != nil {
				continue
			}
			wildcard := parentWildcard(name)
			if !slices.Contains(kept, wildcard) || slices.Contains(customNames, name) || slices.Contains(customNames, wildcard) {
				continue
			}
			names = append(names, name)
		}
	}
	return sortedUnique(names)
}

// parseLeafCertificate returns the first certificate of a PEM bundle.
func parseLeafCertificate(bundle []byte) (*x509.Certificate, error) {
	block, _ := pem.Decode(bundle)
	if block == nil {
		return nil, errors.New("no PEM block found")
	}
	return x509.ParseCertificate(block.Bytes)
}

// certificateNames returns the names Caddy serves a loaded certificate for: the common name and the DNS names. Caddy
// refuses a certificate that does not parse, so such a certificate has no names here.
func certificateNames(bundle string) []string {
	leaf, err := parseLeafCertificate([]byte(bundle))
	if err != nil {
		return nil
	}
	names := []string{strings.ToLower(leaf.Subject.CommonName)}
	for _, name := range leaf.DNSNames {
		names = append(names, strings.ToLower(name))
	}
	return names
}

// sortedUnique returns the names sorted and without duplicates, so the generated config does not change between applies.
func sortedUnique(names []string) []string {
	slices.Sort(names)
	return slices.Compact(names)
}
