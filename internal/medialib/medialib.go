// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package medialib stores accepted uploads, which nothing did.
//
// `quilzo media add photo.jpg --alt "..."` printed "accepted", wrote an audit
// record, and threw the bytes away. There was no library, nothing served the
// file, and no page could refer to it. The validation was real and thorough —
// magic bytes, a full decode, format-specific size caps, metadata stripping —
// and then the result went nowhere. A validator with an upload's name on it.
//
// That was findable only by trying to use the feature rather than by reading
// its tests, all of which passed: internal/media was correct about everything
// it claimed to do, and storing files was not one of those things.
//
// # Where files go
//
//	<dir>/<aa>/<bb>/<id>        the bytes, exactly as accepted
//	<dir>/<aa>/<bb>/<id>.json   what they are
//
// Two levels of shard from the id's own first four characters, the same shape
// the record store uses and for the same reason: the id is the SHA-256 of the
// bytes, so it is uniform, the shards fill evenly, and a directory listing
// never has to hold the whole library.
//
// There is no index file. The library is what is on disk, derived by walking
// it, because an index is a second thing to keep true and the first time it
// disagrees with the directory nobody knows which one is lying — the same
// argument that keeps the collection list out of a registry.
//
// # Deduplication is free
//
// The id is the hash of the content, so the same photograph uploaded twice is
// stored once and the second upload is a no-op that returns the first one's
// id. Nothing has to detect that; it is what content addressing is.
package medialib

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/media"
)

// Library is a directory of accepted uploads.
type Library struct {
	dir string
	// Options are the encoding choices renditions are made with. The zero
	// value is the pipeline's own defaults, which is what every caller wants
	// unless it has a reason.
	Options media.Options
	// Warnings names what was stored with something missing — a picture whose
	// narrower copies could not be made, for instance. A file is never lost to
	// a failed optimisation, and silently losing the optimisation is how
	// somebody spends an afternoon wondering why one image is heavy.
	Warnings []string
	// statMemo remembers what Stat read. See statcache.go for why the id is
	// not a safe key on its own.
	statMemo
}

// reID matches what media.Accept produces: a SHA-256 in lowercase hex.
//
// Checked before an id becomes a path, every time, because an id that reaches
// the filesystem unvalidated is a traversal. The id is server-generated, so
// this can only fail on input somebody supplied — which is exactly when it
// matters.
var reID = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ValidID reports whether a string can address a file.
func ValidID(id string) error {
	if !reID.MatchString(id) {
		return fmt.Errorf("%q is not a media id: 64 hexadecimal characters", id)
	}
	return nil
}

// Open prepares a library, creating the directory if it is not there.
func Open(dir string) (*Library, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Library{dir: dir}, nil
}

// Dir is where the library lives.
func (l *Library) Dir() string { return l.dir }

func (l *Library) path(id string) string {
	return filepath.Join(l.dir, id[0:2], id[2:4], id)
}

