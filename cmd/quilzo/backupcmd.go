// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/upkeep"
	"github.com/quilzo/quilzo/internal/vault"
)

// Backups of the whole store (internal/backup).
//
//	quilzo backup key                       a new backup key, printed once
//	quilzo backup create FILE [--templates DIR]
//	quilzo backup verify FILE
//	quilzo backup restore FILE --into DIR
//
// The key comes from QUILZO_BACKUP_KEY, or the file QUILZO_BACKUP_KEY_FILE
// names; never from the command line. With backup.dir set, the admin
// server makes one a day, checks it, and keeps backup.keep of them.

const (
	backupKeyEnv     = "QUILZO_BACKUP_KEY"
	backupKeyFileEnv = "QUILZO_BACKUP_KEY_FILE"
)

// backupKey is the key backups are made and read with.
func backupKey() ([]byte, error) {
	v := os.Getenv(backupKeyEnv)
	if v == "" {
		if f := os.Getenv(backupKeyFileEnv); f != "" {
			b, err := atomicfile.Read(f)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", backupKeyFileEnv, err)
			}
			v = string(b)
		}
	}
	if strings.TrimSpace(v) == "" {
		return nil, fmt.Errorf("no backup key: set %s, or %s to a file holding it (quilzo backup key makes one)",
			backupKeyEnv, backupKeyFileEnv)
	}
	return backup.DecodeKey(v)
}

// backupSources are the files a backup of this store holds: the store, its
// history's objects last, and the layouts beside it. What is saved while they
// are written is found by listing them again (sourcesAgain), so every pointer
// taken points at an object taken too.
//
// Not a backup kept among them, which is no part of the store. Each was
// collected with the rest, so with backup.dir inside the store, or a backup
// written into it by hand, every backup held all the earlier ones, and the
// daily backup doubled in size each day until the disk was full.
func backupSources(root, templates string) ([]backup.Source, error) {
	skip := func(rel string) bool {
		switch rel {
		case "tmp", "connect-pending":
			return true
		case credentialKeyFile, credentialKeyFile + ".lock", credentialKeyFile + ".other":
			// The key beside what it seals. A backup with both is a way into
			// everybody's connected accounts for whoever it reaches.
			return true
		case copiedKeys:
			return true // given by keysForCopy, and never as a file of the store
		}
		// The browser agents use is downloaded, and is again where it is
		// wanted; who may use it for what was decided here, and is kept.
		if strings.HasPrefix(rel, "browser/") && rel != "browser/grants.json" {
			return true
		}
		// Nor what a write that was stopped left, which may be that key.
		if atomicfile.Temp(filepath.Base(filepath.FromSlash(rel))) {
			return true
		}
		// The history's objects are the store's own format, never a backup,
		// and are not opened twice to be told so.
		return !strings.HasPrefix(rel, "objects/") && isBackupFile(filepath.Join(root, filepath.FromSlash(rel)))
	}
	// What is large and never changes comes last: it takes longest to be
	// sent, and all that names it is then read at one time.
	srcs, err := backup.Collect(root, "store", skip, "media", "objects")
	if err != nil {
		return nil, err
	}
	// What the letterbox was told is here goes before what is here. The other
	// way round, a message that comes while the copy is made would be said to
	// be in it, and would not be.
	if i := slices.IndexFunc(srcs, func(s backup.Source) bool { return s.Path == "store/letterbox/state.json" }); i > 0 {
		state := srcs[i]
		srcs = slices.Insert(slices.Delete(srcs, i, i+1), 0, state)
	}
	srcs = append(srcs, keysForCopy(root)...)
	if templates != "" {
		if fi, err := os.Stat(templates); err == nil && fi.IsDir() {
			more, err := backup.Collect(templates, "templates", func(rel string) bool {
				return isBackupFile(filepath.Join(templates, filepath.FromSlash(rel)))
			})
			if err != nil {
				return nil, err
			}
			srcs = append(srcs, more...)
		}
	}
	return srcs, nil
}

// sourcesAgain lists the sources of a backup once more while it is written
// (backup.Write), but for the file it is written to.
func sourcesAgain(root, templates, file string) func() ([]backup.Source, error) {
	return func() ([]backup.Source, error) {
		srcs, err := backupSources(root, templates)
		if file == "" || err != nil {
			return srcs, err
		}
		for prefix, dir := range map[string]string{"store": root, "templates": templates} {
			if rel, err := filepath.Rel(absPath(dir), absPath(file)); err == nil {
				own := prefix + "/" + filepath.ToSlash(rel)
				srcs = slices.DeleteFunc(srcs, func(s backup.Source) bool { return s.Path == own })
			}
		}
		return srcs, nil
	}
}

