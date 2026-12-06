package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"sort"
	"strings"
	"sync"
)

// Errors reported while staging files, setting attributes and linking target
// names.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrDirectoryExists   = errors.New("directory already registered")
	ErrDirectoryNotFound = errors.New("directory not found")
	ErrStagingNotFound   = errors.New("staging inode not found")
	ErrStagingBudget     = errors.New("staging inode budget exhausted")
	ErrStagingIncomplete = errors.New("staging inode incomplete")
	ErrStagingState      = errors.New("staging inode in wrong state")
	ErrFileTooLarge      = errors.New("file too large")
	ErrTargetExists      = errors.New("target name already exists")
	ErrBadSnapshot       = errors.New("malformed installer snapshot")
)

// Staging state names reported by StagingHandle.State.
const (
	StagingWritten = "written"
	StagingSynced  = "synced"
	StagingOwned   = "owned"
	StagingReady   = "ready"
	StagingAborted = "aborted"
)

// maxMode is the largest permission bit pattern accepted by SetMode.
const maxMode = 0o7777

// snapshotVersion identifies the snapshot wire format.
const snapshotVersion = 1

// InstallConfig carries the file size, staging and directory sync bounds.
type InstallConfig struct {
	MaxFileSize int
	MaxStaging  int
	SyncBatch   int
}

// StagingHandle describes one anonymous staging inode before it becomes
// visible under a target name.
type StagingHandle struct {
	ID        string
	Directory string
	Size      int
	State     string
	Owner     string
	Mode      uint32
}

// InstallResult describes a target name linked to a fully prepared inode.
type InstallResult struct {
	Name      string
	Directory string
	InodeID   string
	Size      int
	Owner     string
	Mode      uint32
	DirSynced bool
}

// AuditEntry records a staging inode retained because linking failed.
type AuditEntry struct {
	StagingID string
	Directory string
	Name      string
	Reason    string
	Size      int
	Retained  bool
}

// DirectoryEntry is one visible target name in a registered directory.
type DirectoryEntry struct {
	Name      string
	Directory string
	InodeID   string
	Size      int
	Owner     string
	Mode      uint32
	Content   []byte
}

// InstallerStats aggregates directories, staging inodes and audit entries.
type InstallerStats struct {
	Directories int
	Staged      int
	Installed   int
	Aborted     int
	Audits      int
}

// stagingInode is the internal form of one anonymous staging inode.
type stagingInode struct {
	id      string
	dir     string
	content []byte
	state   string
	owner   string
	mode    uint32
}

// AtomicFileInstaller owns registered directories, anonymous staging inodes
// and the visible directory entries.
type AtomicFileInstaller struct {
	mu        sync.Mutex
	cfg       InstallConfig
	dirs      map[string]map[string]DirectoryEntry
	stagings  map[string]*stagingInode
	nextID    int
	installed int
	aborted   int
	audits    []AuditEntry
}

// NewAtomicFileInstaller builds an empty installer with the given bounds.
func NewAtomicFileInstaller(cfg InstallConfig) *AtomicFileInstaller {
	return &AtomicFileInstaller{
		cfg:      cfg,
		dirs:     make(map[string]map[string]DirectoryEntry),
		stagings: make(map[string]*stagingInode),
	}
}

// Config returns the bounds the installer was built with.
func (i *AtomicFileInstaller) Config() InstallConfig {
	return i.cfg
}

