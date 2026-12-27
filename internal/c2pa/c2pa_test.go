// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package c2pa

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/big"
	"testing"
	"time"
)

func signer(t testing.TB) ([][]byte, ed25519.PrivateKey, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "Quilzo test signer"},
		NotBefore:    time.Unix(1787000000, 0),
		NotAfter:     time.Unix(1887000000, 0),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	return [][]byte{der}, priv, pub
}

func samplePNG(t testing.TB) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for x := 0; x < 16; x++ {
		for y := 0; y < 16; y++ {
			img.Set(x, y, color.RGBA{uint8(x * 16), uint8(y * 16), 0x40, 0xff})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func sampleJPEG(t testing.TB) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func claim() Claim {
	return Claim{
		Title:             "meadow.png",
		Format:            "image/png",
		DigitalSourceType: "trainedAlgorithmicMedia",
		SoftwareAgent:     "Quilzo",
		Author:            "Rashik",
		Model:             "claude-opus-5",
		Instruction:       "a meadow at dusk",
		When:              time.Unix(1787000000, 0),
	}
}

// The round trip, and the reason the whole package exists: a file goes out
// carrying a claim, and a reader who was not there can check it.
func TestAManifestSurvivesTheRoundTrip(t *testing.T) {
	chain, priv, pub := signer(t)
	original := samplePNG(t)

	out, err := Embed(original, claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}

	got, err := Verify(out, pub)
	if err != nil {
		t.Fatalf("a manifest this program wrote does not verify: %v", err)
	}
	if got.Title != "meadow.png" {
		t.Errorf("title is %q", got.Title)
	}
	if got.DigitalSourceType != "trainedAlgorithmicMedia" {
		t.Errorf("source type is %q, want trainedAlgorithmicMedia",
			got.DigitalSourceType)
	}
	if !got.GeneratedByModel() {
		t.Error("a trainedAlgorithmicMedia manifest does not report as " +
			"model-generated, which is the marking Article 50 requires")
	}
	if got.Model != "claude-opus-5" || got.Instruction != "a meadow at dusk" {
		t.Errorf("model is %q and instruction %q", got.Model, got.Instruction)
	}
	if got.Author != "Rashik" {
		t.Errorf("author is %q", got.Author)
	}
}

// The file still has to be the file. A manifest that made the image
// undecodable would be a provenance record nobody could afford to keep.
func TestTheImageStillDecodes(t *testing.T) {
	chain, priv, _ := signer(t)

	out, err := Embed(samplePNG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("a PNG carrying a manifest no longer decodes: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 16 || b.Dy() != 16 {
		t.Errorf("the image is %v", b)
	}

	j, err := Embed(sampleJPEG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(j)); err != nil {
		t.Fatalf("a JPEG carrying a manifest no longer decodes: %v", err)
	}
}

func TestAJPEGManifestSurvivesTheRoundTrip(t *testing.T) {
	chain, priv, pub := signer(t)
	c := claim()
	c.Format, c.Title = "image/jpeg", "meadow.jpg"

	out, err := Embed(sampleJPEG(t), c, chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(out, pub)
	if err != nil {
		t.Fatalf("a JPEG manifest does not verify: %v", err)
	}
	if got.Title != "meadow.jpg" {
		t.Errorf("title is %q", got.Title)
	}
}

// (3) The binding. Change one pixel and the manifest stops applying.
func TestChangingThePixelsBreaksTheManifest(t *testing.T) {
	chain, priv, pub := signer(t)

	out, err := Embed(samplePNG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	// Find the image data and flip a byte in it.
	at := len(pngMagic)
	for {
		length := int(binary.BigEndian.Uint32(out[at : at+4]))
		if string(out[at+4:at+8]) == "IDAT" {
			out[at+9] ^= 0xff
			break
		}
		at += 12 + length
	}

	if _, err := Verify(out, pub); err == nil {
		t.Fatal("a manifest verified against an image whose pixels changed " +
			"after it was signed")
	}
}

// (4) The check that is easy to leave out, and without which a manifest
// validates against anything.
//
// The attack: take a signed file, widen the claimed exclusion so the hash
// covers less of it, and the manifest travels onto content it never described.
// Here the exclusion is simply moved to a range that is not where the manifest
// sits, which is the same fault in its simplest form.
func TestAnExclusionThatIsNotWhereTheManifestSitsIsRefused(t *testing.T) {
	chain, priv, pub := signer(t)
	original := samplePNG(t)

	at, err := pngInsertPoint(original)
	if err != nil {
		t.Fatal(err)
	}

	// A manifest built claiming to be somewhere it is not: the hash is honest
	// about that range, so every check except the placement one passes.
	c := claim()
	store, err := c.build(original, []exclusion{{start: at, length: 4}}, chain, priv, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := append(append(append([]byte{}, original[:at]...),
		pngChunkBytes(store)...), original[at:]...)

	_, err = Verify(out, pub)
	if err == nil {
		t.Fatal("a manifest excluding a range it does not occupy verified.\n" +
			"  The hash then covers fewer bytes than the file has, and the " +
			"manifest\n  can be moved onto content it never described.")
	}
	if !bytes.Contains([]byte(err.Error()), []byte("excludes bytes")) {
		t.Errorf("refused, but for the wrong reason: %v", err)
	}
}

// (1) The signature. A manifest signed by somebody else is somebody else's.
func TestAManifestSignedByAnotherKeyIsRefused(t *testing.T) {
	chain, priv, _ := signer(t)
	_, _, otherPub := signer(t)

	out, err := Embed(samplePNG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(out, otherPub); err == nil {
		t.Fatal("a manifest verified against a key that did not sign it")
	}
}

// (2) An assertion swapped after signing, under the same label.
//
// The claim commits to each assertion by the hash of its bytes, so changing
// one changes what a reader is told without changing what was signed. This
// edits the actions assertion in place: a file that says a person drew it when
// the signer said a model did.
func TestAnAssertionChangedAfterSigningIsRefused(t *testing.T) {
	chain, priv, pub := signer(t)

	out, err := Embed(samplePNG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	// Same length, so nothing else about the file shifts.
	from := []byte("trainedAlgorithmicMedia")
	to := []byte("humanEditsAlgorithmXXXX")
	if len(from) != len(to) {
		t.Fatal("the replacement has to be the same length")
	}
	i := bytes.Index(out, from)
	if i < 0 {
		t.Fatal("the source type is not in the file to change")
	}
	copy(out[i:], to)

	if _, err := Verify(out, pub); err == nil {
		t.Fatal("an assertion changed after signing was accepted, so what a " +
			"reader is told is not what the signer said")
	}
}

// A file that already carries a manifest is left alone rather than overwritten.
func TestAFileThatAlreadyHasAManifestIsNotOverwritten(t *testing.T) {
	chain, priv, _ := signer(t)

	out, err := Embed(samplePNG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Embed(out, claim(), chain, priv); err == nil {
		t.Fatal("embedding over an existing manifest discarded a provenance " +
			"record this program did not write")
	}
}

// Determinism, because the bytes are signed. Two runs over the same input have
// to produce the same file, or a rebuild looks like a tampered one.
func TestTwoRunsProduceTheSameBytes(t *testing.T) {
	chain, priv, _ := signer(t)
	in := samplePNG(t)

	a, err := Embed(in, claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Embed(in, claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Error("two runs over the same input produced different files")
	}
}

// An unsigned file is not a file with a bad manifest. Most images have none,
// and saying so plainly is what lets a caller tell the difference.
func TestAFileWithNoManifestSaysSo(t *testing.T) {
	_, _, pub := signer(t)
	if _, err := Verify(samplePNG(t), pub); err == nil {
		t.Fatal("a file with no manifest verified")
	}
}

// The framing check a round trip cannot make.
//
// A JPEG APP11 segment declares the JUMBF box's length in its first four bytes
// after the packet header, and a reader compares that against how much data
// the segment actually holds. Padding written after the store rather than
// inside it left those disagreeing: every reader but this one rejected the
// segment, and this one accepted it because it repeated the writer's mistake.
//
// exiftool caught it. This keeps it caught.
func TestTheJPEGSegmentDeclaresItsOwnLength(t *testing.T) {
	chain, priv, _ := signer(t)
	c := claim()
	c.Format = "image/jpeg"

	out, err := Embed(sampleJPEG(t), c, chain, priv)
	if err != nil {
		t.Fatal(err)
	}

	at := 2
	for out[at] == 0xff && out[at+1] != jpegAPP11 {
		at += 2 + int(binary.BigEndian.Uint16(out[at+2:at+4]))
	}
	if out[at+1] != jpegAPP11 {
		t.Fatal("no APP11 segment")
	}
	segLen := int(binary.BigEndian.Uint16(out[at+2 : at+4]))
	// Payload after marker(2) + length(2) + CI(2) + instance(2) + sequence(4).
	payload := out[at+12 : at+2+segLen]
	if len(payload) < 8 {
		t.Fatal("the segment holds no box")
	}
	lbox := int(binary.BigEndian.Uint32(payload[:4]))
	if lbox != len(payload) {
		t.Errorf("the JUMBF box declares %d bytes and the segment carries "+
			"%d.\n  Every reader that checks one against the other refuses "+
			"the segment.", lbox, len(payload))
	}
	if kind := string(payload[4:8]); kind != "jumb" {
		t.Errorf("the segment's box is %q, not a superbox", kind)
	}
}

// The same property for PNG: the chunk holds exactly one box.
func TestThePNGChunkHoldsOneBox(t *testing.T) {
	chain, priv, _ := signer(t)

	out, err := Embed(samplePNG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := extractPNG(out)
	if err != nil {
		t.Fatal(err)
	}
	lbox := int(binary.BigEndian.Uint32(data[:4]))
	if lbox != len(data) {
		t.Errorf("the JUMBF box declares %d bytes and the chunk carries %d",
			lbox, len(data))
	}
}

// A file nobody declared a source for still gets a manifest, and the manifest
// does not invent one.
//
// The tempting default is digitalCapture, the term for a photograph. Signing
// that because a field was blank would put a claim about a camera on a
// drawing, with this site's name on it.
func TestAnUndeclaredSourceIsNotGuessedAt(t *testing.T) {
	chain, priv, pub := signer(t)
	c := claim()
	c.DigitalSourceType, c.Model, c.Instruction = "", "", ""

	out, err := Embed(samplePNG(t), c, chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(out, pub)
	if err != nil {
		t.Fatal(err)
	}
	if got.DigitalSourceType != "" {
		t.Errorf("an undeclared source became %q", got.DigitalSourceType)
	}
	if got.GeneratedByModel() {
		t.Error("an undeclared source reports as model-generated")
	}
	if got.Title != "meadow.png" {
		t.Error("the manifest lost the rest of the claim")
	}
}

// A derivative names the file it came from, by the hash of that file's bytes.
//
// "Derived from something" is a claim no verifier can test. Naming the source
// by content hash is one anybody holding the original can check, which is the
// difference between a provenance chain and a label.
func TestADerivativeNamesWhatItCameFrom(t *testing.T) {
	chain, priv, pub := signer(t)
	original := samplePNG(t)
	parent := sha256.Sum256(original)

	c := claim()
	c.Title = "meadow-480w.png"
	c.DerivedFrom = parent[:]
	c.ParentTitle = "meadow.png"

	out, err := Embed(original, c, chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(out, pub)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.DerivedFrom, parent[:]) {
		t.Errorf("the manifest names parent %x, want %x",
			got.DerivedFrom, parent[:])
	}
	if got.ParentTitle != "meadow.png" {
		t.Errorf("the parent is called %q", got.ParentTitle)
	}
	// The content's origin survives the resize. A narrower copy of a picture a
	// model made is still a picture a model made.
	if !got.GeneratedByModel() {
		t.Error("a resize of model-generated content stopped declaring it")
	}
}

// The ingredient is signed like everything else: changing what a file claims
// to be derived from must break the manifest.
//
// Otherwise the binding is decoration — an attacker could point a genuine
// manifest at a different original and the chain would still appear intact.
func TestChangingTheParentBreaksTheManifest(t *testing.T) {
	chain, priv, pub := signer(t)
	original := samplePNG(t)
	parent := sha256.Sum256(original)

	c := claim()
	c.DerivedFrom = parent[:]
	c.ParentTitle = "meadow.png"
	out, err := Embed(original, c, chain, priv)
	if err != nil {
		t.Fatal(err)
	}

	// Flip a byte of the parent hash where it sits in the file.
	at := bytes.Index(out, parent[:])
	if at < 0 {
		t.Fatal("the parent hash is not in the file to change")
	}
	out[at] ^= 0xff

	if _, err := Verify(out, pub); err == nil {
		t.Fatal("the file was repointed at a different original and the " +
			"manifest still verified, so the binding proves nothing")
	}
}

// An original carries no ingredient, and says so by absence rather than by a
// self-reference.
func TestAnOriginalHasNoIngredient(t *testing.T) {
	chain, priv, pub := signer(t)

	out, err := Embed(samplePNG(t), claim(), chain, priv)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Verify(out, pub)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.DerivedFrom) != 0 {
		t.Errorf("an original claims to be derived from %x", got.DerivedFrom)
	}
}

// Read answers without a key, and says that is what it did.
//
// A foreign manifest is signed by a key this program does not hold and cannot
// look up, so the choice is between reading it unverified and not reading it
// at all. Three of the four checks need no key and they are the ones that say
// the manifest describes these bytes.
func TestReadAnswersWithoutAKeyAndSaysSo(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := Embed(samplePNG(t), Claim{
		Title: "a picture", Format: "image/png",
		DigitalSourceType: "trainedAlgorithmicMedia", Author: "somebody",
	}, [][]byte{{1, 2, 3}}, priv)
	if err != nil {
		t.Fatal(err)
	}

	read, err := Read(signed)
	if err != nil {
		t.Fatalf("a manifest this program wrote could not be read: %v", err)
	}
	if read.Signed {
		t.Error("Read reported a checked signature, which it did not check")
	}
	if read.DigitalSourceType != "trainedAlgorithmicMedia" {
		t.Errorf("it read %q", read.DigitalSourceType)
	}

	full, err := Verify(signed, pub)
	if err != nil {
		t.Fatal(err)
	}
	if !full.Signed {
		t.Error("Verify did not mark the statement as signed")
	}
}

// The checks that need no key still run, so Read is not "believe anything".
//
// A manifest moved onto different pixels is the attack the hard binding
// exists to stop, and it is stopped without knowing who signed anything.
func TestReadStillRefusesAManifestThatDoesNotDescribeTheFile(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := Embed(samplePNG(t), Claim{
		Title: "a picture", Format: "image/png", Author: "somebody",
	}, [][]byte{{1, 2, 3}}, priv)
	if err != nil {
		t.Fatal(err)
	}
	// Change a byte of the image data, well past the manifest.
	tampered := append([]byte{}, signed...)
	tampered[len(tampered)-24] ^= 0xFF

	if st, err := Read(tampered); err == nil {
		t.Errorf("a manifest describing different pixels was read as fine: %+v", st)
	}
}

// Verify with no key is a refusal, not a quiet downgrade.
//
// A caller that reaches Verify with an empty key has lost its key somewhere,
// and answering the weaker question under the name of the stronger one is how
// an unverified statement ends up being treated as proof.
func TestVerifyWithoutAKeyIsRefused(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := Embed(samplePNG(t), Claim{
		Title: "a picture", Format: "image/png", Author: "somebody",
	}, [][]byte{{1, 2, 3}}, priv)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(signed, nil); err == nil {
		t.Error("Verify accepted an empty key")
	}
}

// What a picture says about itself comes with the picture, from anybody. A
// length no file can have, a number too low to hold and a map that says one
// thing twice are refused, and none of them stops the program.
func TestAValueThatCannotBeIsRefused(t *testing.T) {
	most := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	for what, b := range map[string][]byte{
		"a list longer than any file":  append([]byte{0x9b}, most...),
		"a map longer than any file":   append([]byte{0xbb}, most...),
		"a number lower than any held": append([]byte{0x3b}, most...),
		"a name said twice":            {0xa2, 0x61, 'a', 0x01, 0x61, 'a', 0x02},
	} {
		if v, err := Decode(b); err == nil {
			t.Errorf("%s was read as %#v", what, v)
		}
	}
	if v, err := Decode([]byte{0xa2, 0x61, 'a', 0x01, 0x61, 'b', 0x82, 0x20, 0x02}); err != nil {
		t.Errorf("an honest one: %#v %v", v, err)
	}
}