// isBackupFile reports whether the file at p is a backup: named as one,
// NAME.qzb or the NAME.qzb.part it is written through, and beginning with
// the magic every backup begins with.
//
// Both, because the magic alone is only the first line of a file. A text
// file in the media library that began with those words was left out of
// every backup as one, and a store restored from them had lost it. The
// media library names a file by its hash and a form a file sent to it by
// its field, never NAME.qzb, the name the daily backup and the
// documentation give a backup.
func isBackupFile(p string) bool {
	if !strings.HasSuffix(strings.TrimSuffix(p, ".part"), ".qzb") {
		return false
	}
	f, err := atomicfile.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, len(backup.Magic))
	_, err = io.ReadFull(f, head)
	return err == nil && string(head) == backup.Magic
}

// backupHistory is what checking the history a backup holds came to: the
// objects that hash to their names, the sealed ones no key here could open
// to check, and the first that does not check.
type backupHistory struct {
	checked, sealed int
	damaged         error
}

// verifyBackup reads a whole backup as backup.Verify does, and checks each
// object of the history it holds as `quilzo verify` checks a store's, with
// keys for the sealed ones where there are keys. A restore checked the
// history and the backup itself did not: a backup of a store whose objects
// no longer hashed to their names was "backed up and checked", and "checks"
// to `backup verify`, and only its restore said it was damaged.
func verifyBackup(r io.Reader, key []byte, keys *vault.Keyring) (backup.Manifest, backupHistory, error) {
	var h backupHistory
	m, err := backup.VerifyEach(r, key, func(f backup.File, body io.Reader) error {
		oid, ok := backupObject(f.Path)
		if !ok || h.damaged != nil {
			return nil
		}
		b, err := io.ReadAll(body)
		if err != nil {
			return err
		}
		if keys == nil && vault.IsSealed(b) {
			h.sealed++
			return nil
		}
		if h.damaged = store.CheckObject(oid, b, keys); h.damaged == nil {
			h.checked++
		}
		return nil
	})
	return m, h, err
}

// backupObject is the object of the history a backup's file is, where it is
// one: store/objects/SHARD/REST, walked as store.Verify walks them.
func backupObject(p string) (string, bool) {
	rest, ok := strings.CutPrefix(p, "store/objects/")
	if !ok {
		return "", false
	}
	shard, name, ok := strings.Cut(rest, "/")
	if !ok || name == "" || strings.Contains(name, "/") || strings.HasPrefix(name, ".") {
		return "", false
	}
	return shard + name, true
}

// makeBackup writes a backup to file, through a file beside it that is put
// in place only once it checks, its history included.
func makeBackup(root, templates, file string, now time.Time) (backup.Manifest, backupHistory, string, error) {
	key, err := backupKey()
	if err != nil {
		return backup.Manifest{}, backupHistory{}, "", err
	}
	srcs, err := backupSources(root, templates)
	if err != nil {
		return backup.Manifest{}, backupHistory{}, "", err
	}
	// Under a name of its own: two at once to one file each took the other's
	// away, and neither was kept. One that a computer that went off left behind
	// goes the next day.
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(file), "*.qzb.part"))
	for _, at := range left {
		if fi, err := os.Lstat(at); err == nil && fi.Mode().IsRegular() && now.Sub(fi.ModTime()) > 24*time.Hour &&
			strings.HasPrefix(filepath.Base(at), filepath.Base(file)+".") {
			os.Remove(at)
		}
	}
	out, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".*.qzb.part")
	if err != nil {
		return backup.Manifest{}, backupHistory{}, "", err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	h := sha256.New()
	m, err := backup.Write(io.MultiWriter(out, h), key, srcs, "the store at "+absPath(root), now, sourcesAgain(root, templates, tmp))
	if err == nil {
		// On the disk before it has its name and an earlier one is let go.
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return m, backupHistory{}, "", err
	}
	// Checked before it is called a backup: read back whole, every part
	// decrypted, every file compared with the manifest, and every object of
	// the history hashed to its name, with the store's keys where it has
	// them. Without them a sealed object is checked only as a file, and
	// said to be.
	in, err := atomicfile.Open(tmp)
	if err != nil {
		return m, backupHistory{}, "", err
	}
	kr, _ := loadKeyring(root)
	_, hist, verr := verifyBackup(in, key, kr)
	in.Close()
	if verr != nil {
		return m, hist, "", fmt.Errorf("the backup did not check: %w", verr)
	}
	// Not kept, as no backup that does not check is, so the daily backup
	// does not let go of one made before the damage for one made after it.
	if hist.damaged != nil {
		return m, hist, "", fmt.Errorf("the store's history does not check (%w), so no backup of it "+
			"is kept: quilzo verify shows the damage, and the backups made before it are as they were", hist.damaged)
	}
	if err := atomicfile.Replace(tmp, file); err != nil {
		return m, hist, "", err
	}
	return m, hist, hex.EncodeToString(h.Sum(nil)), nil
}

