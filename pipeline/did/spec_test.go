/* *********************************************************************
 * This Original Work is copyright of 51 Degrees Mobile Experts Limited.
 * Copyright 2026 51 Degrees Mobile Experts Limited, Davidson House,
 * Forbury Square, Reading, Berkshire, United Kingdom RG1 3EU.
 *
 * This Original Work is licensed under the European Union Public Licence
 * (EUPL) v.1.2 and is subject to its terms as set out below.
 *
 * If a copy of the EUPL was not distributed with this file, You can obtain
 * one at https://opensource.org/licenses/EUPL-1.2.
 *
 * The 'Compatible Licences' set out in the Appendix to the EUPL (as may be
 * amended by the European Commission) shall be deemed incompatible for
 * the purposes of the Work and the provisions of the compatibility
 * clause in Article 5 of the EUPL shall not apply.
 *
 * If using the Work as, or as part of, a network application, by
 * including the attribution notice(s) required under Article 5 of the EUPL
 * in the end user terms of the application under an appropriate heading,
 * such notice(s) shall fulfill the requirements of that article.
 * ********************************************************************* */

package did

// Tests for the requirements in
// https://github.com/51Degrees/specifications/blob/main/did-specification/identifier-layout.md
// and the "What a package exposes" section of
// https://github.com/51Degrees/specifications/blob/main/did-specification/package-surface.md
// that the .NET suite does not already cover. Hashing an email into a
// Match Key is the issuer's job, not the reader's, so it is not tested
// here.

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/51Degrees/51degrees-go/pipeline/v4/did/internal/owid"
)

// ----------------------------------------------------------------
// Envelope: white space, the alphabet and mixed alphabets
// ----------------------------------------------------------------

// whiteSpace is every character with the Unicode White_Space property.
var whiteSpace = []rune{
	'\t', '\n', '\v', '\f', '\r', ' ', '\u0085', '\u00A0', '\u1680',
	'\u2000', '\u2001', '\u2002', '\u2003', '\u2004', '\u2005', '\u2006',
	'\u2007', '\u2008', '\u2009', '\u200A', '\u2028', '\u2029', '\u202F',
	'\u205F', '\u3000',
}

// spec: identifier-layout.md, Envelope (MUST ignore White_Space before and after).
func TestFromBase64_IgnoresEveryUnicodeWhiteSpaceAtTheEnds(t *testing.T) {
	fac := newTestFactory(t)
	clean := fac.signedBase64(t, canonicalPayload())
	for _, value := range []string{clean, ToBase64URL(clean)} {
		for _, r := range whiteSpace {
			ws := string(r)
			for _, dirty := range []string{
				ws + value, value + ws, ws + ws + value + ws + ws,
			} {
				f, err := FromBase64(dirty)
				if err != nil {
					t.Errorf("U+%04X around the text: %v", r, err)
					continue
				}
				if f.AsBase64() != clean {
					t.Errorf("U+%04X around the text read differently", r)
				}
			}
		}
	}
}

// spec: identifier-layout.md, Envelope (only White_Space is ignored; any
// other character outside the alphabet MUST be refused, at the ends too).
func TestFromBase64_RefusesCharactersThatAreNotWhiteSpaceAtTheEnds(t *testing.T) {
	fac := newTestFactory(t)
	clean := fac.signedBase64(t, canonicalPayload())
	// Zero width space, byte order mark and Mongolian vowel separator look
	// like space and are not White_Space; the information separators are
	// trimmed by some runtimes and are not White_Space either.
	for _, r := range []rune{
		'\u200B', '\uFEFF', '\u180E', '\u001C', '\u001F', '\u0000',
	} {
		for _, dirty := range []string{string(r) + clean, clean + string(r)} {
			f, err := FromBase64(dirty)
			if statusOf(t, err) != ParseStatusInvalidBase64 || f != nil {
				t.Errorf("U+%04X at an end: %v", r, err)
			}
		}
	}
}

