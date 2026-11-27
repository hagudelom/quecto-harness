package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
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

// InScratchRoot reports whether path is root or lies inside it, by name or
// with the links in either followed.
func InScratchRoot(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	return config.Within(filepath.Clean(root), filepath.Clean(path)) ||
		config.Within(config.ResolveLinks(root), config.ResolveLinks(path))
}

// RemoveAside removes the folder dir in root if it has identity id. The
// identity is written beside a private name before the folder is renamed to
// it, so the sweep can finish a removal cut short. A folder that fails the
// check is kept under the private name.
func RemoveAside(root, dir, id string) error {
	if parent := filepath.Dir(dir); parent != config.ResolveLinks(root) && parent != filepath.Clean(root) {
		return fmt.Errorf("%s is not in %s", dir, root)
	}
	if id == "" {
		return fmt.Errorf("the identity of %s is not known, so it is kept", dir)
	}
	aside := filepath.Join(filepath.Dir(dir), removalPrefix+randomHex(6))
	if err := os.WriteFile(aside+".id", []byte(id), 0o600); err != nil {
		return err
	}
	if err := os.Rename(dir, aside); err != nil {
		os.Remove(aside + ".id")
		return err
	}
	err := purge(aside, id)
	if errors.Is(err, errNotTheFolder) {
		// It stays aside, out of the sweep's reach, rather than go back under a
		// name something else may hold by now.
		os.Remove(aside + ".id")
		return fmt.Errorf("%s was not the folder to remove, and is kept as %s", dir, aside)
	}
	return err
}

// errNotTheFolder is a folder whose identity is not the one written down.
var errNotTheFolder = errors.New("the folder is not the one to remove")

// purge empties and removes the folder at path if, opened, it has identity
// id, then drops the identity file. The folder is opened through its parent,
// which refuses a link that leads out of the parent, and what is removed is
// reached through the open folder, so a swap of the name meanwhile changes
// nothing. The last step removes the name only if it is an empty folder.
func purge(path, id string) error {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer parent.Close()
	// A check that cannot be made is an error, which keeps the identity file
	// for a later try; only a type or identity seen to differ discards it.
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
	if err := removeEmptyDir(path); err != nil {
		return err
	}
	os.Remove(path + ".id")
	return nil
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

// Sweep limits. An empty folder no conversation holds goes after an hour, one
// with files after a week in which nothing in it changed.
const (
	sweepEmpty = time.Hour
	sweepFull  = 7 * 24 * time.Hour
)

// sweepGrace is how long after the first sweep a folder's date has to be for
// the sweep to take it.
const sweepGrace = 24 * time.Hour

// Sweep removes the scratch folders in root that no session claims and that
// have sat unused long enough. A folder is only taken when its name dates it
// more than a day after since, the time the harness first swept, so folders
// from a session store it never knew are left alone. It returns the folders
// it removed.
func Sweep(root string, claims []string, since, now time.Time) []string {
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	held := map[string]bool{}
	for _, c := range claims {
		held[filepath.Clean(c)] = true
		held[config.ResolveLinks(c)] = true
	}
	entries, err := os.ReadDir(real)
	if err != nil {
		return nil
	}
	var removed []string
	for _, e := range entries {
		dir := filepath.Join(real, e.Name())
		// A removal cut short is finished, for the folder whose identity was
		// written down before it was moved.
		if removalName.MatchString(e.Name()) && e.IsDir() && !held[dir] {
			if id, err := os.ReadFile(dir + ".id"); err == nil && len(id) > 0 && purge(dir, string(id)) == nil {
				removed = append(removed, dir)
			}
			continue
		}
		m := scratchName.FindStringSubmatch(e.Name())
		if m == nil || held[dir] {
			continue
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		made, err := time.Parse(scratchDate, m[1])
		if err != nil || !made.After(since.Add(sweepGrace)) || made.After(now) {
			continue
		}
		inside, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		if len(inside) == 0 {
			if now.Sub(info.ModTime()) < sweepEmpty {
				continue
			}
		} else if latest, ok := newest(dir); !ok || now.Sub(latest) < sweepFull {
			continue
		}
		if err := RemoveAside(real, dir, FileID(info)); err == nil {
			removed = append(removed, dir)
		}
	}
	return removed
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
		if info.ModTime().After(latest) {
			latest = info.ModTime()
		}
		return nil
	})
	return latest, ok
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
	return CarryRoots(from, to)
}

// CarryRoots is CarryScratch between two folders already open, so a caller
// that checked which folders they are copies between those very ones.
func CarryRoots(from, to *os.Root) (Carried, error) {
	var c Carried
	var err error
	var total int64
	entries := 0
	err = fs.WalkDir(from.FS(), ".", func(rel string, d fs.DirEntry, err error) error {
		if rel == "." {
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
		}
		n, err := copyOne(from, to, rel, carryTotal-total)
		switch {
		case errors.Is(err, fs.ErrExist):
			c.There++
		case err != nil:
			c.Failed++
		default:
			c.Copied++
			total += n
		}
		return nil
	})
	return c, err
}

// errTooLarge is a file past what is left of the copy limits.
var errTooLarge = errors.New("the file is past the copy limit")

// copyOne copies one file. The bytes are counted as they are copied, since
// the source may grow after it was listed. The file is written under a short
// temporary name beside its final one and linked into place through the
// root, which fails rather than replace a file already there.
func copyOne(from, to *os.Root, rel string, room int64) (int64, error) {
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
	out, err := to.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return 0, err
	}
	defer to.Remove(tmp)
	limit := min(int64(carryFile), room)
	n, err := io.Copy(out, io.LimitReader(in, limit+1))
	if err == nil && n > limit {
		err = errTooLarge
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	return n, to.Link(tmp, rel)
}
