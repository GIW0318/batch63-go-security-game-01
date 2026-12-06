package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening pipes, changing page limits and moving pages.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrPipeExists        = errors.New("pipe already exists")
	ErrPipeNotFound      = errors.New("pipe not found")
	ErrPipeLimit         = errors.New("pipe limit reached")
	ErrQuotaExceeded     = errors.New("user page quota exceeded")
	ErrHardLimitExceeded = errors.New("hard page limit exceeded")
	ErrNotOwner          = errors.New("caller is not the pipe owner")
	ErrDataAboveTarget   = errors.New("buffered pages exceed the target limit")
	ErrPipeFull          = errors.New("pipe page limit reached")
	ErrPipeClosed        = errors.New("pipe is closed")
	ErrEndClosed         = errors.New("pipe end is closed")
	ErrBadSnapshot       = errors.New("malformed pipe budget snapshot")
)

// PipeEnd identifies one end of a pipe.
type PipeEnd int

// Pipe ends understood by CloseEnd.
const (
	PipeReadEnd PipeEnd = iota
	PipeWriteEnd
)

// PipeBudgetConfig carries the default, hard and per-user page bounds.
type PipeBudgetConfig struct {
	DefaultPages int
	HardPages    int
	PerUserQuota int
	MaxPipes     int
}

// PipeInfo describes one pipe and its current page accounting.
type PipeInfo struct {
	PipeID       string
	OwnerID      string
	PageLimit    int
	Buffered     int
	ReaderClosed bool
	WriterClosed bool
}

// PageRequest asks to move one pipe to a target page limit.
type PageRequest struct {
	PipeID      string
	UserID      string
	TargetPages int
	Privileged  bool
}

// PipeQuota reports one user's page accounting.
type PipeQuota struct {
	UserID     string
	UsedPages  int
	LimitPages int
	Overage    int
}

// PipeBudgetStats reports the current authorizer occupancy.
type PipeBudgetStats struct {
	Pipes    int
	Used     int
	Rejected int
	Released int
}

// PipePageBudgetAuthorizer owns pipe page limits, the hard limit and the
// per-user page quota.
type PipePageBudgetAuthorizer struct {
	cfg PipeBudgetConfig
	mu  sync.Mutex
}

// NewPipePageBudgetAuthorizer builds an empty authorizer with the given bounds.
func NewPipePageBudgetAuthorizer(cfg PipeBudgetConfig) *PipePageBudgetAuthorizer {
	return &PipePageBudgetAuthorizer{cfg: cfg}
}

// Config returns the bounds the authorizer was built with.
func (a *PipePageBudgetAuthorizer) Config() PipeBudgetConfig {
	return a.cfg
}

// Open creates one pipe at the default page limit and charges its owner.
func (a *PipePageBudgetAuthorizer) Open(pipeID, ownerID string) (PipeInfo, error) {
	return PipeInfo{}, errNotImplemented
}

// RequestPages adjudicates one expansion or shrink request.
func (a *PipePageBudgetAuthorizer) RequestPages(req PageRequest) (PipeInfo, error) {
	return PipeInfo{}, errNotImplemented
}

// Write accepts pages into the pipe buffer up to the current page limit.
func (a *PipePageBudgetAuthorizer) Write(pipeID string, pages int) (int, error) {
	return 0, errNotImplemented
}

// Read removes pages from the pipe buffer.
func (a *PipePageBudgetAuthorizer) Read(pipeID string, pages int) (int, error) {
	return 0, errNotImplemented
}

// CloseEnd closes one pipe end and releases the pipe when both ends are closed.
func (a *PipePageBudgetAuthorizer) CloseEnd(pipeID string, end PipeEnd) error {
	return errNotImplemented
}

// Lookup returns one live pipe.
func (a *PipePageBudgetAuthorizer) Lookup(pipeID string) (PipeInfo, bool) {
	return PipeInfo{}, false
}

// Quota returns one user's used pages, quota and privileged overage.
func (a *PipePageBudgetAuthorizer) Quota(userID string) (PipeQuota, bool) {
	return PipeQuota{}, false
}

// Stats reports live pipes, used pages, rejections and releases.
func (a *PipePageBudgetAuthorizer) Stats() PipeBudgetStats {
	return PipeBudgetStats{}
}

// Snapshot exports pipes, page limits, buffers, end states and quotas.
func (a *PipePageBudgetAuthorizer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole authorizer state from a snapshot.
func (a *PipePageBudgetAuthorizer) Restore(data []byte) error {
	return errNotImplemented
}
