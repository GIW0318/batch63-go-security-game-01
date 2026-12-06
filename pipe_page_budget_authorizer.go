package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
)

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

type pipeState struct {
	pipeID       string
	ownerID      string
	pageLimit    int
	buffered     int
	readerClosed bool
	writerClosed bool
}

type quotaState struct {
	usedPages int
	overage   int
}

// PipePageBudgetAuthorizer owns pipe page limits, the hard limit and the
// per-user page quota.
type PipePageBudgetAuthorizer struct {
	cfg      PipeBudgetConfig
	mu       sync.Mutex
	pipes    map[string]*pipeState
	quotas   map[string]*quotaState
	rejected int
	released int
}

// NewPipePageBudgetAuthorizer builds an empty authorizer with the given bounds.
func NewPipePageBudgetAuthorizer(cfg PipeBudgetConfig) *PipePageBudgetAuthorizer {
	return &PipePageBudgetAuthorizer{
		cfg:    cfg,
		pipes:  make(map[string]*pipeState),
		quotas: make(map[string]*quotaState),
	}
}

// Config returns the bounds the authorizer was built with.
func (a *PipePageBudgetAuthorizer) Config() PipeBudgetConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// Open creates one pipe at the default page limit and charges its owner.
func (a *PipePageBudgetAuthorizer) Open(pipeID, ownerID string) (PipeInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if strings.TrimSpace(pipeID) == "" || strings.TrimSpace(ownerID) == "" {
		a.rejected++
		return PipeInfo{}, ErrInvalidRequest
	}
	if _, ok := a.pipes[pipeID]; ok {
		a.rejected++
		return PipeInfo{}, ErrPipeExists
	}
	if len(a.pipes) >= a.cfg.MaxPipes {
		a.rejected++
		return PipeInfo{}, ErrPipeLimit
	}

	q := a.quotas[ownerID]
	used := 0
	if q != nil {
		used = q.usedPages
	}
	if a.cfg.DefaultPages > a.cfg.PerUserQuota-used {
		a.rejected++
		return PipeInfo{}, ErrQuotaExceeded
	}

	if q == nil {
		q = &quotaState{}
		a.quotas[ownerID] = q
	}
	p := &pipeState{
		pipeID:    pipeID,
		ownerID:   ownerID,
		pageLimit: a.cfg.DefaultPages,
	}
	a.pipes[pipeID] = p
	q.usedPages += p.pageLimit
	q.overage = a.overage(q.usedPages)
	return infoFor(p), nil
}

// RequestPages adjudicates one expansion or shrink request.
func (a *PipePageBudgetAuthorizer) RequestPages(req PageRequest) (PipeInfo, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if req.TargetPages <= 0 || req.TargetPages > a.cfg.HardPages {
		a.rejected++
		if req.TargetPages > a.cfg.HardPages {
			return PipeInfo{}, ErrHardLimitExceeded
		}
		return PipeInfo{}, ErrInvalidRequest
	}

	p, ok := a.pipes[req.PipeID]
	if !ok {
		a.rejected++
		return PipeInfo{}, ErrPipeNotFound
	}
	if !req.Privileged && req.UserID != p.ownerID {
		a.rejected++
		return PipeInfo{}, ErrNotOwner
	}

	q := a.quotas[p.ownerID]
	if q == nil {
		q = &quotaState{}
		a.quotas[p.ownerID] = q
	}

	if req.TargetPages < p.pageLimit {
		if p.buffered > req.TargetPages {
			a.rejected++
			return PipeInfo{}, ErrDataAboveTarget
		}
		delta := p.pageLimit - req.TargetPages
		p.pageLimit = req.TargetPages
		q.usedPages -= delta
		if q.usedPages < 0 {
			q.usedPages = 0
		}
		q.overage = a.overage(q.usedPages)
		return infoFor(p), nil
	}
	if req.TargetPages == p.pageLimit {
		return infoFor(p), nil
	}

	delta := req.TargetPages - p.pageLimit
	if !req.Privileged && delta > a.cfg.PerUserQuota-q.usedPages {
		a.rejected++
		return PipeInfo{}, ErrQuotaExceeded
	}

	p.pageLimit = req.TargetPages
	q.usedPages += delta
	q.overage = a.overage(q.usedPages)
	return infoFor(p), nil
}

// Write accepts pages into the pipe buffer up to the current page limit.
func (a *PipePageBudgetAuthorizer) Write(pipeID string, pages int) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if pages <= 0 {
		a.rejected++
		return 0, ErrInvalidRequest
	}
	p, ok := a.pipes[pipeID]
	if !ok {
		a.rejected++
		return 0, ErrPipeNotFound
	}
	if p.writerClosed {
		a.rejected++
		return 0, ErrEndClosed
	}
	if p.readerClosed {
		a.rejected++
		return 0, ErrPipeClosed
	}

	space := p.pageLimit - p.buffered
	if pages > space {
		p.buffered += space
		a.rejected++
		return space, ErrPipeFull
	}
	p.buffered += pages
	return pages, nil
}

