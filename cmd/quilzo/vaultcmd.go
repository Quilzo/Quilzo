// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/vault"
)

func keyringPath(root string) string { return filepath.Join(root, "keyring.json") }

// keySource says where the key encryption key comes from.
//
// Never from the code, and by default not from the data directory — a key
// stored beside the thing it protects protects nothing against somebody who
// takes the directory. The command form is the interesting one: it makes an
// HSM, a cloud KMS, a password manager or a hardware token work without this
// program knowing any of them exist.
const (
	keyEnv     = "QUILZO_KEY"
	keyCmdEnv  = "QUILZO_KEY_COMMAND"
	keyFileEnv = "QUILZO_KEY_FILE"
)

// loadKeyring reads the keyring and supplies key material from outside.
//
// Returns nil with no error when encryption is not configured. That is the
// default and it has to stay silent, because a store that encrypted itself with
// a key generated on first run is a store whose contents are lost the first
// time somebody reimages a machine.
func loadKeyring(root string) (*vault.Keyring, error) {
	raw, err := atomicfile.Read(keyringPath(root))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	kr := &vault.Keyring{}
	if err := json.Unmarshal(raw, kr); err != nil {
		return nil, fmt.Errorf("%s is corrupt: %w", keyringPath(root), err)
	}

	material, err := keyMaterial()
	if err != nil {
		return nil, err
	}
	if len(material) == 0 {
		return nil, fmt.Errorf(
			"this store is encrypted but no key was supplied.\n"+
				"  Set one of:\n"+
				"    %s          the key itself, base64\n"+
				"    %s     a file holding it\n"+
				"    %s  a command that prints it — this is how a\n"+
				"                            KMS, an HSM or a password manager plugs in",
			keyEnv, keyFileEnv, keyCmdEnv)
	}

	// One supplied key, applied to whichever keyring entry it matches by id.
	// Multiple keys are supplied as id=base64 pairs, so a rotation in progress
	// can still read what the previous key wrapped.
	if err := applyMaterial(kr, material); err != nil {
		return nil, err
	}
	return kr, nil
}