// Put stores a file that has already been accepted.
//
// It takes a media.File rather than raw bytes and a name, so it cannot be
// called on anything that has not been through validation. Storing first and
// validating later is the ordering that puts a polyglot on disk.
func (l *Library) Put(f media.File, body []byte) error {
	if err := ValidID(f.ID); err != nil {
		return err
	}
	// The id has to be the hash of what is being written, or every integrity
	// check downstream verifies a claim about a file that is not there. Accept
	// computes it; this catches a caller who edited the bytes afterwards.
	if got, err := media.Accept(f.Name, body, timeOf(f)); err != nil {
		return fmt.Errorf("refusing to store bytes that no longer validate: %w", err)
	} else if got.ID != f.ID {
		return fmt.Errorf(
			"the record says %s and the bytes hash to %s; storing them under "+
				"the record's id would file the content under a name that is "+
				"not its address", f.ID[:12], got.ID[:12])
	}

	// A file is not made from itself. Every reader that follows what a
	// file was made from follows it until it stops.
	if f.EditOf == f.ID || f.RenditionOf == f.ID {
		return fmt.Errorf("%s names itself as the file it was made from", ShortID(f.ID))
	}

	// Dropped before anything is written, not after. A write that fails
	// half-way through must not leave the memo holding what the file said
	// before it — and "before" is the only moment at which that is certain.
	l.forget(f.ID)

	p := l.path(f.ID)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	// Written to a temporary name and renamed, so a reader never sees a
	// half-written image. The bytes are immutable once placed, which is what
	// makes that safe.
	if err := writeAtomic(p, body, 0o600); err != nil {
		return err
	}

	// The narrower copies, made here because here is the one place every
	// interface passes through.
	//
	// Three interfaces upload files — the command line, the admin and the chat
	// bot — and each one optimises the original its own way. Generating
	// renditions in each would have been three implementations of the same
	// thing and, on past form, two of them would drift; the type gate for
	// records is in collection.Put for exactly this reason. So it is here: an
	// upload through any surface gets the same set, and a page written against
	// any of them can offer a phone a picture its screen can use.
	// What a recording turns out to be, and a still from it.
	//
	// Here for the reason the renditions are here: this is the one place every
	// interface passes through, and three surfaces each working out a video's
	// dimensions their own way would be three implementations of the same
	// thing with two of them drifting.
	//
	// Both are best-effort and both are silent when the tools are absent. A
	// store without ffmpeg holds the same recordings and says so once, rather
	// than failing an upload over an optimisation. See media.Probe.
	if f.Kind == media.Video {
		l.describe(&f, body)
	}

	if rends, rerr := l.renditions(f, body); rerr == nil {
		f.Renditions = rends
	} else {
		// Not fatal. A picture with no narrower copies is the picture this
		// library stored before renditions existed, and refusing the upload
		// because a resize failed would lose the file over an optimisation.
		l.Warnings = append(l.Warnings, fmt.Sprintf(
			"%s was stored without narrower copies: %v", f.Name, rerr))
	}

	meta, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(p+".json", append(meta, '\n'), 0o600)
}

// renditions makes and stores the narrower copies of one image.
//
// Each is a file in its own right — decoded, hashed and recorded like any
// upload — because that is the only kind of thing this library holds. They are
// written directly rather than through Put: a rendition of a rendition is a
// smaller picture nobody asked for, and the recursion has to stop somewhere
// obvious.
// describe fills in what a recording is, and stores a still from it.
//
// Failures are warnings rather than errors. A video whose dimensions could not
// be read is the video this library stored before anything could read them,
// and refusing the upload over a poster frame would lose the recording to an
// optimisation.
func (l *Library) describe(f *media.File, body []byte) {
	if sh, known, err := media.Probe(f.Format, body); err != nil {
		l.Warnings = append(l.Warnings, fmt.Sprintf(
			"%s was stored without its dimensions: %v", f.Name, err))
	} else if known {
		f.Width, f.Height, f.Seconds = sh.Width, sh.Height, sh.Seconds
		// Whether it has sound, which the accessibility gate asks: a
		// recording with none needs a text alternative rather than a
		// captions track (see media.File.Sound).
		sound := sh.Sound
		f.Sound = &sound
	}

	// A moment in rather than the first frame, because the first frame of a
	// recording is very often black and a poster nobody can see is the thing
	// this replaces. A second in, or the middle of anything shorter.
	at := 1.0
	if f.Seconds > 0 && f.Seconds < 2 {
		at = f.Seconds / 2
	}
	still, err := media.PosterFrom(f.Format, body, at)
	if err != nil {
		l.Warnings = append(l.Warnings, fmt.Sprintf(
			"%s was stored without a poster frame: %v", f.Name, err))
		return
	}
	if len(still) == 0 {
		// No ffmpeg. Not a warning: it is a configuration, and saying so on
		// every upload would be noise somebody learns to scroll past.
		return
	}

	poster, aerr := media.Accept(posterName(*f), still, time.Unix(timeOf(*f).Unix(), 0))
	if aerr != nil {
		l.Warnings = append(l.Warnings, fmt.Sprintf(
			"%s: the extracted frame was not a picture this can store: %v",
			f.Name, aerr))
		return
	}
	// Described as what it is. An image cannot be used on a page without a
	// description, and a poster arrives without anybody having looked at it —
	// so this says where it came from rather than what is in it, which is
	// true and is a starting point somebody can improve.
	poster.Alt = "A still from " + displayOf(*f)
	poster.PosterOf = f.ID
	poster.Rights = f.Rights
	// A still from a generated recording is generated. Same rule as a crop:
	// dropping it here would be a way to launder generated content into an
	// undeclared file.
	poster.Origin = f.Origin
	poster.Source = f.Source
	poster.UploadedBy = f.UploadedBy

	// Through Put, so the poster gets its own narrower copies. It is a
	// picture, so this does not come back here.
	if err := l.Put(poster, still); err != nil {
		l.Warnings = append(l.Warnings, fmt.Sprintf(
			"%s: the poster frame could not be stored: %v", f.Name, err))
		return
	}
	f.Poster = poster.ID
}