// Read removes pages from the pipe buffer.
func (a *PipePageBudgetAuthorizer) Read(pipeID string, pages int) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if pages <= 0 {
		a.rejected++
		return 0, ErrInvalidRequest
	}
	p, ok := a.pipes[pipeID]
	if !ok {
		a.rejected++
		return 0, ErrPipeNotFound
	}
	if p.readerClosed {
		a.rejected++
		return 0, ErrEndClosed
	}

	n := pages
	if n > p.buffered {
		n = p.buffered
	}
	p.buffered -= n
	return n, nil
}

// CloseEnd closes one pipe end and releases the pipe when both ends are closed.
func (a *PipePageBudgetAuthorizer) CloseEnd(pipeID string, end PipeEnd) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	p, ok := a.pipes[pipeID]
	if !ok {
		a.rejected++
		return ErrPipeNotFound
	}

	switch end {
	case PipeReadEnd:
		if p.readerClosed {
			return nil
		}
		p.readerClosed = true
	case PipeWriteEnd:
		if p.writerClosed {
			return nil
		}
		p.writerClosed = true
	default:
		a.rejected++
		return ErrInvalidRequest
	}

	if p.readerClosed && p.writerClosed {
		q := a.quotas[p.ownerID]
		if q != nil {
			q.usedPages -= p.pageLimit
			if q.usedPages < 0 {
				q.usedPages = 0
			}
			q.overage = a.overage(q.usedPages)
		}
		delete(a.pipes, pipeID)
		a.released++
	}
	return nil
}

// Lookup returns one live pipe.
func (a *PipePageBudgetAuthorizer) Lookup(pipeID string) (PipeInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	p, ok := a.pipes[pipeID]
	if !ok {
		return PipeInfo{}, false
	}
	return infoFor(p), true
}

// Quota returns one user's used pages, quota and privileged overage.
func (a *PipePageBudgetAuthorizer) Quota(userID string) (PipeQuota, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()

	q, ok := a.quotas[userID]
	if !ok {
		return PipeQuota{}, false
	}
	return PipeQuota{
		UserID:     userID,
		UsedPages:  q.usedPages,
		LimitPages: a.cfg.PerUserQuota,
		Overage:    q.overage,
	}, true
}

// Stats reports live pipes, used pages, rejections and releases.
func (a *PipePageBudgetAuthorizer) Stats() PipeBudgetStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	used := 0
	for _, p := range a.pipes {
		used += p.pageLimit
	}
	return PipeBudgetStats{
		Pipes:    len(a.pipes),
		Used:     used,
		Rejected: a.rejected,
		Released: a.released,
	}
}

const (
	pipeBudgetSnapshotFormat  = "gsb.pipe-page-budget"
	pipeBudgetSnapshotVersion = 1
)

type pipeSnapshot struct {
	PipeID       string `json:"pipe_id"`
	OwnerID      string `json:"owner_id"`
	PageLimit    int    `json:"page_limit"`
	Buffered     int    `json:"buffered"`
	ReaderClosed bool   `json:"reader_closed"`
	WriterClosed bool   `json:"writer_closed"`
}

type quotaSnapshot struct {
	UserID    string `json:"user_id"`
	UsedPages int    `json:"used_pages"`
	Overage   int    `json:"overage"`
}

type budgetSnapshot struct {
	Format   string           `json:"format"`
	Version  int              `json:"version"`
	Config   PipeBudgetConfig `json:"config"`
	Pipes    []pipeSnapshot   `json:"pipes"`
	Quotas   []quotaSnapshot  `json:"quotas"`
	Rejected int              `json:"rejected"`
	Released int              `json:"released"`
}

// Snapshot exports pipes, page limits, buffers, end states and quotas.
func (a *PipePageBudgetAuthorizer) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	pipeIDs := make([]string, 0, len(a.pipes))
	for id := range a.pipes {
		pipeIDs = append(pipeIDs, id)
	}
	sort.Strings(pipeIDs)

	snap := budgetSnapshot{
		Format:   pipeBudgetSnapshotFormat,
		Version:  pipeBudgetSnapshotVersion,
		Config:   a.cfg,
		Pipes:    make([]pipeSnapshot, 0, len(a.pipes)),
		Rejected: a.rejected,
		Released: a.released,
	}
	for _, id := range pipeIDs {
		p := a.pipes[id]
		snap.Pipes = append(snap.Pipes, pipeSnapshot{
			PipeID:       p.pipeID,
			OwnerID:      p.ownerID,
			PageLimit:    p.pageLimit,
			Buffered:     p.buffered,
			ReaderClosed: p.readerClosed,
			WriterClosed: p.writerClosed,
		})
	}

	userIDs := make([]string, 0, len(a.quotas))
	for id := range a.quotas {
		userIDs = append(userIDs, id)
	}
	sort.Strings(userIDs)
	snap.Quotas = make([]quotaSnapshot, 0, len(a.quotas))
	for _, id := range userIDs {
		q := a.quotas[id]
		snap.Quotas = append(snap.Quotas, quotaSnapshot{
			UserID:    id,
			UsedPages: q.usedPages,
			Overage:   q.overage,
		})
	}

	return json.Marshal(snap)
}