// AddDirectory registers one absolute target directory.
func (i *AtomicFileInstaller) AddDirectory(dir string) error {
	if dir == "" || !path.IsAbs(dir) || path.Clean(dir) != dir {
		return ErrInvalidRequest
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, ok := i.dirs[dir]; ok {
		return ErrDirectoryExists
	}
	i.dirs[dir] = make(map[string]DirectoryEntry)
	return nil
}

// Stage creates an anonymous staging inode with the given content.
func (i *AtomicFileInstaller) Stage(dir string, content []byte) (StagingHandle, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, ok := i.dirs[dir]; !ok {
		return StagingHandle{}, ErrDirectoryNotFound
	}
	if len(content) > i.cfg.MaxFileSize {
		return StagingHandle{}, ErrFileTooLarge
	}
	if len(i.stagings) >= i.cfg.MaxStaging {
		return StagingHandle{}, ErrStagingBudget
	}
	i.nextID++
	inode := &stagingInode{
		id:      fmt.Sprintf("staging-%d", i.nextID),
		dir:     dir,
		content: append([]byte(nil), content...),
		state:   StagingWritten,
	}
	i.stagings[inode.id] = inode
	return inode.handle(), nil
}

// Staging returns one staging inode by identifier.
func (i *AtomicFileInstaller) Staging(id string) (StagingHandle, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	inode, ok := i.stagings[id]
	if !ok {
		return StagingHandle{}, false
	}
	return inode.handle(), true
}

// SyncStaging marks the staged content as written through to storage.
func (i *AtomicFileInstaller) SyncStaging(id string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	inode, ok := i.stagings[id]
	if !ok {
		return ErrStagingNotFound
	}
	if inode.state != StagingWritten {
		return ErrStagingState
	}
	inode.state = StagingSynced
	return nil
}

// SetOwner sets the owner of a synced staging inode.
func (i *AtomicFileInstaller) SetOwner(id, owner string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	inode, ok := i.stagings[id]
	if !ok {
		return ErrStagingNotFound
	}
	if inode.state == StagingWritten {
		return ErrStagingIncomplete
	}
	if inode.state != StagingSynced {
		return ErrStagingState
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		i.releaseLocked(id)
		return ErrInvalidRequest
	}
	inode.owner = owner
	inode.state = StagingOwned
	return nil
}

// SetMode sets the mode of an owned staging inode.
func (i *AtomicFileInstaller) SetMode(id string, mode uint32) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	inode, ok := i.stagings[id]
	if !ok {
		return ErrStagingNotFound
	}
	if inode.state == StagingWritten || inode.state == StagingSynced {
		return ErrStagingIncomplete
	}
	if inode.state != StagingOwned {
		return ErrStagingState
	}
	if mode > maxMode {
		i.releaseLocked(id)
		return ErrInvalidRequest
	}
	inode.mode = mode
	inode.state = StagingReady
	return nil
}

