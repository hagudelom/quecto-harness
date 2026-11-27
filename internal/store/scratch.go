package store

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
)

// scratchName is the name of a folder made for a conversation without a
// project: the UTC date it was made and six random hex digits.
var scratchName = regexp.MustCompile(`^scratch-(\d{4}-\d{2}-\d{2})-[0-9a-f]{6}$`)

// scratchDate is the layout of the date in a scratch folder's name.
const scratchDate = "2006-01-02"

// MintScratch makes a new, empty folder for a conversation started without a
// project, private to the account, and returns its path with the links in
// root followed.
func MintScratch(root string, now time.Time) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("Create %s: check the permissions on its parent: %w", root, err)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("Resolve %s: %w", root, err)
	}
	for range 5 {
		dir := filepath.Join(real, "scratch-"+now.UTC().Format(scratchDate)+"-"+randomHex(3))
		err := os.Mkdir(dir, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("Create %s: check the permissions on %s: %w", dir, real, err)
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("%s is not a folder", dir)
		}
		return dir, nil
	}
	return "", errors.New("Find a free name for a scratch folder: try again")
}

// IsScratch reports whether dir is one of the folders MintScratch makes in
// root, by name: the folder itself, not one inside it.
func IsScratch(root, dir string) bool {
	if root == "" || dir == "" {
		return false
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		real = filepath.Clean(root)
	}
	return filepath.Dir(filepath.Clean(dir)) == real && scratchName.MatchString(filepath.Base(dir))
}

// RemoveAside removes the folder dir in root if it has identity id. It is
// first renamed to the private name aside, which the caller has recorded, so
// a removal cut short can be finished. A folder that fails the check is kept
// under the private name.
func RemoveAside(root, dir, id, aside string) error {
	return (RemovalOrder{Folder: dir, ID: id, Aside: aside}).removeAside(root)
}

func (order RemovalOrder) removeAside(root string) error {
	dir, id, aside := order.Folder, order.ID, order.Aside
	if !inRoot(root, dir) {
		return fmt.Errorf("%s is not in %s", dir, root)
	}
	if id == "" {
		return fmt.Errorf("the identity of %s is not known, so it is kept", dir)
	}
	if !removalName.MatchString(aside) {
		return fmt.Errorf("%s is not a private name for a folder being removed", aside)
	}
	path := filepath.Join(filepath.Dir(dir), aside)
	if err := os.Rename(dir, path); err != nil {
		return err
	}
	err := order.purgeAside(path)
	if errors.Is(err, errNotTheFolder) {
		// It stays aside, out of the sweep's reach, rather than go back under a
		// name something else may hold by now.
		return fmt.Errorf("%s was not the folder to remove, and is kept as %s: %w", dir, path, err)
	}
	return err
}

// inRoot reports whether dir sits directly in root, by name or with the
// links in root followed.
func inRoot(root, dir string) bool {
	parent := filepath.Dir(dir)
	return parent == config.ResolveLinks(root) || parent == filepath.Clean(root)
}

// errNotTheFolder is a folder whose identity is not the one written down.
var errNotTheFolder = errors.New("the folder is not the one to remove")

// purge empties and removes the folder at path if, opened, it has identity
// id. The folder is opened through its parent,
// which refuses a link that leads out of the parent, and what is removed is
// reached through the open folder, so a swap of the name meanwhile changes
// nothing. The last step removes the name only if it is an empty folder.
func purge(path, id string, check func(*os.Root) error) error {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	// A check that cannot be made is an error, which keeps the removal due
	// for a later try; only a type or identity seen to differ ends it.
	info, err := parent.Lstat(filepath.Base(path))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errNotTheFolder
	}
	r, err := parent.OpenRoot(filepath.Base(path))
	if err != nil {
		return err
	}
	if info, err = r.Stat("."); err != nil {
		r.Close()
		return err
	}
	if FileID(info) != id {
		r.Close()
		return errNotTheFolder
	}
	// The name has to be that very folder now, not a link to it, so what is
	// emptied is the folder under the private name and nowhere else.
	entry, err := parent.Lstat(filepath.Base(path))
	if err != nil {
		r.Close()
		return err
	}
	if !entry.IsDir() || !os.SameFile(entry, info) {
		r.Close()
		return errNotTheFolder
	}
	if check != nil {
		if err := check(r); err != nil {
			r.Close()
			return err
		}
	}
	entries, err := fs.ReadDir(r.FS(), ".")
	if err == nil {
		for _, e := range entries {
			if rerr := r.RemoveAll(e.Name()); rerr != nil && err == nil {
				err = rerr
			}
		}
	}
	r.Close()
	if err != nil {
		return err
	}
	return removeEmptyDir(path)
}