// posterName gives the still a name somebody can recognise beside its
// recording: RECORDING-still.png. It was RECORDING-poster.png, which is what
// somebody names the poster they upload for a recording, so the library
// listed two pictures of one name at two sizes.
func posterName(f media.File) string {
	base := displayOf(f)
	if i := strings.LastIndex(base, "."); i > 0 {
		base = base[:i]
	}
	return base + "-still.png"
}

// displayOf is a file's name, or its short id when it has none.
func displayOf(f media.File) string {
	if f.Name != "" {
		return f.Name
	}
	return ShortID(f.ID)
}

func (l *Library) renditions(parent media.File, body []byte) ([]media.Rendition, error) {
	if parent.Kind != media.Image {
		return nil, nil
	}
	made, err := media.Renditions(string(parent.Format), body, l.Options)
	if err != nil {
		return nil, err
	}
	out := make([]media.Rendition, 0, len(made))
	for _, m := range made {
		// The parent's name without its extension, then the width, then the
		// rendition's own extension — which may differ, because a resized PNG
		// photograph is smaller as a JPEG.
		stem := strings.TrimSuffix(parent.Name, filepath.Ext(parent.Name))
		name := fmt.Sprintf("%s-%dw%s", stem, m.Width, extensionFor(m.Format))
		f, aerr := media.Accept(name, m.Body, timeOf(parent))
		if aerr != nil {
			return nil, aerr
		}
		// Described as its parent is. A rendition is the same picture, so the
		// same description is the true one — and an image with no description
		// is refused at publish, which would make a rendition unusable.
		f.Alt = parent.Alt
		f.Rights = parent.Rights
		f.Source = parent.Source
		// The same argument applies to where it came from, and this was the
		// one field it was not applied to. A narrower copy of a picture a
		// model made is still a picture a model made — and the narrow copy is
		// the file a phone actually downloads, so leaving it undeclared lost
		// the disclosure on the version most people receive.
		f.Origin = parent.Origin
		f.RenditionOf = parent.ID

		l.forget(f.ID)
		q := l.path(f.ID)
		if err := os.MkdirAll(filepath.Dir(q), 0o700); err != nil {
			return nil, err
		}
		if err := writeAtomic(q, m.Body, 0o600); err != nil {
			return nil, err
		}
		meta, merr := json.MarshalIndent(f, "", "  ")
		if merr != nil {
			return nil, merr
		}
		if err := writeAtomic(q+".json", append(meta, '\n'), 0o600); err != nil {
			return nil, err
		}
		out = append(out, media.Rendition{
			Width: m.Width, ID: f.ID, Size: int64(len(m.Body)),
			Format: m.Format,
		})
	}
	return out, nil
}