// saySealedUnchecked says how many objects of a backup's history are sealed
// and were checked only as files, when there are some, so "checked" does
// not claim more than was.
func saySealedUnchecked(h backupHistory) {
	if h.sealed > 0 {
		w.Human("  %s%d sealed object(s) of the history were checked as files only: no key here opens them%s\n",
			dim, h.sealed, reset)
	}
}

func absPath(p string) string {
	if a, err := filepath.Abs(p); err == nil {
		return a
	}
	return p
}

func cmdBackup(root string, args []string) error {
	if len(args) == 0 {
		return errMisused{errors.New("usage: quilzo backup key | create FILE [--templates DIR] | verify FILE | restore FILE --into DIR")}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "key":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		k, err := backup.NewKey()
		if err != nil {
			return err
		}
		// The key as one document under --json. This printed its paragraph
		// whatever was asked for, so a script making a key had to cut the
		// one thing it needed out of prose.
		if w.JSON(map[string]string{"key": backup.EncodeKey(k)}) {
			return nil
		}
		// The key alone on stdout and its paragraph on stderr, so `backup
		// key > bk.key` writes a file QUILZO_BACKUP_KEY_FILE can name. The
		// file held the paragraph too, and the backup was refused: "a
		// backup key is 32 bytes, base64".
		fmt.Println(backup.EncodeKey(k))
		w.Notes().Human("\nThis is the backup key. It is shown once and kept nowhere here: keep it where the backups are not,\n"+
			"and give it to Quilzo as %s or in the file %s names. Without it no backup can be read.\n",
			backupKeyEnv, backupKeyFileEnv)
		return nil
	case "create":
		fs := flag.NewFlagSet("backup create", flag.ContinueOnError)
		templates := fs.String("templates", "templates", "the layouts beside the store")
		rest, flags := leadingArgs(args[1:], 1)
		if err := parseFlags(fs, flags, &rest, 1); err != nil {
			return err
		}
		if len(rest) != 1 {
			return errMisused{errors.New("usage: quilzo backup create FILE [--templates DIR]")}
		}
		// A backup of a --root that is no store, an unmounted volume's, was
		// "backed up and checked: 0 files".
		if err := needStore(root); err != nil {
			return err
		}
		if err := authorise(root, caller, auth.ActGrant, "/"); err != nil {
			return err
		}
		m, hist, sum, err := makeBackup(root, *templates, rest[0], time.Now())
		if err != nil {
			record(root, caller.auditRecord("backup.failed", "/", audit.Failure, map[string]string{"error": clip(err.Error(), 200)}))
			return err
		}
		record(root, caller.auditRecord("backup.created", "/", audit.Success, map[string]string{
			"files": strconv.Itoa(len(m.Files)), "bytes": strconv.FormatInt(m.Bytes, 10), "sha256": sum}))
		if w.JSON(map[string]any{"file": rest[0], "sha256": sum, "files": len(m.Files), "bytes": m.Bytes}) {
			return nil
		}
		w.Human("%sbacked up and checked%s: %d files, %d bytes, in %s\n  %ssha256 %s%s\n", green, reset,
			len(m.Files), m.Bytes, rest[0], dim, sum, reset)
		saySealedUnchecked(hist)
		return nil
	case "verify":
		if len(args) != 2 {
			return errMisused{errors.New("usage: quilzo backup verify FILE")}
		}
		if err := authorise(root, caller, auth.ActView, "/"); err != nil {
			return err
		}
		key, err := backupKey()
		if err != nil {
			return err
		}
		f, err := atomicfile.Open(args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		// Without keys: the backup may be another store's, and is read as
		// on the day the store is gone.
		m, hist, err := verifyBackup(f, key, nil)
		if err != nil {
			return err
		}
		if hist.damaged != nil {
			return fmt.Errorf("%s is whole, but the history it holds does not check: %w", args[1], hist.damaged)
		}
		if w.JSON(m) {
			return nil
		}
		w.Human("%s%s checks%s: %d files, %d bytes, made %s\n", green, args[1], reset, len(m.Files), m.Bytes,
			m.Created.Local().Format("2 Jan 2006 15:04"))
		saySealedUnchecked(hist)
		return nil
	case "restore":
		fs := flag.NewFlagSet("backup restore", flag.ContinueOnError)
		into := fs.String("into", "", "an empty directory to restore into")
		rest, flags := leadingArgs(args[1:], 1)
		if err := parseFlags(fs, flags, &rest, 1); err != nil {
			return err
		}
		if len(rest) != 1 || *into == "" {
			return errMisused{errors.New("usage: quilzo backup restore FILE --into DIR")}
		}
		key, err := backupKey()
		if err != nil {
			return err
		}
		f, err := atomicfile.Open(rest[0])
		if err != nil {
			return err
		}
		defer f.Close()
		m, err := backup.Restore(f, key, *into)
		if err != nil {
			return err
		}
		// And the history checked as a store checks it: every object
		// hashes to its name (and opens, where it is sealed).
		restored := filepath.Join(*into, "store")
		checked := 0
		if s, serr := store.Open(restored); serr == nil {
			if n, verr := s.Verify(); verr != nil {
				return fmt.Errorf("restored, and its history does not check: %w", verr)
			} else {
				checked = n
			}
		}
		if err := openedCopy(restored); err != nil {
			return err
		}
		w.Human("%srestored and checked%s: %d files, %d objects of history\n", green, reset, len(m.Files), checked)
		w.Human("  the store is %s, the layouts %s: stop Quilzo, move them into place, start it\n",
			restored, filepath.Join(*into, "templates"))
		return nil
	}
	return errMisused{fmt.Errorf("unknown backup command %q; try key, create, verify or restore", args[0])}
}

// backupJob makes a backup a day into backup.dir, checks it, and keeps the
// newest backup.keep, when backup.dir is set and a backup key is given.
func backupJob(root, templates string) upkeep.Job {
	return upkeep.Job{
		Name: "backup",
		Do: func(now time.Time) (int, error) {
			dir := strings.TrimSpace(mustConfig(root).Raw("backup.dir"))
			if dir == "" {
				return 0, nil
			}
			// Any of them made in the last day, and not only the last by name:
			// one made while the clock ran ahead is dated in the future, sorts
			// last, and stopped every backup until its day came.
			for _, k := range backupsIn(dir) {
				if fi, err := os.Stat(k); err == nil {
					if age := now.Sub(fi.ModTime()); age > -time.Hour && age < 23*time.Hour {
						return 0, nil
					}
				}
			}
			if err := backupNow(root, templates, dir, now); err != nil {
				return 0, err
			}
			return 1, nil
		},
	}
}

func backupsIn(dir string) []string {
	kept, _ := filepath.Glob(filepath.Join(dir, "quilzo-*.qzb"))
	sort.Strings(kept)
	return kept
}

// backupNow makes one into dir, and lets go of the oldest there are too many
// of.
func backupNow(root, templates, dir string, now time.Time) error {
	if _, err := backupKey(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	kept := backupsIn(dir)
	file := filepath.Join(dir, "quilzo-"+now.UTC().Format("20060102-150405")+".qzb")
	m, _, sum, err := makeBackup(root, templates, file, now)
	if err != nil {
		record(root, audit.Record{Action: "backup.failed", Resource: "/", Outcome: audit.Failure,
			Principal: "quilzo", Kind: audit.KindService, Verified: true,
			Detail: map[string]string{"error": clip(err.Error(), 200)}})
		return err
	}
	record(root, audit.Record{Action: "backup.created", Resource: "/", Outcome: audit.Success,
		Principal: "quilzo", Kind: audit.KindService, Verified: true,
		Detail: map[string]string{"files": strconv.Itoa(len(m.Files)), "bytes": strconv.FormatInt(m.Bytes, 10), "sha256": sum}})
	kept = append(kept, file)
	keep := mustConfig(root).Int("backup.keep")
	if keep < 1 {
		keep = 7
	}
	for len(kept) > keep {
		_ = os.Remove(kept[0])
		kept = kept[1:]
	}
	return nil
}