// removalPrefix starts the private name of a folder being removed.
const removalPrefix = ".removal-"

// removalName is the whole name RemoveAside gives a folder it removes.
var removalName = regexp.MustCompile(`^\.removal-[0-9a-f]{12}$`)

// randomHex is n random bytes in hex. rand.Read does not fail: it ends the
// program when the system has no randomness to give.
func randomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// newest is the latest change time of anything under dir, links not followed.
// ok is false when part of the tree could not be read.
func newest(dir string) (time.Time, bool) {
	var latest time.Time
	ok := true
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			ok = false
			return nil
		}
		info, err := d.Info()
		if err != nil {
			ok = false
			return nil
		}
		changed, known := changeTime(info)
		if !known {
			ok = false
			return fs.SkipAll
		}
		if changed.After(latest) {
			latest = changed
		}
		return nil
	})
	return latest, ok
}

// sameCopy checks that every file under src is in dst at the same path with
// the same bytes, and that src holds nothing but folders and files.
func sameCopy(src, dst string) error {
	from, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer from.Close()
	return checkCopy(from, dst)
}

func checkCopy(from *os.Root, dst string) error {
	if dst == "" {
		return errors.New("the removal order does not name where the files went")
	}
	to, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer to.Close()
	source, err := from.Stat(".")
	if err != nil {
		return err
	}
	target, err := to.Stat(".")
	if err != nil {
		return err
	}
	if os.SameFile(source, target) {
		return errors.New("the copy refers to the source folder")
	}
	return fs.WalkDir(from.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir():
			info, err := to.Lstat(rel)
			if err != nil {
				return err
			}
			if !info.IsDir() || directoryAttrs(from, rel) {
				return fmt.Errorf("%s does not match its directory copy", rel)
			}
			return nil
		case !d.Type().IsRegular():
			return fmt.Errorf("%s is not a file the copy took", rel)
		}
		if !sameFile(from, to, rel) {
			return fmt.Errorf("%s does not match its copy in %s", rel, dst)
		}
		return nil
	})
}

// directoryAttrs reports metadata that creating the destination directory leaves behind.
func directoryAttrs(root *os.Root, rel string) bool {
	f, err := root.Open(rel)
	if err != nil {
		return true
	}
	defer f.Close()
	return hasAttrs(f)
}

// sameFile reports whether rel is a regular file in both roots with the same
// bytes, and carries no attribute in a that a copy leaves out. A file that
// cannot be read is not the same.
func sameFile(a, b *os.Root, rel string) bool {
	open := func(r *os.Root) (*os.File, int64, bool) {
		if info, err := r.Lstat(rel); err != nil || !info.Mode().IsRegular() {
			return nil, 0, false
		}
		f, err := r.Open(rel)
		if err != nil {
			return nil, 0, false
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			f.Close()
			return nil, 0, false
		}
		return f, info.Size(), true
	}
	fa, na, ok := open(a)
	if !ok {
		return false
	}
	defer fa.Close()
	if hasAttrs(fa) {
		return false
	}
	fb, nb, ok := open(b)
	if !ok {
		return false
	}
	defer fb.Close()
	if na != nb {
		return false
	}
	ba, bb := make([]byte, 64<<10), make([]byte, 64<<10)
	for {
		ka, erra := io.ReadFull(fa, ba)
		kb, errb := io.ReadFull(fb, bb)
		if ka != kb || !bytes.Equal(ba[:ka], bb[:kb]) {
			return false
		}
		if erra == io.EOF || erra == io.ErrUnexpectedEOF {
			return errb == erra
		}
		if erra != nil || errb != nil {
			return false
		}
	}
}

