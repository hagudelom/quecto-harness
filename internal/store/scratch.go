package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// scratchName is the name of a folder made for a conversation without a
// project: the UTC date it was made and six random hex digits.
var scratchName = regexp.MustCompile(`^scratch-(\d{4}-\d{2}-\d{2})-[0-9a-f]{6}$`)

// MintScratch makes a new, empty folder for a conversation started without a
// project, private to the account, and returns its path with the links in
// root followed.
func MintScratch(root string, now time.Time) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("Create %s: check the permissions on its parent", root)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("Resolve %s: %w", root, err)
	}
	for range 5 {
		b := make([]byte, 3)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		dir := filepath.Join(real, "scratch-"+now.UTC().Format("2006-01-02")+"-"+hex.EncodeToString(b))
		err := os.Mkdir(dir, 0o700)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("Create %s: check the permissions on %s", dir, real)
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
	return under(filepath.Clean(root), filepath.Clean(path)) || under(resolved(root), resolved(path))
}

func under(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// resolved follows the links in the part of path that exists.
func resolved(path string) string {
	p, tail := filepath.Clean(path), ""
	for {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(real, tail)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Clean(path)
		}
		tail = filepath.Join(filepath.Base(p), tail)
		p = parent
	}
}

// Sweep limits. An empty folder no conversation holds goes after an hour, one
// with files after a week in which nothing in it changed.
const (
	sweepEmpty = time.Hour
	sweepFull  = 7 * 24 * time.Hour
)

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
		held[resolved(c)] = true
	}
	entries, err := os.ReadDir(real)
	if err != nil {
		return nil
	}
	var removed []string
	for _, e := range entries {
		dir := filepath.Join(real, e.Name())
		m := scratchName.FindStringSubmatch(e.Name())
		if m == nil || held[dir] {
			continue
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		made, err := time.Parse("2006-01-02", m[1])
		if err != nil || !made.After(since.Add(24*time.Hour)) || made.After(now) {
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
		if err := os.RemoveAll(dir); err == nil {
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
// behind rather than copy.
var dependencyDirs = map[string]bool{"node_modules": true, ".venv": true, "vendor": true}

// repoDirs are repository metadata, which a move never copies.
var repoDirs = map[string]bool{".git": true, ".hg": true, ".svn": true}

// CarryScratch copies the files in src into dst at the same relative paths.
// A path dst already has is kept as it is. Links and special files are held
// back, and a file whose copy fails is removed again, so dst gains only
// whole files this copy made.
func CarryScratch(src, dst string) Carried {
	var c Carried
	var total int64
	entries := 0
	filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if p == src {
			return err
		}
		if err != nil {
			c.Failed++
			return nil
		}
		if entries++; entries > carryEntries || total > carryTotal {
			c.Stopped = true
			return filepath.SkipAll
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			c.Failed++
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir() && dependencyDirs[d.Name()]:
			c.Dependencies++
			return filepath.SkipDir
		case d.IsDir() && repoDirs[d.Name()]:
			c.Held++
			return filepath.SkipDir
		case d.IsDir():
			info, err := d.Info()
			if err != nil {
				c.Failed++
				return filepath.SkipDir
			}
			if err := os.MkdirAll(target, info.Mode().Perm()|0o700); err != nil {
				c.Failed++
				return filepath.SkipDir
			}
			return nil
		case !d.Type().IsRegular():
			c.Held++
			return nil
		}
		info, err := d.Info()
		if err != nil {
			c.Failed++
			return nil
		}
		if info.Size() > carryFile || total+info.Size() > carryTotal {
			c.Failed++
			return nil
		}
		switch err := copyNew(p, target, info.Mode().Perm()); {
		case errors.Is(err, fs.ErrExist):
			c.There++
		case err != nil:
			c.Failed++
		default:
			c.Copied++
			total += info.Size()
		}
		return nil
	})
	return c
}

// copyNew copies a file to a path that must not exist yet. A copy that does
// not finish is removed, and only the file it made.
func copyNew(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
	}
	return err
}
