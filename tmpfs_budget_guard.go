package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering instances, files and waiters.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInstanceExists   = errors.New("instance already exists")
	ErrInstanceNotFound = errors.New("instance not found")
	ErrFileExists       = errors.New("file already exists")
	ErrFileNotFound     = errors.New("file not found")
	ErrOwnerMismatch    = errors.New("file owner mismatch")
	ErrWaiterBudget     = errors.New("waiter budget exhausted")
	ErrBadSnapshot      = errors.New("malformed tmpfs budget snapshot")
)

// TmpfsConfig carries the page size and both budget families. A non-positive
// bound means no bound; a non-positive page size means 4096 bytes.
type TmpfsConfig struct {
	PageSize          int
	MaxPages          int
	MaxInodes         int
	MaxUserPages      int
	MaxUserInodes     int
	HighWaterPermille int
	MaxWaiters        int
}

// InstanceInfo is the page and inode accounting of one tmpfs instance.
type InstanceInfo struct {
	ID          string
	PagesUsed   int
	PagesLimit  int
	InodesUsed  int
	InodesLimit int
	Waiters     int
	State       string
}

// FileInfo is one file and the two budgets it holds.
type FileInfo struct {
	ID       string
	Instance string
	Owner    string
	Pages    int
	Size     int
}

// Admission is the outcome of one write or create request.
type Admission struct {
	Allowed    bool
	Reason     string
	Pages      int
	Inodes     int
	PagesUsed  int
	InodesUsed int
}

// WaiterInfo is one pending allocation in the wait sequence of an instance.
type WaiterInfo struct {
	Claim    int
	Instance string
	File     string
	Owner    string
	Pages    int
	Inodes   int
	State    string
	Reason   string
}

// BudgetStats aggregates instances, files, budgets and waiters.
type BudgetStats struct {
	Instances  int
	Files      int
	PagesUsed  int
	InodesUsed int
	Waiters    int
	Admitted   int
	Rejected   int
}

// TmpfsBudgetGuard owns tmpfs instances, their page and inode budgets, the
// per-user quotas and the wait sequence.
type TmpfsBudgetGuard struct {
	cfg TmpfsConfig
}

// NewTmpfsBudgetGuard builds an empty guard with the given budgets.
func NewTmpfsBudgetGuard(cfg TmpfsConfig) *TmpfsBudgetGuard {
	return &TmpfsBudgetGuard{cfg: cfg}
}

// Config returns the budgets the guard was built with.
func (g *TmpfsBudgetGuard) Config() TmpfsConfig {
	return g.cfg
}

// CreateInstance registers one tmpfs instance.
func (g *TmpfsBudgetGuard) CreateInstance(id string) error {
	return errNotImplemented
}

// Instance returns the accounting of one tmpfs instance.
func (g *TmpfsBudgetGuard) Instance(id string) (InstanceInfo, bool) {
	return InstanceInfo{}, false
}

// Create admits a new file, charging its rounded page count and one inode.
func (g *TmpfsBudgetGuard) Create(instanceID, fileID, owner string, size int) (Admission, error) {
	return Admission{}, errNotImplemented
}

// Write extends an existing file, charging only the page delta. A missing file
// is created first.
func (g *TmpfsBudgetGuard) Write(instanceID, fileID, owner string, size int) (Admission, error) {
	return Admission{}, errNotImplemented
}

// Remove releases the page and inode budgets of one file and admits the head
// of the wait sequence while it fits.
func (g *TmpfsBudgetGuard) Remove(instanceID, fileID string) error {
	return errNotImplemented
}

// Wait records one pending allocation and returns its claim number.
func (g *TmpfsBudgetGuard) Wait(instanceID, fileID, owner string, size int) (int, error) {
	return 0, errNotImplemented
}

// Waiter returns one waiter by claim number.
func (g *TmpfsBudgetGuard) Waiter(claim int) (WaiterInfo, bool) {
	return WaiterInfo{}, false
}

// Stats reports instance, file, budget and waiter totals.
func (g *TmpfsBudgetGuard) Stats() BudgetStats {
	return BudgetStats{}
}

// Snapshot exports instances, files, waiters and budget counters.
func (g *TmpfsBudgetGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *TmpfsBudgetGuard) Restore(data []byte) error {
	return errNotImplemented
}
