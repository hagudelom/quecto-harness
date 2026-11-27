// Package store persists sessions, one JSON file each, and keeps an index for
// the sidebar. It does not know what a turn is.
package store

import (
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jesdga95/quecto-harness/internal/config"
	"github.com/jesdga95/quecto-harness/internal/llm"
)

var ErrNotFound = errors.New("No session with that id")

// Entry is one row of a session. Kind drives rendering; InContext drives what
// is sent to the model.
type Entry struct {
	Seq  int    `json:"seq"`
	Kind string `json:"kind"`
	Role string `json:"role"`

	Content   string `json:"content,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`

	ToolCalls  []llm.ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
	ToolName   string         `json:"tool_name,omitempty"`
	ExitCode   *int           `json:"exit_code,omitempty"`
	Truncated  bool           `json:"truncated,omitempty"`
	// TodoNote is the plan step the model reads under this result. It is kept
	// beside the output rather than inside it, so a row shows what the tool
	// answered and a later request sends the bytes it first sent.
	TodoNote string `json:"todo_note,omitempty"`

	Permission  *PermissionRecord `json:"permission,omitempty"`
	Attachments []Attachment      `json:"attachments,omitempty"`
	// Usage is what the model call that produced this entry reported. Entries
	// written before it was kept, and entries no call produced, have none.
	Usage *CallUsage `json:"usage,omitempty"`
	// Edited is set on a user entry whose text was rewritten and sent again.
	Edited bool `json:"edited,omitempty"`
	// From names the agent a message came from. Empty is the person.
	From string `json:"from,omitempty"`
	// FromSession is the session it was sent from, which is the handle a reply
	// is addressed to. Empty is the person.
	FromSession string `json:"from_session,omitempty"`

	InContext bool           `json:"in_context"`
	Visible   bool           `json:"visible"`
	At        time.Time      `json:"at"`
	Meta      map[string]any `json:"meta,omitempty"`
}

// Attachment is a file the user attached to a message. Text is kept here and
// inlined into the prompt; an image lives in the file store and Kind says
// which of the two this is.
type Attachment struct {
	Path  string `json:"path"`
	Kind  string `json:"kind"`
	Mime  string `json:"mime,omitempty"`
	Bytes int    `json:"bytes"`
	// File is the id in the file store, for an image, a document or a video.
	File string `json:"file,omitempty"`
	// Content is the whole file, for text.
	Content string `json:"content,omitempty"`
	// Refused is the model server's reason for not reading the file. A
	// refused file is named in the prompt and no longer sent.
	Refused string `json:"refused,omitempty"`
}

// CallUsage is what one model call spent, kept on the entry that call
// produced. A turn's and a session's totals are the sum over these, so a stop
// that ends a turn in the middle leaves every call that ran still counted, and
// the numbers can be recomputed from the saved session.
type CallUsage struct {
	// Reported says the server named the counts. A call cut off before any
	// usage frame arrives has it false, which is unknown rather than zero.
	Reported bool `json:"reported"`
	// Stopped is set when this harness ended the call rather than the model.
	Stopped bool `json:"stopped,omitempty"`
	// Compaction is set when the call wrote a summary instead of a reply. Its
	// prompt counted the messages the summary replaces, so it is never read as
	// a measure of what is in context now.
	Compaction bool `json:"compaction,omitempty"`
	// Prompt counts the cached part. Cached is nil where the server did not
	// say how much of it it reused, which is not a cache that held nothing.
	Prompt     int  `json:"prompt,omitempty"`
	Completion int  `json:"completion,omitempty"`
	Cached     *int `json:"cached,omitempty"`
	// ToolTokens is the estimated cost of the tool schemas this request sent.
	ToolTokens int `json:"tool_tokens,omitempty"`
	// FirstMs is the wait before the first token, GenMs the time spent
	// producing, TotalMs the whole request. Measured here, since no server
	// reports them alike; a request that streamed nothing has no first time.
	FirstMs int64 `json:"first_ms,omitempty"`
	GenMs   int64 `json:"gen_ms,omitempty"`
	TotalMs int64 `json:"total_ms,omitempty"`
	// PerSecond is the generation rate the server named, where it named one.
	PerSecond float64 `json:"per_second,omitempty"`
}

