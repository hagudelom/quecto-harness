package mcp

import (
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type catalogView struct {
	Project string `json:"project,omitempty"`
	Tools   []Tool `json:"tools"`
}

type diskCatalog struct {
	Version  int    `json:"version,omitempty"`
	Launch   string `json:"launch"`
	Template string `json:"template,omitempty"`
	catalogView
}

const serverPart = `[A-Za-z0-9_-]{1,32}`

var catalogServer = regexp.MustCompile(`^` + serverPart + `$`)
var catalogName = regexp.MustCompile(`^(` + serverPart + `|~[0-9a-f]{2,64})(?:\.([0-9a-f]{64}))?\.json$`)
var catalogTemp = regexp.MustCompile(`^\.catalog-(?:([1-9][0-9]*)-)?[0-9]+$`)
var catalogDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func catalogStem(server string) string {
	return "~" + hex.EncodeToString([]byte(server))
}

func catalogParts(name string) (server, project string, ok bool) {
	match := catalogName.FindStringSubmatch(name)
	if match == nil {
		return "", "", false
	}
	server = match[1]
	if raw, encoded := strings.CutPrefix(server, "~"); encoded {
		b, err := hex.DecodeString(raw)
		if err != nil || !catalogServer.Match(b) {
			return "", "", false
		}
		server = string(b)
	}
	return server, match[2], true
}

func (m *Manager) statusPath(server string) string {
	return filepath.Join(m.cacheDir, ".last-"+catalogStem(server)+".json")
}

func (m *Manager) readCatalog(path string) (diskCatalog, bool) {
	return decodeCatalog(m.readFile(path))
}

func decodeCatalog(raw []byte, err error) (diskCatalog, bool) {
	var c diskCatalog
	if err != nil || json.Unmarshal(raw, &c) != nil || c.Tools == nil || c.Launch == "" || (c.Version != 0 && c.Version != 1) {
		return diskCatalog{}, false
	}
	return c, true
}

func (m *Manager) lastCatalog(s Server, projects []string) (catalogView, bool) {
	if m.cacheDir == "" || !catalogServer.MatchString(s.Name) {
		return catalogView{}, false
	}
	if c, ok := m.readCatalog(m.statusPath(s.Name)); ok && c.Launch == m.launchDigest(s, keyFor(s, c.Project)) {
		return c.catalogView, true
	}
	if !s.PerProject() {
		tools, ok := m.readCache(s, keyFor(s, ""))
		return catalogView{Tools: tools}, ok
	}
	// Some catalogs identify the project only by its path hash. Match
	// configured project paths and select the newest valid listing.
	var latest catalogView
	var at time.Time
	for _, project := range append([]string{""}, projects...) {
		k := keyFor(s, project)
		info, err := os.Stat(m.catalogPath(k))
		if err != nil || !info.Mode().IsRegular() || (latest.Tools != nil && !info.ModTime().After(at)) {
			continue
		}
		if c, ok := m.readCatalog(m.catalogPath(k)); ok && c.Launch == m.launchDigest(s, k) {
			latest, at = catalogView{Project: project, Tools: c.Tools}, info.ModTime()
		}
	}
	return latest, latest.Tools != nil
}

func (m *Manager) evictCatalogs(server string) {
	entries, _ := os.ReadDir(m.cacheDir)
	for _, entry := range entries {
		name, status := strings.CutPrefix(entry.Name(), ".last-")
		owner, hash, ok := catalogParts(name)
		if !ok || owner != server || !entry.Type().IsRegular() || (status && hash != "") {
			continue
		}
		path := filepath.Join(m.cacheDir, entry.Name())
		c, valid := decodeCatalog(os.ReadFile(path))
		if !valid || !catalogDigest.MatchString(c.Launch) {
			log.Printf("Unrecognized catalog file %s: inspect it before removing it", path)
			continue
		}
		_ = os.Remove(path)
	}
}

func (m *Manager) cleanCatalogs(servers map[string]Server) {
	entries, _ := os.ReadDir(m.cacheDir)
	projectServers := map[string]bool{}
	present := make(map[string]bool, len(entries))
	for _, entry := range entries {
		present[entry.Name()] = true
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		name := entry.Name()
		path := filepath.Join(m.cacheDir, name)
		if tmp := catalogTemp.FindStringSubmatch(name); tmp != nil {
			if tmp[1] != "" {
				pid, err := strconv.Atoi(tmp[1])
				if err != nil || !catalogProcessGone(pid) {
					continue
				}
			}
			_ = os.Remove(path)
			continue
		}
		catalog, status := strings.CutPrefix(name, ".last-")
		server, projectHash, recognized := catalogParts(catalog)
		if !recognized || (status && projectHash != "") {
			continue
		}
		s, configured := servers[server]
		c, ok := m.readCatalog(path)
		if !ok || !catalogDigest.MatchString(c.Launch) {
			if !configured {
				log.Printf("Unrecognized catalog file %s: inspect it before removing it", path)
			}
			continue
		}
		if !configured {
			_ = os.Remove(path)
			continue
		}
		if projectHash != "" {
			projectServers[server] = true
		}
		digest := m.launchDigest(s, keyFor(s, c.Project))
		if digest == "" {
			continue
		}
		if projectHash != "" && c.Version == 0 && c.Project == "" {
			if !s.PerProject() || (c.Template != "" && c.Template != digest) {
				_ = os.Remove(path)
				continue
			}
			if c.Template == "" {
				if err := bindCatalogTemplate(path, c, digest); err != nil {
					log.Printf("Could not record the launch for %s: %v", path, err)
					continue
				}
			}
		} else if digest != c.Launch {
			_ = os.Remove(path)
			continue
		}
		if !strings.HasPrefix(catalog, "~") {
			m.migrateCatalog(path, s, projectHash, status, present[s.Name+".json"])
		}
	}
	for name := range projectServers {
		m.trimProjects(name, "")
	}
}

// A project path hash cannot reconstruct the expanded command. Bind the
// catalog to the launch template until a known project can verify its digest.
func bindCatalogTemplate(path string, c diskCatalog, digest string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	c.Template = digest
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := stageFile(filepath.Dir(path), data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := os.Chtimes(tmp, info.ModTime(), info.ModTime()); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (m *Manager) migrateCatalog(path string, s Server, projectHash string, status, legacyTurn bool) {
	name := catalogStem(s.Name)
	if projectHash != "" {
		name += "." + projectHash
	}
	target := filepath.Join(m.cacheDir, name+".json")
	if status {
		target = m.statusPath(s.Name)
		if !s.PerProject() {
			// A shared turn can be newer than the last separate Test listing.
			last, err := os.Stat(path)
			turns := []string{m.cachePath(s.Name)}
			if legacyTurn {
				turns = append(turns, filepath.Join(m.cacheDir, s.Name+".json"))
			}
			for _, turn := range turns {
				info, statErr := os.Stat(turn)
				if err == nil && statErr == nil && info.ModTime().After(last.ModTime()) {
					c, ok := m.readCatalog(turn)
					if ok && c.Launch == m.launchDigest(s, keyFor(s, "")) {
						_ = os.Remove(path)
						return
					}
				}
			}
		}
	}
	if _, err := os.Lstat(target); os.IsNotExist(err) {
		if err := os.Rename(path, target); err != nil {
			log.Printf("Could not migrate catalog %s: %v", path, err)
		}
	} else if err == nil {
		if _, ok := m.readCatalog(target); ok {
			_ = os.Remove(path)
		} else {
			log.Printf("Inspect %s before replacing it with %s", target, path)
		}
	}
}

const maxProjectCatalogs = 32

func (m *Manager) trimProjects(server, published string) {
	type catalog struct {
		name string
		at   time.Time
	}
	var files []catalog
	entries, _ := os.ReadDir(m.cacheDir)
	for _, entry := range entries {
		owner, project, ok := catalogParts(entry.Name())
		if !ok || owner != server || project == "" || !entry.Type().IsRegular() {
			continue
		}
		if info, err := entry.Info(); err == nil {
			files = append(files, catalog{entry.Name(), info.ModTime()})
		}
	}
	if len(files) <= maxProjectCatalogs {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].name != files[j].name && (files[i].name == published || files[j].name == published) {
			return files[i].name == published
		}
		if files[i].at.Equal(files[j].at) {
			return files[i].name < files[j].name
		}
		return files[i].at.After(files[j].at)
	})
	for _, file := range files[maxProjectCatalogs:] {
		_ = os.Remove(filepath.Join(m.cacheDir, file.name))
	}
}