// Copy limits for a move out of a scratch folder.
const (
	carryEntries = 5000
	carryFile    = 1 << 30
	carryTotal   = 2 << 30
)

// dependencyDirs are folders a package manager fills, which a move leaves
// behind rather than copy when they sit at the top of the folder. Deeper down
// a folder of that name is the project's own and is copied.
var dependencyDirs = map[string]bool{"node_modules": true, ".venv": true, "vendor": true}

// repoNames are repository metadata, a folder or, in a linked worktree, a
// file, which a move never copies.
var repoNames = map[string]bool{".git": true, ".hg": true, ".svn": true}

// CarryScratch copies the files in src into dst at the same relative paths,
// keeping a path dst already has. Writes go through dst opened as a root, and
// each file appears whole under its final name or not at all.
func CarryScratch(src, dst string) (Carried, error) {
	from, err := os.OpenRoot(src)
	if err != nil {
		return Carried{}, err
	}
	defer from.Close()
	to, err := os.OpenRoot(dst)
	if err != nil {
		return Carried{}, err
	}
	defer to.Close()
	return CarryRoots(from, to, "")
}

// CarryRoots is CarryScratch between two folders already open, so a caller
// that checked which folders they are copies between those very ones. temps
// is a file outside both that lists the names the copy makes in to before
// they are final; empty keeps no list. A list left by a copy cut short is
// cleared first.
func CarryRoots(from, to *os.Root, temps string) (Carried, error) {
	var c Carried
	left, err := clearTemps(from, to, temps)
	if err != nil {
		return c, fmt.Errorf("remove what an earlier copy left: %w", err)
	}
	unproven := map[string]bool{}
	for _, name := range left {
		unproven[name] = true
	}
	copied, err := copiedEntries(temps)
	if err != nil {
		return c, err
	}
	log, err := openTemps(temps)
	if err != nil {
		return c, err
	}
	var total int64
	entries := 0
	err = fs.WalkDir(from.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if rel == "." {
			if err == nil && directoryAttrs(from, rel) {
				c.Attrs++
			}
			return err
		}
		if err != nil {
			c.Failed++
			return nil
		}
		if entries++; entries > carryEntries || total >= carryTotal {
			c.Stopped = true
			return fs.SkipAll
		}
		switch {
		case repoNames[d.Name()]:
			c.Held++
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir() && dependencyDirs[d.Name()] && path.Dir(rel) == ".":
			c.Dependencies++
			return fs.SkipDir
		case d.IsDir():
			if directoryAttrs(from, rel) {
				c.Attrs++
			}
			perm := fs.FileMode(0o700)
			if info, err := d.Info(); err == nil {
				perm = info.Mode().Perm() | 0o700
			}
			if err := to.Mkdir(rel, perm); err != nil && !errors.Is(err, fs.ErrExist) {
				c.Failed++
				return fs.SkipDir
			}
			if info, err := to.Lstat(rel); err != nil || !info.IsDir() {
				// A file or a link stands where the folder would go.
				c.Failed++
				return fs.SkipDir
			}
			return nil
		case !d.Type().IsRegular():
			c.Held++
			return nil
		case unproven[rel]:
			return nil
		}
		// A file an earlier run of this copy put in place, still with the
		// identity it had then, was copied by it.
		if e, ok := copied[rel]; ok {
			if size, ok := copiedSize(from, to, rel, e.ID); ok {
				c.Copied++
				if e.Attrs || directoryAttrs(from, rel) {
					c.Attrs++
				}
				total += size
				return nil
			}
		}
		n, err := copyOne(from, to, rel, carryTotal-total, log)
		switch {
		case errors.Is(err, fs.ErrExist):
			c.There++
		case errors.Is(err, errAttrs):
			c.Copied++
			c.Attrs++
			total += n
		case err != nil:
			c.Failed++
		default:
			c.Copied++
			total += n
		}
		return nil
	})
	if log != nil {
		log.f.Close()
		if err == nil {
			// The names each file used are gone by now unless a removal
			// failed, which keeps the list for the next copy.
			left, err = clearTemps(from, to, temps)
			c.Interrupted = len(left)
			c.InterruptedNames = left
		}
	}
	return c, err
}

