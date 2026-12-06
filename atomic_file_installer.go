package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// AtomicFileInstaller owns registered directories, anonymous staging inodes
// and the visible directory entries.
type AtomicFileInstaller struct {
	cfg InstallConfig
}

// NewAtomicFileInstaller builds an empty installer with the given bounds.
func NewAtomicFileInstaller(cfg InstallConfig) *AtomicFileInstaller {
	return &AtomicFileInstaller{cfg: cfg}
}

// Config returns the bounds the installer was built with.
func (i *AtomicFileInstaller) Config() InstallConfig {
	return i.cfg
}

// AddDirectory registers one absolute target directory.
func (i *AtomicFileInstaller) AddDirectory(dir string) error {
	return errNotImplemented
}

// Stage creates an anonymous staging inode with the given content.
func (i *AtomicFileInstaller) Stage(dir string, content []byte) (StagingHandle, error) {
	return StagingHandle{}, errNotImplemented
}

// Staging returns one staging inode by identifier.
func (i *AtomicFileInstaller) Staging(id string) (StagingHandle, bool) {
	return StagingHandle{}, false
}

// SyncStaging marks the staged content as written through to storage.
func (i *AtomicFileInstaller) SyncStaging(id string) error {
	return errNotImplemented
}

// SetOwner sets the owner of a synced staging inode.
func (i *AtomicFileInstaller) SetOwner(id, owner string) error {
	return errNotImplemented
}

// SetMode sets the mode of an owned staging inode.
func (i *AtomicFileInstaller) SetMode(id string, mode uint32) error {
	return errNotImplemented
}

// Link publishes a ready staging inode under a target name without
// overwriting an existing name, then syncs the directory.
func (i *AtomicFileInstaller) Link(id, name string) (InstallResult, error) {
	return InstallResult{}, errNotImplemented
}

// Abort releases a staging inode that was never linked.
func (i *AtomicFileInstaller) Abort(id string) error {
	return errNotImplemented
}

// Lookup returns one visible directory entry.
func (i *AtomicFileInstaller) Lookup(dir, name string) (DirectoryEntry, bool) {
	return DirectoryEntry{}, false
}

// AuditLog returns the staging inodes retained for audit.
func (i *AtomicFileInstaller) AuditLog() []AuditEntry {
	return nil
}

// Stats reports directory, staging and install totals.
func (i *AtomicFileInstaller) Stats() InstallerStats {
	return InstallerStats{}
}

// Snapshot exports directories, staging inodes, entries and audit records.
func (i *AtomicFileInstaller) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole installer state from a snapshot.
func (i *AtomicFileInstaller) Restore(data []byte) error {
	return errNotImplemented
}