func keyMaterial() (string, error) {
	if cmd := os.Getenv(keyCmdEnv); cmd != "" {
		// Run through the shell so an operator can write a real command with
		// arguments and a pipe. This is an operator-supplied command from the
		// environment of the process, not caller input — anybody who can set it
		// can already run anything as this user.
		out, err := shellCommand(cmd).Output()
		if err != nil {
			return "", fmt.Errorf("%s failed: %w", keyCmdEnv, err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	if path := os.Getenv(keyFileEnv); path != "" {
		b, err := atomicfile.Read(path)
		if err != nil {
			return "", err
		}
		if mode, open := openToOthers(path); open {
			fmt.Fprintf(os.Stderr,
				"%swarning: %s is mode %04o — the key is readable by other "+
					"local accounts%s\n",
				noteYellow, path, mode, noteReset)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return strings.TrimSpace(os.Getenv(keyEnv)), nil
}

// applyMaterial attaches key bytes to the keyring entries.
func applyMaterial(kr *vault.Keyring, material string) error {
	assign := func(id, encoded string) error {
		k, err := vault.DecodeKey(encoded)
		if err != nil {
			return fmt.Errorf("key %q: %w", id, err)
		}
		entry, ok := kr.Keys[id]
		if !ok {
			return fmt.Errorf("key %q was supplied but the keyring does not "+
				"list it; the ids have to match or an object cannot say which "+
				"key wrapped it", id)
		}
		entry.Key = k
		return nil
	}

	for _, part := range strings.Split(material, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		// A bare key is tried first, and this ordering is the whole of the
		// fix for a bug that unit tests could not see: base64 ends in `=`
		// padding, so splitting on `=` to find an `id=key` pair chopped a
		// perfectly good key at its own padding and read the front half as an
		// id. Deciding by whether the part *is* a key removes the ambiguity
		// instead of trying to parse around it.
		if _, err := vault.DecodeKey(part); err == nil {
			// A bare key is only unambiguous when there is one entry. After a
			// rotation there are at least two, and assuming the bare key is the
			// active one silently attached the *old* key's material to the
			// *new* key's id — which then failed at the first read with a
			// message about a key that had in fact been supplied. Refusing is
			// the only honest answer: the operator has to say which.
			if len(kr.Keys) > 1 {
				return fmt.Errorf(
					"this keyring holds %d keys (%s), so a bare key is "+
						"ambiguous — it could belong to any of them, and "+
						"guessing wrong looks like a corrupt store rather than "+
						"a mistyped variable.\n  Name them: %s=k1=…,k2=…",
					len(kr.Keys), strings.Join(kr.IDs(), ", "), keyEnv)
			}
			if err := assign(kr.Active, part); err != nil {
				return err
			}
			continue
		}
		if id, encoded, ok := strings.Cut(part, "="); ok {
			if err := assign(strings.TrimSpace(id), encoded); err != nil {
				return err
			}
			continue
		}
		return fmt.Errorf("%q is neither a key nor an id=key pair", part)
	}

	if entry, ok := kr.Keys[kr.Active]; !ok || len(entry.Key) == 0 {
		return fmt.Errorf("no material was supplied for the active key %q",
			kr.Active)
	}
	return nil
}

// openEncrypted is what every command uses instead of open().
func openEncrypted(root string) (*store.Store, error) {
	s, err := store.Open(root)
	if err != nil {
		return nil, err
	}
	kr, err := loadKeyring(root)
	if err != nil {
		return nil, err
	}
	if kr != nil {
		s = s.WithKeys(kr)
	}
	return s, nil
}

func cmdVault(root string, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	switch args[0] {
	case "status":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return vaultStatus(root)
	case "enable":
		return vaultEnable(root, args[1:])
	case "rotate":
		return vaultRotate(root, args[1:])
	case "rewrap":
		return vaultRewrap(root, args[1:])
	default:
		return errMisused{fmt.Errorf(
			"unknown vault command %q; try status, enable, rotate or rewrap",
			args[0])}
	}
}

// notSealed is what the keyring does not cover, said wherever the store is
// said to be encrypted. Each of these is a file of its own, which erasing
// somebody deletes, and is written as it is: an owner who turned encryption
// on was told the files were safe on a lost laptop, and their customers'
// records on it were not.
var notSealed = []string{"media", "accounts", "records", "form answers", "bookings", "orders", "posts", "messages to a person", "the newsletter list"}

func notSealedWords() string {
	n := len(notSealed)
	return "not encrypted by this: " + strings.Join(notSealed[:n-1], ", ") + " and " + notSealed[n-1] +
		".\n  Encrypt the whole disk for those. A backup from quilzo backup is encrypted whole."
}

func vaultStatus(root string) error {
	raw, err := atomicfile.Read(keyringPath(root))
	if os.IsNotExist(err) {
		if w.JSON(map[string]any{"encrypted": false, "not_encrypted": notSealed}) {
			return nil
		}
		w.Human("objects are stored in the clear\n")
		w.Human("  %squilzo vault enable — encrypt new objects at rest%s\n",
			dim, reset)
		w.Human("  %sthis protects against somebody obtaining the files: a lost\n"+
			"  laptop, a backup on an open bucket, a disposed disk. It cannot\n"+
			"  protect against somebody who can run this program, because the\n"+
			"  program has to read the content to render it.%s\n", dim, reset)
		w.Human("  %s%s%s\n", dim, notSealedWords(), reset)
		return nil
	}
	if err != nil {
		return err
	}
	kr := &vault.Keyring{}
	if err := json.Unmarshal(raw, kr); err != nil {
		return err
	}

	loaded := "no"
	if live, err := loadKeyring(root); err == nil && live != nil {
		loaded = "yes"
	}
	if w.JSON(map[string]any{
		"encrypted": true, "active": kr.Active, "keys": kr.IDs(),
		"material_loaded": loaded == "yes", "not_encrypted": notSealed,
	}) {
		return nil
	}

	w.Human("objects are encrypted at rest\n")
	w.Human("  active key   %s%s%s\n", bold, kr.Active, reset)
	for _, id := range kr.IDs() {
		state := "active"
		if kr.Keys[id].Retired {
			state = "retired — still needed to read what it wrapped"
		}
		w.Human("  %-12s %s%s%s\n", id, dim, state, reset)
	}
	w.Human("  key loaded   %s\n", loaded)
	if loaded == "no" {
		w.Human("  %sset %s, %s or %s%s\n", yellow, keyEnv, keyFileEnv, keyCmdEnv, reset)
	}
	w.Human("  %s%s%s\n", yellow, notSealedWords(), reset)
	return nil
}

func vaultEnable(root string, args []string) error {
	fs := flag.NewFlagSet("enable", flag.ContinueOnError)
	id := fs.String("id", "k1", "an id for the first key")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	if _, err := os.Stat(keyringPath(root)); err == nil {
		return fmt.Errorf("this store already has a keyring; use vault rotate")
	}

	kr, err := vault.NewKeyring(*id, time.Now())
	if err != nil {
		return err
	}
	secret := vault.EncodeKey(kr.Keys[*id].Key)

	// The keyring on disk holds ids and metadata, never material. Writing the
	// key beside the data it protects would defeat the entire exercise, so it
	// is printed once and the operator has to put it somewhere.
	if err := saveJSON(keyringPath(root), kr); err != nil {
		return err
	}

	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "vault.enable", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{"kek_id": *id},
	})

	if w.JSON(map[string]any{"id": *id, "key": secret}) {
		return nil
	}
	// The key alone on stdout, and what is said of it on stderr, so it
	// can be written straight to the file QUILZO_VAULT_KEY_FILE names.
	w.Human("%s%s%s\n", bold, secret, reset)
	n := w.Notes()
	n.Human("\n  %sthis is the only time it is shown. It is not stored here —\n"+
		"  a key kept beside the data it protects protects nothing against\n"+
		"  somebody who takes the directory.%s\n", n.Yellow(), n.Reset())
	n.Human("\n  %ssupply it with one of:%s\n", n.Dim(), n.Reset())
	n.Human("    export %s='%s'\n", keyEnv, "…")
	n.Human("    export %s=/run/secrets/quilzo.key\n", keyFileEnv)
	n.Human("    export %s='aws kms decrypt … --output text'\n", keyCmdEnv)
	n.Human("\n  %sobjects already written stay in the clear; only new ones are\n"+
		"  sealed. Nothing is rewritten, so enabling this cannot lose content.%s\n",
		n.Dim(), n.Reset())
	n.Human("\n  %s%s%s\n", n.Yellow(), notSealedWords(), n.Reset())
	return nil
}

func vaultRotate(root string, args []string) error {
	fs := flag.NewFlagSet("rotate", flag.ContinueOnError)
	id := fs.String("id", "", "an id for the new key")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	if *id == "" {
		*id = fmt.Sprintf("k%d", time.Now().Unix())
	}

	kr, err := loadKeyring(root)
	if err != nil {
		return err
	}
	if kr == nil {
		return fmt.Errorf("this store is not encrypted; use vault enable")
	}
	previous := kr.Active
	if err := kr.Add(*id, time.Now()); err != nil {
		return err
	}
	secret := vault.EncodeKey(kr.Keys[*id].Key)
	if err := saveJSON(keyringPath(root), kr); err != nil {
		return err
	}

	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "vault.rotate", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{"kek_id": *id, "previous": previous},
	})

	// The new key under --json, as vault enable answers its first. This
	// wrote it only for a person, so `quilzo --json vault rotate` sealed
	// new objects with a key it showed nobody.
	if w.JSON(map[string]any{"id": *id, "key": secret, "previous": previous}) {
		return nil
	}
	// The key alone on stdout, and what is said of it on stderr.
	w.Human("%s%s%s\n", bold, secret, reset)
	n := w.Notes()
	n.Human("\n  %snew objects are sealed with %s. %s is still needed to read\n"+
		"  everything written before now — supply both:%s\n",
		n.Yellow(), *id, previous, n.Reset())
	n.Human("    export %s='%s=…,%s=…'\n", keyEnv, previous, *id)
	n.Human("\n  %sthen move what is already there:%s\n", n.Bold(), n.Reset())
	n.Human("    quilzo vault rewrap\n")
	n.Human("\n  %suntil that runs, %s is mandatory. This command used to say\n"+
		"  rotation rewraps data keys — it does, and nothing was calling the\n"+
		"  function that does it, so the old key stayed necessary forever.%s\n",
		n.Dim(), previous, n.Reset())
	return nil
}

// vaultRewrap moves every object, and what is sealed beside them
// (rewrapbeside.go), onto the active key.
//
// # Why this is its own command
//
// Because rotation is two steps and pretending otherwise loses keys. The new
// key's material exists only in memory and in whatever the operator copied off
// the terminal — the keyring on disk holds ids and metadata and never the
// bytes. So a rotate that generated a key, saved it as active, and then failed
// part-way through rewrapping would leave a store whose active key nobody has:
// unreadable for writing, and unrecoverable. I did exactly that to a test
// store while building this.
//
// Splitting it also makes each step safe on its own. After rotate, every
// object is still readable with the keys the operator already had. During
// rewrap, both keys are loaded by definition — the command cannot start
// otherwise — so an object is readable whichever side of the move it is on. A
// rewrap that stops half way is finished by running it again.
func vaultRewrap(root string, args []string) error {
	fs := flag.NewFlagSet("rewrap", flag.ContinueOnError)
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	kr, err := loadKeyring(root)
	if err != nil {
		return err
	}
	if kr == nil {
		return fmt.Errorf("this store is not encrypted; use vault enable")
	}

	base, err := store.Open(root)
	if err != nil {
		return err
	}
	sealed := base.WithKeys(kr)
	done, err := sealed.Rewrap()
	beside, left := 0, []string(nil)
	if err == nil {
		beside, err = rewrapBeside(root, sealed, kr)
	}
	if err == nil {
		left, err = stillUnder(root, kr)
	}
	if err != nil {
		return fmt.Errorf("%w\n  nothing is lost: every object is readable "+
			"with the keys you already have. Run this again to finish", err)
	}

	caller := resolveCaller(root, "")
	record(root, audit.Record{
		Action: "vault.rewrap", Resource: "/", Outcome: audit.Success,
		Principal: caller.Name, Kind: caller.Kind, Model: caller.Model, Verified: caller.Verified,
		Detail: map[string]string{
			"kek_id": kr.Active,
			"moved":  fmt.Sprint(done.Moved),
			"beside": fmt.Sprint(beside),
			"left":   fmt.Sprint(len(left)),
		},
	})

	w.Human("  %s%d object(s) moved to %s", green, done.Moved, kr.Active)
	if done.Current > 0 {
		w.Human(", %d already on it", done.Current)
	}
	w.Human("%s\n", reset)
	if beside > 0 {
		w.Human("  %s%s kept beside the history moved with them: credentials, conversations, and what the register "+
			"keeps apart%s\n", green, count(beside, "sealed thing"), reset)
	}
	if done.Plain > 0 {
		w.Human("  %s%d object(s) predate encryption and are still in the "+
			"clear. Enabling the vault did not rewrite them and neither does "+
			"this.%s\n", dim, done.Plain, reset)
	}
	if len(left) > 0 {
		w.Human("\n  %skeep the other keys for now: %s still sealed with one, such as %s. Requests remembered for "+
			"a day and pages an agent has learnt go by themselves; run this again then.%s\n",
			yellow, map[bool]string{true: "a file is", false: fmt.Sprint(len(left)) + " files are"}[len(left) == 1], left[0], reset)
	} else if done.Moved+done.Current+beside > 0 {
		w.Human("\n  %severy sealed object is now wrapped with %s. The other "+
			"keys are needed only for backups taken before now.%s\n",
			yellow, kr.Active, reset)
	}
	w.Human("\n  %sthe content was never decrypted: this unwraps and re-wraps\n"+
		"  thirty-two bytes an object, which is why it is cheap enough to\n"+
		"  actually do.%s\n", dim, reset)
	return nil
}