// extensionFor names a rendition so media.Accept picks the right decoder hint.
func extensionFor(format string) string {
	switch format {
	case "jpeg":
		return ".jpg"
	case "png":
		return ".png"
	case "gif":
		return ".gif"
	case "webp":
		return ".webp"
	}
	return ""
}

// Get returns a file and its bytes.
//
// The id is checked here as well as in Stat, which is not redundant in the way
// it looks. Reading a path built from an id is safe because the id has been
// matched against ^[0-9a-f]{64}$ — and before this the only thing performing
// that match was Stat, called at the top for its metadata. Somebody
// reordering these two lines, or skipping Stat to avoid reading the record
// twice, would remove a path-traversal guard while appearing to make the
// function faster.
//
// A guard that is load-bearing should be next to the thing it guards.
func (l *Library) Get(id string) (media.File, []byte, error) {
	if err := ValidID(id); err != nil {
		return media.File{}, nil, err
	}
	f, err := l.Stat(id)
	if err != nil {
		return media.File{}, nil, err
	}
	body, err := os.ReadFile(l.path(id))
	if err != nil {
		return media.File{}, nil, err
	}
	return f, body, nil
}

// Open returns what a file is and a handle on its bytes.
//
// # Why this exists beside Get
//
// Because Get reads the whole file, and for a range request that is
// pathological rather than merely wasteful. A player asking for two bytes of a
// half-gigabyte recording — which is exactly what Safari does before it will
// play anything — made this program read five hundred and twelve megabytes
// into the heap to answer with two. Ten viewers seeking around one film is ten
// copies of it resident.
//
// It was not an oversight in a handler. It was in the shape of the lookup: a
// function returning []byte cannot answer any other way, so every caller
// inherited it. Hence a second question rather than a fixed handler.
//
// # Why the caller closes it
//
// Because the caller is a handler that hands the reader to http.ServeContent
// and cannot return until that is done. A library that closed it would be
// closing a file somebody is still reading; a library that read it all so it
// could close it would be Get.
//
// The identifier is validated first, as it is everywhere here: this is the
// one function that turns a name from a URL into an open file descriptor, and
// "the caller checked" is a property of the current caller.
func (l *Library) Open(id string) (media.File, *os.File, error) {
	if err := ValidID(id); err != nil {
		return media.File{}, nil, err
	}
	f, err := l.Stat(id)
	if err != nil {
		return media.File{}, nil, err
	}
	h, err := os.Open(l.path(id))
	if err != nil {
		return media.File{}, nil, err
	}
	return f, h, nil
}

// Arriving settles an upload against what the library already holds.
//
// The library is content-addressed, so a second upload of the same picture
// is the same file, and storing the upload's record over it replaced the
// first person's description on every page that used it (or, ticked
// decorative, erased it), took its rights, origin and focus with it, and
// said only "stored". So a file already here keeps its record: arriving is
// what to store, was the record already here, and here whether there was
// one. replaceAlt is the uploader asking, explicitly, for their description
// to replace the one it has, which is the only change an upload of the same
// bytes makes.
//
// Here means the bytes as well as the record. A record whose bytes are gone
// (a folder copied without them, a file removed by hand) was taken for a
// file already here, so the upload that used to put a broken picture back
// stored nothing and said it was kept as it was. Such an upload is stored as
// a new file is, which is what puts the bytes back.
func (l *Library) Arriving(f media.File, replaceAlt bool) (arriving, was media.File, here bool) {
	was, err := l.Stat(f.ID)
	if err != nil {
		return f, media.File{}, false
	}
	if _, err := os.Stat(l.path(f.ID)); err != nil {
		return f, media.File{}, false
	}
	arriving = was
	if replaceAlt {
		arriving.Alt = f.Alt
	}
	return arriving, was, true
}