// LastMeasured is the newest entry whose call reported counts that stand in
// the context now, with its record, or -1 and nil where no such call is kept.
// A summary's prompt counted the messages it replaces, and a call that
// streamed no usage report says nothing, so neither measures what is there.
// A call made before a summary in context measured the messages it replaced.
func LastMeasured(entries []Entry) (int, *CallUsage) {
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Kind == "compaction" && entries[i].InContext {
			return -1, nil
		}
		u := entries[i].Usage
		if u != nil && u.Reported && !u.Compaction {
			return i, u
		}
	}
	return -1, nil
}

// PermissionRecord is the decision as it was made, kept so a reloaded page
// shows the card in its answered state.
type PermissionRecord struct {
	ID       string `json:"id"`
	Tool     string `json:"tool"`
	Command  string `json:"command,omitempty"`
	Path     string `json:"path,omitempty"`
	Decision string `json:"decision"`
	Prefix   string `json:"prefix,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Todo is one step of the plan the model keeps for the session. Status is
// pending, in_progress or completed.
type Todo struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

// Plan is a plan in its sections. Plan mode writes it as a draft, and once
// approved execute mode carries it in its system prompt and its steps are what
// the todo list started from.
type Plan struct {
	Title      string   `json:"title"`
	Goal       string   `json:"goal"`
	Code       []string `json:"code"`
	Tests      []string `json:"tests"`
	Validation []string `json:"validation"`
	Migration  string   `json:"migration"`
	Risks      []string `json:"risks"`
	Steps      []string `json:"steps"`
	Open       []string `json:"open"`
}

// Session is the on-disk document. The system prompt is not in it: it is
// regenerated on every request, so editing the prompt reaches old sessions.
type Session struct {
	ID      string `json:"id"`
	Project string `json:"project"`
	// Agent is the agent this session last ran under. It is the only record of
	// that after a restart, which is what tells a reloaded session it moved.
	Agent string `json:"agent"`
	// Parent names the session that launched this one, for a subagent run.
	// Empty is a conversation somebody started.
	Parent string `json:"parent,omitempty"`
	Model  string `json:"model"`
	// Mode is the work mode the next turn runs in.
	Mode config.WorkMode `json:"mode"`
	// Effort replaces the agent's thinking level for this session. Empty is
	// the agent's own.
	Effort config.Effort `json:"effort,omitempty"`
	// Toolset is the set every turn is offered, fixed when the session was
	// created. Empty reads as full.
	Toolset config.Toolset `json:"toolset"`
	// Plan is the last plan the user approved, or nil.
	Plan *Plan `json:"plan,omitempty"`
	// Draft is the plan being written in plan mode, or nil. It stays after
	// approval, so the panel still shows the plan being carried out.
	Draft *Plan  `json:"draft,omitempty"`
	Title string `json:"title"`
	// Named is set when the user typed the title. Nothing overwrites it.
	Named       bool      `json:"named"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`
	NCtx        int       `json:"n_ctx"`
	NCtxSource  string    `json:"n_ctx_source"`
	Compactions int       `json:"compactions"`
	// ContextBase is the estimated fixed part of every prompt this model sees.
	ContextBase *ContextBase `json:"context_base,omitempty"`
	Todos       []Todo       `json:"todos,omitempty"`
	Entries     []Entry      `json:"entries"`

	// Scratch is set while Project is a folder the harness made for a
	// conversation started without one. Such a folder is not in the project
	// list and goes when the conversation does.
	Scratch bool `json:"scratch,omitempty"`
	// ScratchID is the identity of that folder when it was made.
	ScratchID string `json:"scratch_id,omitempty"`
	// Folders are folders outside Project that this conversation was given,
	// which its tools reach as if they were in the project.
	Folders []string `json:"folders,omitempty"`
	// Pending is the folder the conversation moves to when its turn ends.
	Pending string `json:"pending,omitempty"`
	// PendingGrant is set when the move added Pending to Folders, so a move
	// that does not happen takes back only that.
	PendingGrant bool `json:"pending_grant,omitempty"`
	// LeftIn is the scratch folder a move left behind, and CarryTo the folder
	// its files are copied into; the IDs are each folder's identity when the
	// move was made. Carried is what the copy did, nil until it has run.
	LeftIn    string   `json:"left_in,omitempty"`
	LeftInID  string   `json:"left_in_id,omitempty"`
	CarryTo   string   `json:"carry_to,omitempty"`
	CarryToID string   `json:"carry_to_id,omitempty"`
	Carried   *Carried `json:"carried,omitempty"`
}

// Carried counts what a move copied from a scratch folder into the new one.
type Carried struct {
	// To is the folder the files were copied into.
	To     string `json:"to,omitempty"`
	Copied int    `json:"copied"`
	// There is a file the new folder already had at that path, which was kept.
	There int `json:"there"`
	// Failed is a file whose copy did not finish.
	Failed int `json:"failed"`
	// Interrupted is a name an earlier copy cut short left in the new folder
	// that cannot be shown to be that copy's, which was kept.
	Interrupted            int      `json:"interrupted"`
	InterruptedNames       []string `json:"interrupted_names,omitempty"`
	DestinationUnavailable bool     `json:"destination_unavailable,omitempty"`
	// Attrs counts files and directories whose extended attributes or access
	// control lists the copy leaves behind.
	Attrs int `json:"attrs"`
	// Held is a link, a special file or repository metadata, which is never
	// copied.
	Held int `json:"held"`
	// Dependencies is a dependency folder, such as node_modules, left out.
	Dependencies int `json:"dependencies"`
	// Stopped is set when a limit cut the copy short.
	Stopped bool `json:"stopped,omitempty"`
	// Gone is set when the scratch folder was no longer there to copy from.
	Gone bool `json:"gone,omitempty"`
	// Reason says why nothing was copied, when a folder changed under the move.
	Reason string `json:"reason,omitempty"`
}

// Complete reports whether the copy brought every file across, so the folder
// it came from holds nothing the new one lacks.
func (c *Carried) Complete() bool {
	return c != nil && c.There == 0 && c.Failed == 0 && c.Interrupted == 0 && c.Attrs == 0 && c.Held == 0 && c.Dependencies == 0 &&
		!c.Stopped && !c.Gone && c.Reason == ""
}

// Keeps is the scratch folder a move left that holds files the move did not
// copy, or whose copy has not run, and which is kept after the conversation is
// deleted. Empty when there is none.
func (s *Session) Keeps() string {
	if s.LeftIn == "" || s.Parent != "" || s.Carried.Complete() || (s.Carried != nil && s.Carried.Gone) {
		return ""
	}
	return s.LeftIn
}

// ContextBase is the estimated token cost of the three parts of a prompt that
// never change: the system message, the project's rules inside it and the tool
// schemas. It is a character-count estimate rather than a measurement, so a
// turn re-takes it instead of anything having to notice a change.
type ContextBase struct {
	System int `json:"system"`
	Rules  int `json:"rules"`
	Tools  int `json:"tools"`
}

// Summary is what the sidebar needs, cheap enough to keep for every session.
type Summary struct {
	ID       string    `json:"id"`
	Project  string    `json:"project"`
	Agent    string    `json:"agent"`
	Parent   string    `json:"parent,omitempty"`
	Model    string    `json:"model"`
	Title    string    `json:"title"`
	Created  time.Time `json:"created"`
	Updated  time.Time `json:"updated"`
	Messages int       `json:"messages"`
	Bytes    int64     `json:"bytes"`
	// Fill is the context after the last call the server reported on, and zero
	// where it never reported one.
	Fill int `json:"fill,omitempty"`
	// Scratch, Pending and LeftIn are the session's, so the folders they name
	// can be told apart from ones no conversation holds.
	Scratch bool   `json:"scratch,omitempty"`
	Pending string `json:"-"`
	LeftIn  string `json:"-"`
	// Kept is the folder that stays when the conversation is deleted.
	Kept string `json:"kept,omitempty"`
}

// Sessions is the on-disk session set. One mutex per session id, so two
// sessions never serialise against each other.
type Sessions struct {
	dir string
	// id is the identity of dir when it was opened, which the records of
	// scratch folders made for these sessions are bound to; opened is dir as
	// it was then.
	id     string
	opened os.FileInfo

	mu    sync.RWMutex
	index map[string]Summary
	locks map[string]*sync.Mutex
	// unread names the session files Open could not read. While any is left,
	// no folder can be shown to belong to no conversation; Reread tries them
	// again.
	unread map[string]bool
}

var (
	namePattern = regexp.MustCompile(`^sess_[a-z2-7]{16}\.json$`)
)

// Open builds the index once. A file that does not parse is named and
// skipped, because one bad file must not stop the program.
func Open(dir string) (*Sessions, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("Create %s: check the permissions on its parent", dir)
	}
	s := &Sessions{dir: dir, index: map[string]Summary{}, locks: map[string]*sync.Mutex{}, unread: map[string]bool{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("Read %s: check the permissions on the folder", dir)
	}
	if info, err := os.Stat(dir); err == nil {
		s.id, s.opened = FileID(info), info
	}
	for _, e := range entries {
		if e.IsDir() {
			s.dropOrphan(e.Name())
			continue
		}
		if !namePattern.MatchString(e.Name()) {
			continue
		}
		sess, size, err := readSession(filepath.Join(dir, e.Name()))
		if err != nil {
			log.Printf("sessions/%s: %v: the file is skipped", e.Name(), err)
			s.unread[e.Name()] = true
			continue
		}
		s.index[sess.ID] = summarise(sess, size)
	}
	return s, nil
}

// dropOrphan removes the side folder name of a session whose file is gone,
// what is left of a delete that could not finish. It runs before any session
// is in use, so no session can be writing its first output there.
func (s *Sessions) dropOrphan(name string) {
	id, ok := strings.CutSuffix(name, ".files")
	if !ok || !namePattern.MatchString(id+".json") {
		return
	}
	if _, err := os.Lstat(s.path(id)); !errors.Is(err, os.ErrNotExist) {
		return
	}
	if err := os.RemoveAll(filepath.Join(s.dir, name)); err != nil {
		log.Printf("sessions/%s: %v: the folder is left behind", name, err)
	}
}

// readSession reads and decodes one session file, and returns its size. A
// record whose id is not the one its file name carries is an error, since it
// cannot be indexed or loaded under either.
func readSession(path string) (*Session, int64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	var sess Session
	if err := json.Unmarshal(raw, &sess); err != nil {
		return nil, 0, err
	}
	if sess.ID+".json" != filepath.Base(path) {
		return nil, 0, fmt.Errorf("the record names session %q, not the one its file name carries", sess.ID)
	}
	return &sess, int64(len(raw)), nil
}

// Identity is the identity of the session folder when it was opened, empty
// where the system gives none.
func (s *Sessions) Identity() string { return s.id }

// Replaced reports why the session folder on disk is not the one Open read,
// or nil when it is. A store whose folder was replaced cannot vouch for which
// conversations exist.
func (s *Sessions) Replaced() error {
	now, err := os.Stat(s.dir)
	if err != nil {
		return err
	}
	if s.opened == nil || !os.SameFile(now, s.opened) {
		return fmt.Errorf("%s is not the folder the harness opened", s.dir)
	}
	return nil
}

// List returns the sessions of one project, newest first, or every session
// when project is empty. Subagent runs stay out of the listing, and Children
// is the way to reach one, unless the session that launched it is gone.
func (s *Sessions) List(project string) []Summary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Summary, 0, len(s.index))
	for _, v := range s.index {
		if v.Parent != "" && !s.goneLocked(v.Parent) {
			continue
		}
		if project == "" || v.Project == project {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return newerFirst(out[i], out[j]) })
	return out
}

// ListScratch returns the conversations started without a project, each in a
// folder of its own, newest first.
func (s *Sessions) ListScratch() []Summary {
	return slices.DeleteFunc(s.List(""), func(v Summary) bool { return !v.Scratch })
}

// Claims lists every folder a session record names as its project, the
// folder it is moving to, or the scratch folder it left. ok is false while a
// session file could not be read, since that one may name any folder.
func (s *Sessions) Claims() (claims []string, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, v := range s.index {
		for _, p := range []string{v.Project, v.Pending, v.LeftIn} {
			if p != "" {
				claims = append(claims, p)
			}
		}
	}
	return claims, len(s.unread) == 0
}

// Unread names the session files that could not be read, after a Reread.
func (s *Sessions) Unread() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Sorted(maps.Keys(s.unread))
}

// RequireRead tries the unread session files again, and returns an error
// naming those that still cannot be read, since any of them may name the
// sessions or folders a caller is about to remove.
func (s *Sessions) RequireRead() error {
	s.Reread()
	if unread := s.Unread(); len(unread) > 0 {
		return fmt.Errorf("A session file cannot be read or does not name its own session (%s): fix it or remove it, then try again", strings.Join(unread, ", "))
	}
	return nil
}

// Reread tries again the session files Open could not read, and indexes the
// ones that read now.
func (s *Sessions) Reread() {
	s.mu.Lock()
	names := slices.Sorted(maps.Keys(s.unread))
	s.mu.Unlock()
	for _, name := range names {
		sess, size, err := readSession(filepath.Join(s.dir, name))
		if errors.Is(err, os.ErrNotExist) {
			s.mu.Lock()
			delete(s.unread, name)
			s.mu.Unlock()
			continue
		}
		if err != nil {
			continue
		}
		// A save or a delete since the read settled the file, and what was
		// read is no longer news.
		s.mu.Lock()
		if s.unread[name] {
			delete(s.unread, name)
			if _, known := s.index[sess.ID]; !known {
				s.index[sess.ID] = summarise(sess, size)
			}
		}
		s.mu.Unlock()
	}
}

// Gone reports whether the session id has no record: none is indexed and no
// unread file may hold it.
func (s *Sessions) Gone(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.goneLocked(id)
}

func (s *Sessions) goneLocked(id string) bool {
	_, known := s.index[id]
	return !known && !s.unread[id+".json"]
}

// newerFirst is the listing order, newest session first.
func newerFirst(a, b Summary) bool {
	if a.Updated.Equal(b.Updated) {
		return a.ID < b.ID
	}
	return a.Updated.After(b.Updated)
}

// Children returns the subagent runs one session launched, newest first. List
// leaves them out, so this is the only way to reach one.
func (s *Sessions) Children(parent string) []Summary {
	if parent == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Summary
	for _, v := range s.index {
		if v.Parent == parent {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Created.Equal(out[j].Created) {
			return out[i].ID < out[j].ID
		}
		return out[i].Created.After(out[j].Created)
	})
	return out
}

func (s *Sessions) Load(id string) (*Session, error) {
	if !namePattern.MatchString(id + ".json") {
		return nil, ErrNotFound
	}
	lock := s.lockFor(id)
	lock.Lock()
	defer lock.Unlock()
	sess, _, err := readSession(s.path(id))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("Read session %s: %w", id, err)
	}
	return sess, nil
}

// Save writes the file, flushes it to the disk and refreshes the index.
// Writes for one session are serialised; two sessions do not block each other.
func (s *Sessions) Save(sess *Session) error {
	return s.save(sess, true)
}

// SaveNoSync is Save without the flush to the disk.
func (s *Sessions) SaveNoSync(sess *Session) error {
	return s.save(sess, false)
}

func (s *Sessions) save(sess *Session, sync bool) error {
	if sess.ID == "" {
		return errors.New("Save session: the session has no id")
	}
	data, err := json.Marshal(sess)
	if err != nil {
		return fmt.Errorf("Save session %s: %w", sess.ID, err)
	}
	data = append(data, '\n')
	write := config.WriteAtomicNoSync
	if sync {
		write = config.WriteAtomic
	}
	lock := s.lockFor(sess.ID)
	lock.Lock()
	err = write(s.path(sess.ID), data, 0o600)
	lock.Unlock()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.index[sess.ID] = summarise(sess, int64(len(data)))
	// What was just written supersedes a read of it that failed earlier.
	delete(s.unread, sess.ID+".json")
	s.mu.Unlock()
	return nil
}

// filesDir is the side folder holding one session's saved tool output.
func (s *Sessions) filesDir(id string) string {
	return filepath.Join(s.dir, id+".files")
}

// SpillDir is where a session's cut-off tool output is saved whole. It is
// inside the session's own folder, so it goes when the session does.
func (s *Sessions) SpillDir(id string) string {
	return filepath.Join(s.filesDir(id), "spill")
}

// Delete removes the session file, then its side folder of saved tool output.
// A file that stays keeps the folder with it. A folder that stays is removed
// by the next Open, since no record names it then.
func (s *Sessions) Delete(id string) error {
	lock := s.lockFor(id)
	lock.Lock()
	err := os.Remove(s.path(id))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		lock.Unlock()
		return fmt.Errorf("Delete session %s: %w", id, err)
	}
	rmErr := os.RemoveAll(s.filesDir(id))
	lock.Unlock()
	if rmErr != nil {
		log.Printf("sessions/%s.files: %v: the folder is left behind", id, rmErr)
	}
	s.mu.Lock()
	delete(s.index, id)
	delete(s.locks, id)
	delete(s.unread, id+".json")
	s.mu.Unlock()
	if err != nil {
		return ErrNotFound
	}
	return nil
}

func (s *Sessions) Has(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.index[id]
	return ok
}

func (s *Sessions) path(id string) string { return filepath.Join(s.dir, id+".json") }

func (s *Sessions) lockFor(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.locks[id]; ok {
		return l
	}
	l := &sync.Mutex{}
	s.locks[id] = l
	return l
}

func summarise(sess *Session, size int64) Summary {
	fill := 0
	if _, u := LastMeasured(sess.Entries); u != nil {
		fill = u.Prompt + u.Completion
	}
	messages := 0
	for _, e := range sess.Entries {
		if e.Visible {
			messages++
		}
	}
	return Summary{
		ID:       sess.ID,
		Project:  sess.Project,
		Agent:    sess.Agent,
		Parent:   sess.Parent,
		Model:    sess.Model,
		Title:    sess.Title,
		Created:  sess.Created,
		Updated:  sess.Updated,
		Messages: messages,
		Bytes:    size,
		Fill:     fill,
		Scratch:  sess.Scratch,
		Pending:  sess.Pending,
		LeftIn:   sess.LeftIn,
		Kept:     sess.Keeps(),
	}
}

var idEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func NewID() string {
	b := make([]byte, 10)
	rand.Read(b)
	return "sess_" + idEncoding.EncodeToString(b)[:16]
}

// Title is the first 60 runes of the first user entry, newlines collapsed.
func Title(text string) string {
	t := strings.Join(strings.Fields(text), " ")
	r := []rune(t)
	if len(r) > 60 {
		return string(r[:60])
	}
	return t
}