// ClearCarry removes what a copy cut short left in to and returns the names it
// kept, as CarryRoots does first. from is nil when the folder copied from is
// gone, and then a half-written file is kept.
func ClearCarry(from, to *os.Root, temps string) ([]string, error) {
	return clearTemps(from, to, temps)
}

// tempEntry is one line of a copy's list of names. A temporary file has its
// identity; a final name written in place, when links are not supported, is
// Partial until a later line marks it Done.
type tempEntry struct {
	Name    string `json:"name"`
	ID      string `json:"id,omitempty"`
	Partial bool   `json:"partial,omitempty"`
	Done    bool   `json:"done,omitempty"`
	Kept    bool   `json:"kept,omitempty"`
	// Copied is a final name the copy filled, kept on the list until the
	// result is saved, so a run again counts it as copied.
	Copied bool `json:"copied,omitempty"`
	Attrs  bool `json:"attrs,omitempty"`
}

// tempLog appends to the list of names a copy makes, each line on disk
// before the copy goes on.
type tempLog struct{ f *os.File }

func openTemps(path string) (*tempLog, error) {
	if path == "" {
		return nil, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	return &tempLog{f: f}, nil
}

func (l *tempLog) add(e tempEntry) error {
	if l == nil {
		return nil
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if _, err := l.f.Write(append(data, '\n')); err != nil {
		return err
	}
	return l.f.Sync()
}

// clearTemps removes the names a list at path records that are still in to
// with the identity recorded. Unresolved names stay on the list until the
// session records the copy result.
func clearTemps(from, to *os.Root, path string) ([]string, error) {
	return processTemps(from, to, path, true)
}

// ErrCarryDestination marks a read failure in the destination of an interrupted copy.
var ErrCarryDestination = errors.New("could not read the copy destination")

// ErrCarryRecord marks a copy's list of names that could not be read.
var ErrCarryRecord = errors.New("could not read the copy record")

// DamagedCarryRecord identifies a complete entry that cannot be used for recovery.
type DamagedCarryRecord struct {
	Path string
	Line int
}

func (e *DamagedCarryRecord) Error() string {
	return fmt.Sprintf("copy record %s is damaged at line %d", e.Path, e.Line)
}

func (e *DamagedCarryRecord) Unwrap() error { return ErrCarryRecord }

// InspectCarry lists unresolved names without changing the journal or its files.
// With the destination unavailable, every outstanding name is reported.
func InspectCarry(from, to *os.Root, path string) ([]string, error) {
	return processTemps(from, to, path, false)
}

func processTemps(from, to *os.Root, path string, clean bool) ([]string, error) {
	if path == "" {
		return nil, nil
	}
	records, err := readCarryEntries(path)
	if err != nil || records == nil {
		return nil, err
	}
	var entries, copied []tempEntry
	done := map[string]bool{}
	for _, e := range records {
		if e.Done {
			done[e.Name] = true
		}
		if e.Copied {
			copied = append(copied, e)
		} else if !e.Done {
			entries = append(entries, e)
		}
	}
	var kept []string
	for _, e := range entries {
		if (!e.Kept && e.ID == "") || (e.Partial && done[e.Name]) {
			continue
		}
		if to == nil {
			kept = append(kept, e.Name)
			continue
		}
		info, err := to.Lstat(e.Name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrCarryDestination, err)
		}
		if e.Kept || !info.Mode().IsRegular() || FileID(info) != e.ID {
			kept = append(kept, e.Name)
			continue
		}
		if e.Partial {
			match, err := compareCopyPrefix(from, to, e.Name, info)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrCarryDestination, err)
			}
			// A partial that differs from its source is still the copy's
			// own file, whichever side changed, so it is kept and named.
			if match != partialMatches {
				kept = append(kept, e.Name)
				continue
			}
		}
		if !clean {
			continue
		}
		if err := to.Remove(e.Name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			kept = append(kept, e.Name)
		}
	}
	slices.Sort(kept)
	kept = slices.Compact(kept)
	if !clean {
		return kept, nil
	}
	if len(kept) > 0 || len(copied) > 0 {
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		for _, name := range kept {
			if err := enc.Encode(tempEntry{Name: name, Kept: true}); err != nil {
				return nil, err
			}
		}
		for _, e := range copied {
			if err := enc.Encode(e); err != nil {
				return nil, err
			}
		}
		return kept, config.WriteAtomic(path, buf.Bytes(), 0600)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return kept, nil
}