// AlreadyHere says that an upload named name was a file the library holds,
// and what it is now described as, for every surface that uploads to say
// the same.
func AlreadyHere(name string, was, now media.File) string {
	described := func(f media.File) string {
		if f.Alt == "" {
			return "no description"
		}
		return fmt.Sprintf("the description %q", f.Alt)
	}
	if was.Alt == now.Alt {
		return fmt.Sprintf("%s is already in the library as %s, with %s, and is kept as it was",
			name, displayOf(was), described(was))
	}
	return fmt.Sprintf("%s is already in the library as %s; it now has %s instead of %s, wherever it is used",
		name, displayOf(was), described(now), described(was))
}

// Stat returns what a file is, without reading it.
func (l *Library) Stat(id string) (media.File, error) {
	if err := ValidID(id); err != nil {
		return media.File{}, err
	}
	p := l.path(id) + ".json"

	// The stat comes first, because it is both the existence check and the
	// thing that decides whether what was remembered is still true.
	info, err := os.Stat(p)
	if os.IsNotExist(err) {
		return media.File{}, fmt.Errorf("there is no file %s here", id[:12])
	}
	if err != nil {
		return media.File{}, err
	}
	if f, ok := l.remembered(id, info); ok {
		return f, nil
	}

	body, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		return media.File{}, fmt.Errorf("there is no file %s here", id[:12])
	}
	if err != nil {
		return media.File{}, err
	}
	var f media.File
	if err := json.Unmarshal(body, &f); err != nil {
		return media.File{}, fmt.Errorf("%s: %w", id[:12], err)
	}
	// Remembered under the fingerprint from before the read, not after. A
	// write that landed in between therefore leaves a fingerprint that no
	// longer matches, and the next reader does the work again — which is the
	// safe direction to be wrong in.
	l.remember(id, f, info)
	return f, nil
}

// List returns everything in the library, newest first.
//
// A walk, and said plainly: there is no index, so this reads one small JSON
// file per stored asset. That is fine for the libraries a single node holds
// and it is the honest cost of not keeping a second copy of the truth.
func (l *Library) List() ([]media.File, error) {
	var out []media.File
	err := filepath.WalkDir(l.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(p, ".json") {
			return nil
		}
		body, err := os.ReadFile(p)
		if err != nil {
			// One unreadable record must not make the library unreadable. A
			// listing that fails entirely tells somebody their files are gone
			// when one row is damaged.
			return nil
		}
		var f media.File
		if json.Unmarshal(body, &f) != nil {
			return nil
		}
		out = append(out, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UploadedAt != out[j].UploadedAt {
			return out[i].UploadedAt > out[j].UploadedAt
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Remove deletes a file.
//
// The bytes go. This is not the content store — there is no history here to
// preserve and no ref pointing at it, and keeping every image anybody ever
// uploaded forever is how a media library becomes the reason a disk fills up.
// A page still referring to the id gets a 404, which is visible, rather than
// an image that silently changed.
func (l *Library) Remove(id string) error {
	if err := ValidID(id); err != nil {
		return err
	}
	l.forget(id)
	p := l.path(id)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return fmt.Errorf("there is no file %s here", id[:12])
	}
	if err := os.Remove(p); err != nil {
		return err
	}
	return os.Remove(p + ".json")
}

// Total reports how much the library holds.
func (l *Library) Total() (files int, bytes int64, err error) {
	all, err := l.List()
	if err != nil {
		return 0, 0, err
	}
	for _, f := range all {
		bytes += f.Size
	}
	return len(all), bytes, nil
}

// timeOf is the moment the record was stamped with, used when re-accepting to
// check the hash. Any instant would do — the id is the hash of the bytes and
// nothing else — but reusing the record's own makes the check deterministic
// rather than dependent on when it happened to run.
func timeOf(f media.File) time.Time { return time.Unix(f.UploadedAt, 0) }

func writeAtomic(path string, body []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