// Restore replaces the whole authorizer state from a snapshot.
func (a *PipePageBudgetAuthorizer) Restore(data []byte) error {
	snap, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	pipes, quotas, err := validateSnapshot(snap)
	if err != nil {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = snap.Config
	a.pipes = pipes
	a.quotas = quotas
	a.rejected = snap.Rejected
	a.released = snap.Released
	return nil
}

func (a *PipePageBudgetAuthorizer) overage(used int) int {
	if used <= a.cfg.PerUserQuota {
		return 0
	}
	return used - a.cfg.PerUserQuota
}

func infoFor(p *pipeState) PipeInfo {
	return PipeInfo{
		PipeID:       p.pipeID,
		OwnerID:      p.ownerID,
		PageLimit:    p.pageLimit,
		Buffered:     p.buffered,
		ReaderClosed: p.readerClosed,
		WriterClosed: p.writerClosed,
	}
}

func decodeSnapshot(data []byte) (*budgetSnapshot, error) {
	if len(data) == 0 {
		return nil, ErrBadSnapshot
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var snap budgetSnapshot
	if err := dec.Decode(&snap); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, ErrBadSnapshot
	}
	if snap.Format != pipeBudgetSnapshotFormat || snap.Version != pipeBudgetSnapshotVersion {
		return nil, ErrBadSnapshot
	}
	return &snap, nil
}

func validateSnapshot(snap *budgetSnapshot) (map[string]*pipeState, map[string]*quotaState, error) {
	if snap.Config.DefaultPages < 0 ||
		snap.Config.HardPages < 0 ||
		snap.Config.PerUserQuota < 0 ||
		snap.Config.MaxPipes < 0 ||
		snap.Rejected < 0 ||
		snap.Released < 0 {
		return nil, nil, ErrBadSnapshot
	}
	if len(snap.Pipes) > snap.Config.MaxPipes {
		return nil, nil, ErrBadSnapshot
	}

	pipes := make(map[string]*pipeState, len(snap.Pipes))
	usedByOwner := make(map[string]int, len(snap.Quotas))
	for _, saved := range snap.Pipes {
		if strings.TrimSpace(saved.PipeID) == "" || strings.TrimSpace(saved.OwnerID) == "" {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := pipes[saved.PipeID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		if saved.PageLimit < 0 || saved.PageLimit > snap.Config.HardPages ||
			saved.Buffered < 0 || saved.Buffered > saved.PageLimit ||
			(saved.ReaderClosed && saved.WriterClosed) {
			return nil, nil, ErrBadSnapshot
		}
		pipes[saved.PipeID] = &pipeState{
			pipeID:       saved.PipeID,
			ownerID:      saved.OwnerID,
			pageLimit:    saved.PageLimit,
			buffered:     saved.Buffered,
			readerClosed: saved.ReaderClosed,
			writerClosed: saved.WriterClosed,
		}
		usedByOwner[saved.OwnerID] += saved.PageLimit
	}

	quotas := make(map[string]*quotaState, len(snap.Quotas))
	for _, saved := range snap.Quotas {
		if strings.TrimSpace(saved.UserID) == "" || saved.UsedPages < 0 || saved.Overage < 0 {
			return nil, nil, ErrBadSnapshot
		}
		if _, exists := quotas[saved.UserID]; exists {
			return nil, nil, ErrBadSnapshot
		}
		expectedOverage := 0
		if saved.UsedPages > snap.Config.PerUserQuota {
			expectedOverage = saved.UsedPages - snap.Config.PerUserQuota
		}
		if saved.Overage != expectedOverage || saved.UsedPages != usedByOwner[saved.UserID] {
			return nil, nil, ErrBadSnapshot
		}
		quotas[saved.UserID] = &quotaState{
			usedPages: saved.UsedPages,
			overage:   saved.Overage,
		}
	}
	for ownerID, used := range usedByOwner {
		q, ok := quotas[ownerID]
		if !ok || q.usedPages != used {
			return nil, nil, ErrBadSnapshot
		}
	}

	return pipes, quotas, nil
}