// spec: identifier-layout.md, Envelope (MUST refuse white space inside the text).
func TestFromBase64_RefusesWhiteSpaceInside(t *testing.T) {
	fac := newTestFactory(t)
	clean := fac.signedBase64(t, canonicalPayload())
	mid := len(clean) / 2
	for _, ws := range []string{
		" ", "\t", "\n", "\r\n", "\u00A0", "\u2003", "\u3000",
	} {
		for _, value := range []string{clean, ToBase64URL(clean)} {
			f, err := FromBase64(value[:mid] + ws + value[mid:])

			if statusOf(t, err) != ParseStatusInvalidBase64 || f != nil {
				t.Errorf("%q inside: %v", ws, err)
			}
		}
	}
}

// spec: identifier-layout.md, Envelope (a + turned into a space by a form
// decoder is damage and MUST be refused, not skipped).
func TestFromBase64_RefusesAPlusTurnedIntoASpace(t *testing.T) {
	fac := newTestFactory(t)
	standard := standardWithBothSpecials(t, fac, 1)

	f, err := FromBase64(strings.Replace(standard, "+", " ", 1))

	assertRefused(t, f, err, ParseStatusInvalidBase64)
}

// spec: identifier-layout.md, Envelope (MUST refuse any other character
// outside the alphabet).
func TestFromBase64_RefusesCharactersOutsideTheAlphabet(t *testing.T) {
	fac := newTestFactory(t)
	clean := fac.signedBase64(t, canonicalPayload())
	mid := len(clean) / 2
	for _, c := range []string{".", "*", "!", "%", "~", "\u00E9", "\x00", "\\"} {
		f, err := FromBase64(clean[:mid] + c + clean[mid:])

		if statusOf(t, err) != ParseStatusInvalidBase64 || f != nil {
			t.Errorf("%q inside: %v", c, err)
		}
	}
}