// Link publishes a ready staging inode under a target name without
// overwriting an existing name, then syncs the directory.
func (i *AtomicFileInstaller) Link(id, name string) (InstallResult, error) {
	if !validTargetName(name) {
		return InstallResult{}, ErrInvalidRequest
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	inode, ok := i.stagings[id]
	if !ok {
		return InstallResult{}, ErrStagingNotFound
	}
	if inode.state != StagingReady {
		return InstallResult{}, ErrStagingIncomplete
	}
	entries := i.dirs[inode.dir]
	if _, exists := entries[name]; exists {
		// No-overwrite semantics: keep the staging inode and record one
		// audit entry so the retention policy has a single interpretation.
		i.audits = append(i.audits, AuditEntry{
			StagingID: inode.id,
			Directory: inode.dir,
			Name:      name,
			Reason:    ErrTargetExists.Error(),
			Size:      len(inode.content),
			Retained:  true,
		})
		return InstallResult{}, ErrTargetExists
	}
	// Publish the entry fully formed and sync the directory in the same
	// critical section: the name is either completely visible or absent.
	entry := DirectoryEntry{
		Name:      name,
		Directory: inode.dir,
		InodeID:   inode.id,
		Size:      len(inode.content),
		Owner:     inode.owner,
		Mode:      inode.mode,
		Content:   append([]byte(nil), inode.content...),
	}
	entries[name] = entry
	delete(i.stagings, id)
	i.installed++
	return InstallResult{
		Name:      name,
		Directory: inode.dir,
		InodeID:   inode.id,
		Size:      entry.Size,
		Owner:     entry.Owner,
		Mode:      entry.Mode,
		DirSynced: true,
	}, nil
}

// Abort releases a staging inode that was never linked.
func (i *AtomicFileInstaller) Abort(id string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, ok := i.stagings[id]; !ok {
		return ErrStagingNotFound
	}
	i.releaseLocked(id)
	return nil
}

// releaseLocked drops one staging inode and counts it as aborted.
func (i *AtomicFileInstaller) releaseLocked(id string) {
	delete(i.stagings, id)
	i.aborted++
}

// Lookup returns one visible directory entry.
func (i *AtomicFileInstaller) Lookup(dir, name string) (DirectoryEntry, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	entries, ok := i.dirs[dir]
	if !ok {
		return DirectoryEntry{}, false
	}
	entry, ok := entries[name]
	if !ok {
		return DirectoryEntry{}, false
	}
	entry.Content = append([]byte(nil), entry.Content...)
	return entry, true
}

// AuditLog returns the staging inodes retained for audit.
func (i *AtomicFileInstaller) AuditLog() []AuditEntry {
	i.mu.Lock()
	defer i.mu.Unlock()
	return append([]AuditEntry(nil), i.audits...)
}

// Stats reports directory, staging and install totals.
func (i *AtomicFileInstaller) Stats() InstallerStats {
	i.mu.Lock()
	defer i.mu.Unlock()
	return InstallerStats{
		Directories: len(i.dirs),
		Staged:      len(i.stagings),
		Installed:   i.installed,
		Aborted:     i.aborted,
		Audits:      len(i.audits),
	}
}

func (s *stagingInode) handle() StagingHandle {
	return StagingHandle{
		ID:        s.id,
		Directory: s.dir,
		Size:      len(s.content),
		State:     s.state,
		Owner:     s.owner,
		Mode:      s.mode,
	}
}

// validTargetName reports whether name is a single path component.
func validTargetName(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	return !strings.ContainsRune(name, '/')
}

// snapshotDir is one registered directory with its visible entries.
type snapshotDir struct {
	Path    string           `json:"path"`
	Entries []DirectoryEntry `json:"entries"`
}

// snapshotStaging is one live staging inode.
type snapshotStaging struct {
	ID      string `json:"id"`
	Dir     string `json:"dir"`
	State   string `json:"state"`
	Owner   string `json:"owner"`
	Mode    uint32 `json:"mode"`
	Content []byte `json:"content"`
}

// snapshot is the serialized installer state.
type snapshot struct {
	Version     int               `json:"version"`
	Config      InstallConfig     `json:"config"`
	Directories []snapshotDir     `json:"directories"`
	Stagings    []snapshotStaging `json:"stagings"`
	NextID      int               `json:"next_id"`
	Installed   int               `json:"installed"`
	Aborted     int               `json:"aborted"`
	Audits      []AuditEntry      `json:"audits"`
}

// Snapshot exports directories, staging inodes, entries and audit records.
func (i *AtomicFileInstaller) Snapshot() ([]byte, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	snap := snapshot{
		Version:   snapshotVersion,
		Config:    i.cfg,
		NextID:    i.nextID,
		Installed: i.installed,
		Aborted:   i.aborted,
		Audits:    append([]AuditEntry(nil), i.audits...),
	}
	dirs := make([]string, 0, len(i.dirs))
	for dir := range i.dirs {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	for _, dir := range dirs {
		entries := i.dirs[dir]
		names := make([]string, 0, len(entries))
		for name := range entries {
			names = append(names, name)
		}
		sort.Strings(names)
		sd := snapshotDir{Path: dir}
		for _, name := range names {
			entry := entries[name]
			entry.Content = append([]byte(nil), entry.Content...)
			sd.Entries = append(sd.Entries, entry)
		}
		snap.Directories = append(snap.Directories, sd)
	}
	ids := make([]string, 0, len(i.stagings))
	for id := range i.stagings {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		inode := i.stagings[id]
		snap.Stagings = append(snap.Stagings, snapshotStaging{
			ID:      inode.id,
			Dir:     inode.dir,
			State:   inode.state,
			Owner:   inode.owner,
			Mode:    inode.mode,
			Content: append([]byte(nil), inode.content...),
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole installer state from a snapshot.
func (i *AtomicFileInstaller) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	dirs := make(map[string]map[string]DirectoryEntry, len(snap.Directories))
	for _, sd := range snap.Directories {
		if sd.Path == "" || !path.IsAbs(sd.Path) || path.Clean(sd.Path) != sd.Path {
			return ErrBadSnapshot
		}
		if _, dup := dirs[sd.Path]; dup {
			return ErrBadSnapshot
		}
		entries := make(map[string]DirectoryEntry, len(sd.Entries))
		for _, entry := range sd.Entries {
			if !validTargetName(entry.Name) || entry.Directory != sd.Path {
				return ErrBadSnapshot
			}
			if _, dup := entries[entry.Name]; dup {
				return ErrBadSnapshot
			}
			entry.Content = append([]byte(nil), entry.Content...)
			entries[entry.Name] = entry
		}
		dirs[sd.Path] = entries
	}
	stagings := make(map[string]*stagingInode, len(snap.Stagings))
	for _, ss := range snap.Stagings {
		if ss.ID == "" || !validStagingState(ss.State) {
			return ErrBadSnapshot
		}
		if _, ok := dirs[ss.Dir]; !ok {
			return ErrBadSnapshot
		}
		if _, dup := stagings[ss.ID]; dup {
			return ErrBadSnapshot
		}
		stagings[ss.ID] = &stagingInode{
			id:      ss.ID,
			dir:     ss.Dir,
			content: append([]byte(nil), ss.Content...),
			state:   ss.State,
			owner:   ss.Owner,
			mode:    ss.Mode,
		}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.cfg = snap.Config
	i.dirs = dirs
	i.stagings = stagings
	i.nextID = snap.NextID
	i.installed = snap.Installed
	i.aborted = snap.Aborted
	i.audits = append([]AuditEntry(nil), snap.Audits...)
	return nil
}

// validStagingState reports whether state is a live staging state.
func validStagingState(state string) bool {
	switch state {
	case StagingWritten, StagingSynced, StagingOwned, StagingReady:
		return true
	}
	return false
}