type partialMatch uint8

const (
	partialUnknown partialMatch = iota
	partialDifferent
	partialMatches
)

// A partial file may have been edited in place since the copy stopped.
// Only discard it if all its bytes can be recovered from the source.
func compareCopyPrefix(from, to *os.Root, name string, partial os.FileInfo) (partialMatch, error) {
	if from == nil || partial.Size() > carryFile {
		return partialUnknown, nil
	}
	prefix := func(root *os.Root, expected os.FileInfo) ([]byte, error) {
		info, err := root.Lstat(name)
		if err != nil || !info.Mode().IsRegular() {
			return nil, err
		}
		f, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err = f.Stat()
		if err != nil || !info.Mode().IsRegular() || (expected != nil && !os.SameFile(info, expected)) {
			return nil, err
		}
		h := sha256.New()
		if _, err = io.CopyN(h, f, partial.Size()); err != nil {
			return nil, err
		}
		return h.Sum(nil), nil
	}
	dest, err := prefix(to, partial)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return partialUnknown, nil
	}
	if err != nil || dest == nil {
		return partialUnknown, err
	}
	source, err := prefix(from, nil)
	if err != nil || source == nil {
		return partialUnknown, nil
	}
	partialHashed(name)
	now, err := to.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return partialUnknown, nil
	}
	if err != nil {
		return partialUnknown, err
	}
	if !os.SameFile(partial, now) || partial.Size() != now.Size() || !partial.ModTime().Equal(now.ModTime()) {
		return partialUnknown, nil
	}
	if !bytes.Equal(source, dest) {
		return partialDifferent, nil
	}
	return partialMatches, nil
}

// partialHashed runs between hashing a partial copy and checking it again.
// Tests replace it to change the file in between.
var partialHashed = func(name string) {}

// errTooLarge is a file past what is left of the copy limits.
var errTooLarge = errors.New("the file is past the copy limit")

// linkFile puts a second name on a file through a root. Tests replace it to
// stand for a volume without hard links.
var linkFile = func(r *os.Root, oldname, newname string) error { return r.Link(oldname, newname) }

// linkUnsupported reports whether a link failed because the volume takes
// none, as exFAT, FAT and many network shares do.
func linkUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EPERM)
}

// copyOne copies one file, at most room bytes, to a temporary name and links
// it into place, which fails rather than replace a file. Without links the
// final name is created new. Each name is listed before it is written.
func copyOne(from, to *os.Root, rel string, room int64, log *tempLog) (int64, error) {
	if _, err := to.Lstat(rel); err == nil {
		return 0, fs.ErrExist
	}
	in, err := from.Open(rel)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return 0, err
	}
	tmp := filepath.Join(filepath.Dir(rel), ".carry-"+randomHex(6))
	out, err := to.OpenFile(tmp, os.O_RDWR|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return 0, err
	}
	defer to.Remove(tmp)
	defer out.Close()
	if err := logOpened(log, out, tmp, false); err != nil {
		return 0, err
	}
	limit := min(int64(carryFile), room)
	n, err := io.Copy(out, io.LimitReader(in, limit+1))
	if err == nil && n > limit {
		err = errTooLarge
	}
	if err == nil {
		err = out.Sync()
	}
	if err != nil {
		return 0, err
	}
	attrs := hasAttrs(in)
	err = linkFile(to, tmp, rel)
	if err != nil && linkUnsupported(err) {
		if _, err = out.Seek(0, io.SeekStart); err == nil {
			err = fillNew(to, rel, out, info.Mode().Perm(), log, attrs)
		}
	} else if err == nil {
		err = logCopied(log, out, rel, attrs)
	}
	if err != nil {
		return 0, err
	}
	if attrs {
		return n, errAttrs
	}
	return n, nil
}