// spec: identifier-layout.md, Envelope (a text MUST use one alphabet, and
// the check MUST come before - and _ are mapped to + and /).
func TestFromBase64_RefusesMixedAlphabets(t *testing.T) {
	fac := newTestFactory(t)
	standard := standardWithBothSpecials(t, fac, 2)
	urlSafe := ToBase64URL(standard)
	urlSafePadded := strings.NewReplacer("+", "-", "/", "_").Replace(standard)

	// Each pure form reads, so a refusal below is for the mix alone. Each
	// mixed form below would decode to exactly these bytes if the mapping
	// came before the check.
	for _, pure := range []string{standard, urlSafe, urlSafePadded} {
		mustRead(t)(FromBase64(pure))
	}

	for name, mixed := range map[string]string{
		"+ with -":            strings.Replace(standard, "+", "-", 1),
		"/ with _":            strings.Replace(standard, "/", "_", 1),
		"- with +":            strings.Replace(urlSafe, "-", "+", 1),
		"_ with /":            strings.Replace(urlSafe, "_", "/", 1),
		"padded, _ with /":    strings.Replace(urlSafePadded, "_", "/", 1),
		"one of each, padded": strings.Replace(strings.Replace(standard, "+", "-", 1), "/", "_", 1),
	} {
		f, err := FromBase64(mixed)

		if statusOf(t, err) != ParseStatusInvalidBase64 || f != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// ----------------------------------------------------------------
// Payload: the Hashed Email free fixtures of the Python port
// ----------------------------------------------------------------

// probabilisticFixture is a 37 byte Probabilistic payload ending at the
// Match Key, as the Python port's envelope.probabilistic_payload.
func probabilisticFixture() []byte {
	payload := payloadEndingAtMatchKey()
	payload[flagsOffset] = 0b0000_0101
	return payload
}

// randomFixture is a 21 byte Random payload with a zero License Id, as the
// Python port's envelope.random_payload.
func randomFixture() []byte {
	payload := make([]byte, minimumRandomPayloadLength)
	payload[flagsOffset] = 1<<6 | 0b001
	copy(payload[matchKeyOffset:], canonicalGUID())
	return payload
}

// contextFixture is the Probabilistic payload, a Terms byte of zero and a
// creator context section, as the Python port's envelope.context_payload.
func contextFixture() []byte {
	section := make([]byte, 23)
	for i := range section {
		section[i] = byte(i + 1)
	}
	return withTerms(withTerms(probabilisticFixture(), 0), section...)
}

// spec: identifier-layout.md, Payload and Terms (the three fixtures read
// with the fields the layout gives them).
func TestFromBase64_ReadsTheHashedEmailFreeFixtures(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		name      string
		payload   []byte
		idType    IDType
		usage     Usage
		licenseID uint32
		matchKey  []byte
	}{
		{"probabilistic", probabilisticFixture(), IDTypeProbabilistic,
			UsagePersonalized, canonicalLicenseID, canonicalHash()},
		{"random", randomFixture(), IDTypeRandom,
			UsageNonMarketing, 0, canonicalGUID()},
		{"context", contextFixture(), IDTypeProbabilistic,
			UsagePersonalized, canonicalLicenseID, canonicalHash()},
	} {
		f := mustRead(t)(FromBase64(fac.signedBase64(t, tc.payload)))

		if f.Type() != tc.idType || f.Usage() != tc.usage ||
			f.UsageIsIndirect() || f.LicenseID() != tc.licenseID ||
			!bytes.Equal(f.MatchKey(), tc.matchKey) {
			t.Errorf("%s: %s %s %v %#x %x", tc.name, f.Type(), f.Usage(),
				f.UsageIsIndirect(), f.LicenseID(), f.MatchKey())
		}
		if got := termsText(t, f); got != "<none>" {
			t.Errorf("%s: terms %s", tc.name, got)
		}
		if !bytes.Equal(f.Payload(), tc.payload) {
			t.Errorf("%s: the payload was not kept whole", tc.name)
		}
	}
}

// spec: identifier-layout.md, Payload (an issuer MUST write the Terms
// before a context section, so the first byte after the Match Key is the
// Terms whatever follows).
func TestTerms_ContextSectionStartingWithANamedIndexIsNotTheTerms(t *testing.T) {
	fac := newTestFactory(t)
	// The Terms is 0, and the section after it starts with 1, an index the
	// package knows. Reading one byte late would answer with an address.
	payload := withTerms(probabilisticFixture(), 0, 1, 1, 1)

	f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

	if got := termsText(t, f); got != "<none>" {
		t.Fatalf("terms %s", got)
	}
}

// ----------------------------------------------------------------
// Flags byte: Usage
// ----------------------------------------------------------------

// spec: identifier-layout.md, Usage (MUST answer with the highest usage
// granted, testing bit 2 first, then bit 1, then bit 0), for the patterns
// the server does not write.
func TestUsage_HighestBitWins_ForPatternsTheServerDoesNotWrite(t *testing.T) {
	fac := newTestFactory(t)
	for _, tc := range []struct {
		bits     byte
		expected Usage
	}{
		{0b010, UsageStandard},
		{0b100, UsagePersonalized},
		{0b101, UsagePersonalized},
		{0b110, UsagePersonalized},
	} {
		payload := canonicalPayload()
		payload[flagsOffset] = byte(IDTypeHashedEmail)<<6 | tc.bits

		f := mustRead(t)(FromBase64(fac.signedBase64(t, payload)))

		if f.Usage() != tc.expected {
			t.Errorf("bits %03b: %s, want %s", tc.bits, f.Usage(), tc.expected)
		}
	}
}

// spec: identifier-layout.md, Usage (every flags byte that reads answers
// with one of the three usages, from the highest bit set).
func TestUsage_EveryReadableFlagsByteAnswersOneOfTheThree(t *testing.T) {
	for i := 0; i < 256; i++ {
		flags := byte(i)
		if payloadVersionOf(flags) != 0 || flags&0b111 == 0 {
			continue
		}
		var want Usage
		switch {
		case flags&0b100 != 0:
			want = UsagePersonalized
		case flags&0b010 != 0:
			want = UsageStandard
		default:
			want = UsageNonMarketing
		}
		if got := usageOf(flags); got != want {
			t.Errorf("flags %08b: %s, want %s", flags, got, want)
		}
	}
}

// spec: identifier-layout.md, Usage (MUST refuse a payload whose usage bits
// are all clear, and MUST NOT offer it as a fourth usage), on every route,
// type and value of bit 3.
func TestUsage_BitsAllClear_RefusedOnEveryRouteAndType(t *testing.T) {
	fac := newTestFactory(t)
	for idType := byte(0); idType < 4; idType++ {
		for _, indirect := range []byte{0, 0b1000} {
			payload := canonicalPayload()
			payload[flagsOffset] = idType<<6 | indirect
			raw := fac.signedBytes(t, payload)
			o, err := owid.FromByteArray(raw)
			if err != nil {
				t.Fatal(err)
			}

			f1, e1 := FromByteArray(raw)
			f2, e2 := FromBase64(base64.StdEncoding.EncodeToString(raw))
			f3, e3 := FromOwid(o)

			assertRefused(t, f1, e1, ParseStatusNoUsage)
			assertRefused(t, f2, e2, ParseStatusNoUsage)
			assertRefused(t, f3, e3, ParseStatusNoUsage)
		}
	}
}

// spec: identifier-layout.md, Usage and package-surface.md, What a package
// exposes (exactly three named usages, and the id.usage string for each).
func TestUsage_HasExactlyThreeNamedValuesAndTheirIDUsage(t *testing.T) {
	for _, tc := range []struct {
		usage   Usage
		name    string
		idUsage string
	}{
		{UsageNonMarketing, "NonMarketing", "non-marketing"},
		{UsageStandard, "Standard", "standard"},
		{UsagePersonalized, "Personalized", "personalized"},
	} {
		if tc.usage.String() != tc.name || tc.usage.IDUsage() != tc.idUsage {
			t.Errorf("%d: %s %q", int(tc.usage), tc.usage, tc.usage.IDUsage())
		}
	}
	for _, other := range []Usage{0, 4, -1} {
		if other.IDUsage() != "" {
			t.Errorf("%d has id.usage %q", int(other), other.IDUsage())
		}
		if !strings.HasPrefix(other.String(), "Usage(") {
			t.Errorf("%d has the name %s", int(other), other)
		}
	}
}

// spec: identifier-layout.md, Type and package-surface.md, What a package
// exposes (the Type is a named value).
func TestIDType_HasFourNamedValues(t *testing.T) {
	want := []string{"Probabilistic", "Random", "HashedEmail", "Reserved"}
	for bits, name := range want {
		got := typeOf(byte(bits) << 6)
		if got != IDType(bits) || got.String() != name {
			t.Errorf("bits %02b: %d %s, want %s", bits, int(got), got, name)
		}
	}
	if !strings.HasPrefix(IDType(4).String(), "IDType(") {
		t.Errorf("IDType(4) has the name %s", IDType(4))
	}
}

// ----------------------------------------------------------------
// Flags byte: Version
// ----------------------------------------------------------------

// spec: identifier-layout.md, Version and package-surface.md, What a
// package exposes (the refusal names the version found, through errors.As
// even when wrapped, and the version is not a member of a FodID).
func TestVersion_RefusalNamesTheVersionAndIsNotAMember(t *testing.T) {
	fac := newTestFactory(t)
	_, err := FromBase64(fac.signedBase64(t, withVersion(canonicalPayload(), 2)))

	wrapped := fmt.Errorf("reading the cookie: %w", err)
	var pe *ParseError
	if !errors.As(wrapped, &pe) {
		t.Fatalf("errors.As failed on %v", wrapped)
	}
	if pe.Status != ParseStatusUnsupportedPayloadVersion || pe.PayloadVersion != 2 {
		t.Errorf("status %s version %d", pe.Status, pe.PayloadVersion)
	}
	if _, ok := reflect.TypeOf(&FodID{}).MethodByName("PayloadVersion"); ok {
		t.Error("FodID exposes PayloadVersion")
	}
	// The other statuses carry no version.
	_, other := FromBase64("A")
	if errors.As(other, &pe) && pe.PayloadVersion != 0 {
		t.Errorf("InvalidBase64 carries version %d", pe.PayloadVersion)
	}
}

// ----------------------------------------------------------------
// Terms
// ----------------------------------------------------------------

// spec: identifier-layout.md, Terms (the table is the whole definition, so
// the package knows index 1 at the published address and nothing else).
func TestTerms_TableIsExactlyTheSpecificationTable(t *testing.T) {
	if len(termsAddresses) != 1 ||
		termsAddresses[termsModelTermsForMarketing2] != modelTermsForMarketing2URL ||
		termsModelTermsForMarketing2 != 1 || termsNotStated != 0 {
		t.Fatalf("table %v", termsAddresses)
	}
}

// spec: identifier-layout.md, An index a package does not know (MUST answer
// with no address and MUST NOT build one), for every such index.
func TestTerms_EveryIndexThePackageDoesNotKnow_HasNoAddress(t *testing.T) {
	fac := newTestFactory(t)
	for i := 2; i < 256; i++ {
		f := mustRead(t)(FromBase64(fac.signedBase64(
			t, withTerms(payloadEndingAtMatchKey(), byte(i)))))

		if address, ok := f.Terms(); ok || address != "" {
			t.Errorf("index %d: %q, %v", i, address, ok)
		}
		if termsNamed(byte(i)) != termsUnknown {
			t.Errorf("index %d is not Unknown", i)
		}
	}
}

// recordingTransport counts the requests that reach it.
type recordingTransport struct{ requests int }

func (r *recordingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	r.requests++
	return nil, errors.New("no request may be made")
}

// spec: identifier-layout.md, Terms (MUST answer with the address and MUST
// NOT fetch it).
func TestTerms_AddressIsNeverFetched(t *testing.T) {
	fac := newTestFactory(t)
	f := mustRead(t)(FromBase64(fac.signedBase64(t, canonicalPayload())))
	recorder := &recordingTransport{}
	saved := http.DefaultTransport
	http.DefaultTransport = recorder
	defer func() { http.DefaultTransport = saved }()

	address, ok := f.Terms()

	if !ok || address != modelTermsForMarketing2URL {
		t.Errorf("terms %q, %v", address, ok)
	}
	if recorder.requests != 0 {
		t.Errorf("%d requests were made", recorder.requests)
	}
}

// ----------------------------------------------------------------
// The package surface
// ----------------------------------------------------------------

// spec: package-surface.md, What a package exposes (a named accessor for
// every field, under the names in the table, and no old consent name).
func TestPackage_ExposesANamedAccessorForEveryField(t *testing.T) {
	typ := reflect.TypeOf(&FodID{})
	for _, tc := range []struct {
		name string
		out  []reflect.Type
	}{
		{"Usage", []reflect.Type{reflect.TypeOf(Usage(0))}},
		{"UsageIsIndirect", []reflect.Type{reflect.TypeOf(false)}},
		{"Type", []reflect.Type{reflect.TypeOf(IDType(0))}},
		{"LicenseID", []reflect.Type{reflect.TypeOf(uint32(0))}},
		{"MatchKey", []reflect.Type{reflect.TypeOf([]byte(nil))}},
		{"Terms", []reflect.Type{reflect.TypeOf(""), reflect.TypeOf(false)}},
	} {
		m, ok := typ.MethodByName(tc.name)
		if !ok {
			t.Errorf("no accessor %s", tc.name)
			continue
		}
		// The receiver is the one input.
		if m.Type.NumIn() != 1 || m.Type.NumOut() != len(tc.out) {
			t.Errorf("%s has the signature %s", tc.name, m.Type)
			continue
		}
		for i, want := range tc.out {
			if m.Type.Out(i) != want {
				t.Errorf("%s returns %s at %d, want %s",
					tc.name, m.Type.Out(i), i, want)
			}
		}
	}
	for _, old := range []string{"UsageFromConsent", "IsUsageFromConsent"} {
		if _, ok := typ.MethodByName(old); ok {
			t.Errorf("the old name %s is still exposed", old)
		}
	}
}

// spec: identifier-layout.md, Envelope and package-surface.md, What a
// package exposes (reading and verifying are separate answers: a read takes
// no key, and an envelope with a signature of zeros still reads).
func TestPackage_ReadingAndVerifyingAreSeparate(t *testing.T) {
	fac := newTestFactory(t)
	unsigned := unsignedBytes(canonicalPayload(), dateBase, testDomain)
	raw := append(unsigned, make([]byte, testSignatureLength)...)

	f := mustRead(t)(FromByteArray(raw))

	assertCanonical(t, f)
	if ok, err := f.Verify(fac.publicPEM); ok || err != nil {
		t.Errorf("Verify = %v, %v; want false, nil", ok, err)
	}
	if s := f.SignatureStatus(fac.publicPEM); s != owid.SignatureInvalid {
		t.Errorf("signature status %s", s)
	}
}

// packageSource parses the non-test Go files of this package.
func packageSource(t *testing.T) []*ast.File {
	t.Helper()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		t.Fatal("no package source found")
	}
	return files
}

// returnsFodID reports whether a result list holds a FodID or a *FodID.
func returnsFodID(results *ast.FieldList) bool {
	if results == nil {
		return false
	}
	for _, field := range results.List {
		expr := field.Type
		if star, ok := expr.(*ast.StarExpr); ok {
			expr = star.X
		}
		if ident, ok := expr.(*ast.Ident); ok && ident.Name == "FodID" {
			return true
		}
	}
	return false
}

// spec: identifier-layout.md, Envelope (MUST create instances only by
// reading bytes that are already a complete envelope): the only exported
// functions that hand out a FodID are the three readers, and a FodID has no
// exported field a caller could fill in.
func TestPackage_InstancesComeOnlyFromReadingAnEnvelope(t *testing.T) {
	var makers []string
	for _, file := range packageSource(t) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !fn.Name.IsExported() {
				continue
			}
			if returnsFodID(fn.Type.Results) {
				makers = append(makers, fn.Name.Name)
			}
		}
	}
	sort.Strings(makers)
	want := "FromBase64,FromByteArray,FromOwid"
	if got := strings.Join(makers, ","); got != want {
		t.Errorf("functions returning a FodID: %s, want %s", got, want)
	}
	typ := reflect.TypeOf(FodID{})
	for i := 0; i < typ.NumField(); i++ {
		if typ.Field(i).IsExported() {
			t.Errorf("FodID has the exported field %s", typ.Field(i).Name)
		}
	}
}

// spec: package-surface.md, What a package does not expose (no raw flags
// byte, no offsets or lengths, no Terms index and no payload version).
func TestPackage_DoesNotExposeTheLayout(t *testing.T) {
	for _, file := range packageSource(t) {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || (gen.Tok != token.CONST && gen.Tok != token.VAR) {
				continue
			}
			for _, spec := range gen.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					// A status such as
					// ParseStatusInvalidTypePayloadLength names a refusal,
					// not a place in the layout.
					if strings.HasPrefix(name.Name, "ParseStatus") {
						continue
					}
					lower := strings.ToLower(name.Name)
					if name.IsExported() && (strings.Contains(lower, "offset") ||
						strings.Contains(lower, "length")) {
						t.Errorf("the layout value %s is exported", name.Name)
					}
				}
			}
		}
	}
	typ := reflect.TypeOf(&FodID{})
	for _, hidden := range []string{
		"Flags", "TermsIndex", "PayloadVersion", "HeaderLength",
	} {
		if _, ok := typ.MethodByName(hidden); ok {
			t.Errorf("FodID exposes %s", hidden)
		}
	}
}