// errAttrs is a file copied without the extended attributes or resource fork
// it carries.
var errAttrs = errors.New("the file's extended attributes were not copied")

// logCopied records the identity of the open destination that received the bytes.
func logCopied(log *tempLog, file *os.File, rel string, attrs bool) error {
	if log == nil {
		return nil
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	return log.add(tempEntry{Name: rel, ID: FileID(info), Copied: true, Attrs: attrs})
}

// copiedSize verifies the entire earlier copy before counting it on a retry.
func copiedSize(from, to *os.Root, rel, id string) (int64, bool) {
	dest, err := to.Lstat(rel)
	if err != nil || !dest.Mode().IsRegular() || FileID(dest) != id {
		return 0, false
	}
	source, err := from.Lstat(rel)
	if err != nil || !source.Mode().IsRegular() || source.Size() != dest.Size() {
		return 0, false
	}
	match, err := compareCopyPrefix(from, to, rel, dest)
	if err != nil || match != partialMatches {
		return 0, false
	}
	now, err := from.Lstat(rel)
	if err != nil || !os.SameFile(source, now) || source.Size() != now.Size() || !source.ModTime().Equal(now.ModTime()) {
		return 0, false
	}
	return dest.Size(), true
}

func readCarryEntries(path string) ([]tempEntry, error) {
	if path == "" {
		return nil, nil
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCarryRecord, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrCarryRecord, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrCarryRecord, err)
	}
	entries := []tempEntry{}
	for line := range bytes.Lines(raw) {
		// An interrupted append may leave an incomplete JSON value at EOF.
		if line[len(line)-1] != '\n' && !json.Valid(line) {
			break
		}
		var e tempEntry
		if len(line) > 1<<20 || json.Unmarshal(line, &e) != nil || e.Name == "" {
			return nil, &DamagedCarryRecord{Path: path, Line: len(entries) + 1}
		}
		entries = append(entries, e)
	}
	return entries, nil
}

func copiedEntries(path string) (map[string]tempEntry, error) {
	entries, err := readCarryEntries(path)
	if err != nil {
		return nil, err
	}
	out := map[string]tempEntry{}
	for _, e := range entries {
		if e.Copied && e.ID != "" {
			out[e.Name] = e
		}
	}
	return out, nil
}

// logOpened puts a file just created on the list, by its identity.
func logOpened(log *tempLog, f *os.File, name string, partial bool) error {
	if log == nil {
		return nil
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return log.add(tempEntry{Name: name, ID: FileID(info), Partial: partial})
}

// fillNew creates rel, which must not exist, and copies src into it. A file
// that does not fill whole is removed again.
func fillNew(to *os.Root, rel string, src io.Reader, perm fs.FileMode, log *tempLog, attrs bool) error {
	out, err := to.OpenFile(rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if err := logOpened(log, out, rel, true); err != nil {
		out.Close()
		to.Remove(rel)
		return err
	}
	_, err = io.Copy(out, src)
	if err == nil {
		err = out.Sync()
	}
	if err == nil {
		err = log.add(tempEntry{Name: rel, Done: true})
	}
	if err == nil {
		err = logCopied(log, out, rel, attrs)
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		if to.Remove(rel) == nil {
			log.add(tempEntry{Name: rel, Done: true})
		}
		return err
	}
	return nil
}
