package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const (
	budgetGuardDefaultPageSize = 4096
	budgetGuardSnapshotVersion = 1

	budgetGuardStateSufficient = "sufficient"
	budgetGuardStateReclaiming = "reclaiming"

	budgetGuardWaiterWaiting  = "waiting"
	budgetGuardWaiterAdmitted = "admitted"

	budgetGuardReasonInode      = "inode"
	budgetGuardReasonPages      = "pages"
	budgetGuardReasonUserPages  = "user-pages"
	budgetGuardReasonUserInodes = "user-inodes"
	budgetGuardReasonReclaim    = "reclaim"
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

type budgetGuardUserUsage struct {
	Pages  int
	Inodes int
}

type budgetGuardFile struct {
	ID       string
	Instance string
	Owner    string
	Pages    int
	Size     int
}

type budgetGuardWaiter struct {
	Info WaiterInfo
	Size int
}

type budgetGuardInstance struct {
	ID         string
	PagesUsed  int
	InodesUsed int
	Files      map[string]*budgetGuardFile
	Users      map[string]budgetGuardUserUsage
	Queue      []int
}

type budgetGuardSnapshotUser struct {
	Owner  string `json:"owner"`
	Pages  int    `json:"pages"`
	Inodes int    `json:"inodes"`
}

type budgetGuardSnapshotInstance struct {
	ID         string                    `json:"id"`
	PagesUsed  int                       `json:"pages_used"`
	InodesUsed int                       `json:"inodes_used"`
	State      string                    `json:"state"`
	Files      []FileInfo                `json:"files"`
	Users      []budgetGuardSnapshotUser `json:"users"`
	Queue      []int                     `json:"queue"`
}

type budgetGuardSnapshotWaiter struct {
	Info WaiterInfo `json:"info"`
	Size int        `json:"size"`
}

type budgetGuardSnapshotDocument struct {
	Version   int                           `json:"version"`
	Config    TmpfsConfig                   `json:"config"`
	NextClaim int                           `json:"next_claim"`
	Admitted  int                           `json:"admitted"`
	Rejected  int                           `json:"rejected"`
	Instances []budgetGuardSnapshotInstance `json:"instances"`
	Waiters   []budgetGuardSnapshotWaiter   `json:"waiters"`
}

// TmpfsBudgetGuard owns tmpfs instances, their page and inode budgets, the
// per-user quotas and the wait sequence.
type TmpfsBudgetGuard struct {
	mu        sync.Mutex
	cfg       TmpfsConfig
	instances map[string]*budgetGuardInstance
	waiters   map[int]*budgetGuardWaiter
	nextClaim int
	admitted  int
	rejected  int
}

// NewTmpfsBudgetGuard builds an empty guard with the given budgets.
func NewTmpfsBudgetGuard(cfg TmpfsConfig) *TmpfsBudgetGuard {
	if cfg.PageSize <= 0 {
		cfg.PageSize = budgetGuardDefaultPageSize
	}
	return &TmpfsBudgetGuard{
		cfg:       cfg,
		instances: make(map[string]*budgetGuardInstance),
		waiters:   make(map[int]*budgetGuardWaiter),
		nextClaim: 1,
	}
}

// Config returns the budgets the guard was built with.
func (g *TmpfsBudgetGuard) Config() TmpfsConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// CreateInstance registers one tmpfs instance.
func (g *TmpfsBudgetGuard) CreateInstance(id string) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, ok := g.instances[id]; ok {
		return ErrInstanceExists
	}
	g.instances[id] = &budgetGuardInstance{
		ID:    id,
		Files: make(map[string]*budgetGuardFile),
		Users: make(map[string]budgetGuardUserUsage),
	}
	return nil
}

// Instance returns the accounting of one tmpfs instance.
func (g *TmpfsBudgetGuard) Instance(id string) (InstanceInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	inst, ok := g.instances[id]
	if !ok {
		return InstanceInfo{}, false
	}
	return g.instanceInfoLocked(inst), true
}

// Create admits a new file, charging its rounded page count and one inode.
func (g *TmpfsBudgetGuard) Create(instanceID, fileID, owner string, size int) (Admission, error) {
	if strings.TrimSpace(instanceID) == "" || size < 0 {
		return Admission{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	inst, ok := g.instances[instanceID]
	if !ok {
		return Admission{}, ErrInstanceNotFound
	}
	if _, ok := inst.Files[fileID]; ok {
		return Admission{}, ErrFileExists
	}
	return g.createLocked(inst, fileID, owner, size), nil
}

// Write extends an existing file, charging only the page delta. A missing file
// is created first.
func (g *TmpfsBudgetGuard) Write(instanceID, fileID, owner string, size int) (Admission, error) {
	if strings.TrimSpace(instanceID) == "" || size < 0 {
		return Admission{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	inst, ok := g.instances[instanceID]
	if !ok {
		return Admission{}, ErrInstanceNotFound
	}

	file, ok := inst.Files[fileID]
	if !ok {
		return g.createLocked(inst, fileID, owner, size), nil
	}
	if file.Owner != owner {
		return Admission{}, ErrOwnerMismatch
	}
	if size < file.Size {
		return Admission{}, ErrInvalidRequest
	}

	newPages := budgetGuardPagesFor(size, g.cfg.PageSize)
	delta := newPages - file.Pages
	reason := g.denialReasonLocked(inst, owner, delta, 0)
	if reason != "" {
		g.rejected++
		return g.deniedAdmissionLocked(inst, reason), nil
	}

	if delta > 0 {
		g.chargeLocked(inst, owner, delta, 0)
		file.Pages = newPages
	}
	file.Size = size
	g.admitted++

	return Admission{
		Allowed:    true,
		Pages:      delta,
		Inodes:     0,
		PagesUsed:  inst.PagesUsed,
		InodesUsed: inst.InodesUsed,
	}, nil
}

// Remove releases the page and inode budgets of one file and admits the head
// of the wait sequence while it fits.
func (g *TmpfsBudgetGuard) Remove(instanceID, fileID string) error {
	if strings.TrimSpace(instanceID) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	inst, ok := g.instances[instanceID]
	if !ok {
		return ErrInstanceNotFound
	}
	file, ok := inst.Files[fileID]
	if !ok {
		return ErrFileNotFound
	}

	g.releaseLocked(inst, file.Owner, file.Pages, 1)
	delete(inst.Files, fileID)
	g.processWaitersLocked(inst)
	return nil
}

// Wait records one pending allocation and returns its claim number.
func (g *TmpfsBudgetGuard) Wait(instanceID, fileID, owner string, size int) (int, error) {
	if strings.TrimSpace(instanceID) == "" || size < 0 {
		return 0, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	inst, ok := g.instances[instanceID]
	if !ok {
		return 0, ErrInstanceNotFound
	}
	if g.cfg.MaxWaiters > 0 && len(inst.Queue) >= g.cfg.MaxWaiters {
		return 0, ErrWaiterBudget
	}

	pages, inodes, err := budgetGuardAllocationNeedLocked(inst, fileID, owner, size, g.cfg.PageSize)
	if err != nil {
		return 0, err
	}

	claim := g.nextClaim
	g.nextClaim++
	info := WaiterInfo{
		Claim:    claim,
		Instance: instanceID,
		File:     fileID,
		Owner:    owner,
		Pages:    pages,
		Inodes:   inodes,
		State:    budgetGuardWaiterWaiting,
	}
	g.waiters[claim] = &budgetGuardWaiter{Info: info, Size: size}
	inst.Queue = append(inst.Queue, claim)
	return claim, nil
}

// Waiter returns one waiter by claim number.
func (g *TmpfsBudgetGuard) Waiter(claim int) (WaiterInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	waiter, ok := g.waiters[claim]
	if !ok {
		return WaiterInfo{}, false
	}
	return waiter.Info, true
}

// Stats reports instance, file, budget and waiter totals.
func (g *TmpfsBudgetGuard) Stats() BudgetStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	var stats BudgetStats
	stats.Instances = len(g.instances)
	stats.Admitted = g.admitted
	stats.Rejected = g.rejected
	for _, inst := range g.instances {
		stats.Files += len(inst.Files)
		stats.PagesUsed += inst.PagesUsed
		stats.InodesUsed += inst.InodesUsed
		stats.Waiters += len(inst.Queue)
	}
	return stats
}

// Snapshot exports instances, files, waiters and budget counters.
func (g *TmpfsBudgetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	doc := budgetGuardSnapshotDocument{
		Version:   budgetGuardSnapshotVersion,
		Config:    g.cfg,
		NextClaim: g.nextClaim,
		Admitted:  g.admitted,
		Rejected:  g.rejected,
		Instances: make([]budgetGuardSnapshotInstance, 0, len(g.instances)),
		Waiters:   make([]budgetGuardSnapshotWaiter, 0, len(g.waiters)),
	}

	ids := make([]string, 0, len(g.instances))
	for id := range g.instances {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		inst := g.instances[id]
		si := budgetGuardSnapshotInstance{
			ID:         inst.ID,
			PagesUsed:  inst.PagesUsed,
			InodesUsed: inst.InodesUsed,
			State:      g.stateLocked(inst),
			Queue:      append([]int(nil), inst.Queue...),
			Files:      make([]FileInfo, 0, len(inst.Files)),
			Users:      make([]budgetGuardSnapshotUser, 0, len(inst.Users)),
		}
		fids := make([]string, 0, len(inst.Files))
		for fid := range inst.Files {
			fids = append(fids, fid)
		}
		sort.Strings(fids)
		for _, fid := range fids {
			file := inst.Files[fid]
			si.Files = append(si.Files, FileInfo{
				ID:       file.ID,
				Instance: file.Instance,
				Owner:    file.Owner,
				Pages:    file.Pages,
				Size:     file.Size,
			})
		}
		owners := make([]string, 0, len(inst.Users))
		for owner := range inst.Users {
			owners = append(owners, owner)
		}
		sort.Strings(owners)
		for _, owner := range owners {
			usage := inst.Users[owner]
			si.Users = append(si.Users, budgetGuardSnapshotUser{
				Owner:  owner,
				Pages:  usage.Pages,
				Inodes: usage.Inodes,
			})
		}
		doc.Instances = append(doc.Instances, si)
	}

	claims := make([]int, 0, len(g.waiters))
	for claim := range g.waiters {
		claims = append(claims, claim)
	}
	sort.Ints(claims)
	for _, claim := range claims {
		waiter := g.waiters[claim]
		doc.Waiters = append(doc.Waiters, budgetGuardSnapshotWaiter{
			Info: waiter.Info,
			Size: waiter.Size,
		})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *TmpfsBudgetGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc budgetGuardSnapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if doc.Version != budgetGuardSnapshotVersion {
		return fmt.Errorf("%w: unsupported version", ErrBadSnapshot)
	}
	if doc.Config.PageSize <= 0 {
		doc.Config.PageSize = budgetGuardDefaultPageSize
	}
	if doc.NextClaim <= 0 || doc.Admitted < 0 || doc.Rejected < 0 {
		return fmt.Errorf("%w: invalid counters", ErrBadSnapshot)
	}

	restored := &TmpfsBudgetGuard{
		cfg:       doc.Config,
		instances: make(map[string]*budgetGuardInstance),
		waiters:   make(map[int]*budgetGuardWaiter),
		nextClaim: doc.NextClaim,
		admitted:  doc.Admitted,
		rejected:  doc.Rejected,
	}

	for _, si := range doc.Instances {
		if strings.TrimSpace(si.ID) == "" {
			return fmt.Errorf("%w: blank instance", ErrBadSnapshot)
		}
		if _, exists := restored.instances[si.ID]; exists {
			return fmt.Errorf("%w: duplicate instance", ErrBadSnapshot)
		}
		if si.PagesUsed < 0 || si.InodesUsed < 0 || si.State != budgetGuardStateSufficient && si.State != budgetGuardStateReclaiming {
			return fmt.Errorf("%w: invalid instance accounting", ErrBadSnapshot)
		}

		inst := &budgetGuardInstance{
			ID:         si.ID,
			PagesUsed:  si.PagesUsed,
			InodesUsed: si.InodesUsed,
			Files:      make(map[string]*budgetGuardFile, len(si.Files)),
			Users:      make(map[string]budgetGuardUserUsage, len(si.Users)),
			Queue:      append([]int(nil), si.Queue...),
		}

		var pagesFromFiles, inodesFromFiles int
		for _, info := range si.Files {
			if info.Instance != si.ID {
				return fmt.Errorf("%w: invalid file", ErrBadSnapshot)
			}
			if _, exists := inst.Files[info.ID]; exists {
				return fmt.Errorf("%w: duplicate file", ErrBadSnapshot)
			}
			if info.Size < 0 || info.Pages < 0 || info.Pages != budgetGuardPagesFor(info.Size, doc.Config.PageSize) {
				return fmt.Errorf("%w: invalid file pages", ErrBadSnapshot)
			}
			file := &budgetGuardFile{
				ID:       info.ID,
				Instance: si.ID,
				Owner:    info.Owner,
				Pages:    info.Pages,
				Size:     info.Size,
			}
			inst.Files[file.ID] = file
			pagesFromFiles += file.Pages
			inodesFromFiles++
		}
		if pagesFromFiles != inst.PagesUsed || inodesFromFiles != inst.InodesUsed {
			return fmt.Errorf("%w: instance usage does not match files", ErrBadSnapshot)
		}
		if doc.Config.MaxPages > 0 && inst.PagesUsed > doc.Config.MaxPages {
			return fmt.Errorf("%w: page usage exceeds the hard limit", ErrBadSnapshot)
		}
		if doc.Config.MaxInodes > 0 && inst.InodesUsed > doc.Config.MaxInodes {
			return fmt.Errorf("%w: inode usage exceeds the hard limit", ErrBadSnapshot)
		}
		if doc.Config.MaxWaiters > 0 && len(inst.Queue) > doc.Config.MaxWaiters {
			return fmt.Errorf("%w: waiter queue exceeds the cap", ErrBadSnapshot)
		}

		for _, usage := range si.Users {
			if _, exists := inst.Users[usage.Owner]; exists {
				return fmt.Errorf("%w: duplicate user", ErrBadSnapshot)
			}
			if usage.Pages < 0 || usage.Inodes < 0 || usage.Pages == 0 && usage.Inodes == 0 {
				return fmt.Errorf("%w: invalid user accounting", ErrBadSnapshot)
			}
			if doc.Config.MaxUserPages > 0 && usage.Pages > doc.Config.MaxUserPages {
				return fmt.Errorf("%w: user page usage exceeds the quota", ErrBadSnapshot)
			}
			if doc.Config.MaxUserInodes > 0 && usage.Inodes > doc.Config.MaxUserInodes {
				return fmt.Errorf("%w: user inode usage exceeds the quota", ErrBadSnapshot)
			}
			inst.Users[usage.Owner] = budgetGuardUserUsage{Pages: usage.Pages, Inodes: usage.Inodes}
		}
		expectedUsers := make(map[string]budgetGuardUserUsage)
		for _, file := range inst.Files {
			usage := expectedUsers[file.Owner]
			usage.Pages += file.Pages
			usage.Inodes++
			expectedUsers[file.Owner] = usage
		}
		if len(inst.Users) != len(expectedUsers) {
			return fmt.Errorf("%w: user accounting does not match files", ErrBadSnapshot)
		}
		for owner, expected := range expectedUsers {
			if got := inst.Users[owner]; got != expected {
				return fmt.Errorf("%w: user accounting does not match files", ErrBadSnapshot)
			}
		}
		if restored.stateLocked(inst) != si.State {
			return fmt.Errorf("%w: instance state does not match usage", ErrBadSnapshot)
		}
		restored.instances[si.ID] = inst
	}

	for _, sw := range doc.Waiters {
		info := sw.Info
		if info.Claim <= 0 || info.State != budgetGuardWaiterWaiting && info.State != budgetGuardWaiterAdmitted || sw.Size < 0 {
			return fmt.Errorf("%w: invalid waiter", ErrBadSnapshot)
		}
		if _, exists := restored.waiters[info.Claim]; exists {
			return fmt.Errorf("%w: duplicate waiter claim", ErrBadSnapshot)
		}
		if info.Pages < 0 || info.Inodes < 0 || info.Inodes > 1 {
			return fmt.Errorf("%w: invalid waiter allocation", ErrBadSnapshot)
		}
		if _, exists := restored.instances[info.Instance]; !exists {
			return fmt.Errorf("%w: waiter references an unknown instance", ErrBadSnapshot)
		}
		if info.Reason != "" && info.Reason != budgetGuardReasonInode && info.Reason != budgetGuardReasonPages &&
			info.Reason != budgetGuardReasonUserPages && info.Reason != budgetGuardReasonUserInodes && info.Reason != budgetGuardReasonReclaim {
			return fmt.Errorf("%w: invalid waiter reason", ErrBadSnapshot)
		}
		restored.waiters[info.Claim] = &budgetGuardWaiter{Info: info, Size: sw.Size}
	}

	maxClaim := 0
	for claim := range restored.waiters {
		if claim > maxClaim {
			maxClaim = claim
		}
	}
	if maxClaim > 0 && restored.nextClaim <= maxClaim {
		return fmt.Errorf("%w: claim sequence regressed", ErrBadSnapshot)
	}

	waitingByQueue := make(map[int]int)
	for _, inst := range restored.instances {
		previous := 0
		for _, claim := range inst.Queue {
			if claim <= previous {
				return fmt.Errorf("%w: waiter queue is not ordered", ErrBadSnapshot)
			}
			previous = claim
			waiter, ok := restored.waiters[claim]
			if !ok {
				return fmt.Errorf("%w: waiter queue references unknown claim", ErrBadSnapshot)
			}
			if waiter.Info.State != budgetGuardWaiterWaiting || waiter.Info.Instance != inst.ID {
				return fmt.Errorf("%w: invalid queued waiter", ErrBadSnapshot)
			}
			waitingByQueue[claim]++
			if waitingByQueue[claim] > 1 {
				return fmt.Errorf("%w: waiter queued more than once", ErrBadSnapshot)
			}
		}
	}
	for claim, waiter := range restored.waiters {
		switch waiter.Info.State {
		case budgetGuardWaiterWaiting:
			if waitingByQueue[claim] != 1 {
				return fmt.Errorf("%w: waiting claim not queued", ErrBadSnapshot)
			}
		case budgetGuardWaiterAdmitted:
			if waitingByQueue[claim] != 0 || waiter.Info.Reason != "" {
				return fmt.Errorf("%w: admitted claim is queued or has a denial reason", ErrBadSnapshot)
			}
		}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = restored.cfg
	g.instances = restored.instances
	g.waiters = restored.waiters
	g.nextClaim = restored.nextClaim
	g.admitted = restored.admitted
	g.rejected = restored.rejected
	return nil
}

func budgetGuardPagesFor(size, pageSize int) int {
	if size <= 0 {
		return 0
	}
	pages := size / pageSize
	if size%pageSize != 0 {
		pages++
	}
	return pages
}

func budgetGuardAllocationNeedLocked(inst *budgetGuardInstance, fileID, owner string, size, pageSize int) (int, int, error) {
	if file, ok := inst.Files[fileID]; ok {
		if file.Owner != owner {
			return 0, 0, ErrOwnerMismatch
		}
		if size < file.Size {
			return 0, 0, ErrInvalidRequest
		}
		return budgetGuardPagesFor(size, pageSize) - file.Pages, 0, nil
	}
	return budgetGuardPagesFor(size, pageSize), 1, nil
}

func (g *TmpfsBudgetGuard) createLocked(inst *budgetGuardInstance, fileID, owner string, size int) Admission {
	pages := budgetGuardPagesFor(size, g.cfg.PageSize)
	inodes := 1
	reason := g.denialReasonLocked(inst, owner, pages, inodes)
	if reason != "" {
		g.rejected++
		return g.deniedAdmissionLocked(inst, reason)
	}

	g.chargeLocked(inst, owner, pages, inodes)
	inst.Files[fileID] = &budgetGuardFile{
		ID:       fileID,
		Instance: inst.ID,
		Owner:    owner,
		Pages:    pages,
		Size:     size,
	}
	g.admitted++

	return Admission{
		Allowed:    true,
		Pages:      pages,
		Inodes:     inodes,
		PagesUsed:  inst.PagesUsed,
		InodesUsed: inst.InodesUsed,
	}
}

func (g *TmpfsBudgetGuard) denialReasonLocked(inst *budgetGuardInstance, owner string, pages, inodes int) string {
	if (pages > 0 || inodes > 0) && g.stateLocked(inst) == budgetGuardStateReclaiming {
		return budgetGuardReasonReclaim
	}
	if budgetGuardExceedsLimit(inst.PagesUsed, pages, g.cfg.MaxPages) {
		return budgetGuardReasonPages
	}
	if budgetGuardExceedsLimit(inst.InodesUsed, inodes, g.cfg.MaxInodes) {
		return budgetGuardReasonInode
	}
	usage := inst.Users[owner]
	if budgetGuardExceedsLimit(usage.Pages, pages, g.cfg.MaxUserPages) {
		return budgetGuardReasonUserPages
	}
	if budgetGuardExceedsLimit(usage.Inodes, inodes, g.cfg.MaxUserInodes) {
		return budgetGuardReasonUserInodes
	}
	return ""
}

func (g *TmpfsBudgetGuard) deniedAdmissionLocked(inst *budgetGuardInstance, reason string) Admission {
	return Admission{
		Reason:     reason,
		PagesUsed:  inst.PagesUsed,
		InodesUsed: inst.InodesUsed,
	}
}

func (g *TmpfsBudgetGuard) chargeLocked(inst *budgetGuardInstance, owner string, pages, inodes int) {
	if pages == 0 && inodes == 0 {
		return
	}
	inst.PagesUsed += pages
	inst.InodesUsed += inodes
	usage := inst.Users[owner]
	usage.Pages += pages
	usage.Inodes += inodes
	inst.Users[owner] = usage
}

func (g *TmpfsBudgetGuard) releaseLocked(inst *budgetGuardInstance, owner string, pages, inodes int) {
	inst.PagesUsed -= pages
	inst.InodesUsed -= inodes
	usage := inst.Users[owner]
	usage.Pages -= pages
	usage.Inodes -= inodes
	if usage.Pages == 0 && usage.Inodes == 0 {
		delete(inst.Users, owner)
	} else {
		inst.Users[owner] = usage
	}
}

func (g *TmpfsBudgetGuard) processWaitersLocked(inst *budgetGuardInstance) {
	for len(inst.Queue) > 0 {
		claim := inst.Queue[0]
		waiter, ok := g.waiters[claim]
		if !ok {
			inst.Queue = inst.Queue[1:]
			continue
		}

		pages, inodes, err := budgetGuardAllocationNeedLocked(inst, waiter.Info.File, waiter.Info.Owner, waiter.Size, g.cfg.PageSize)
		if err != nil {
			return
		}
		reason := g.denialReasonLocked(inst, waiter.Info.Owner, pages, inodes)
		if reason != "" {
			return
		}

		file, exists := inst.Files[waiter.Info.File]
		if exists {
			g.chargeLocked(inst, waiter.Info.Owner, pages, 0)
			file.Pages += pages
			file.Size = waiter.Size
		} else {
			g.chargeLocked(inst, waiter.Info.Owner, pages, inodes)
			inst.Files[waiter.Info.File] = &budgetGuardFile{
				ID:       waiter.Info.File,
				Instance: inst.ID,
				Owner:    waiter.Info.Owner,
				Pages:    pages,
				Size:     waiter.Size,
			}
		}

		waiter.Info.Pages = pages
		waiter.Info.Inodes = inodes
		waiter.Info.State = budgetGuardWaiterAdmitted
		waiter.Info.Reason = ""
		inst.Queue = inst.Queue[1:]
		g.admitted++
	}
}

func (g *TmpfsBudgetGuard) instanceInfoLocked(inst *budgetGuardInstance) InstanceInfo {
	return InstanceInfo{
		ID:          inst.ID,
		PagesUsed:   inst.PagesUsed,
		PagesLimit:  g.cfg.MaxPages,
		InodesUsed:  inst.InodesUsed,
		InodesLimit: g.cfg.MaxInodes,
		Waiters:     len(inst.Queue),
		State:       g.stateLocked(inst),
	}
}

func (g *TmpfsBudgetGuard) stateLocked(inst *budgetGuardInstance) string {
	if budgetGuardAtHighWater(inst.PagesUsed, g.cfg.MaxPages, g.cfg.HighWaterPermille) {
		return budgetGuardStateReclaiming
	}
	return budgetGuardStateSufficient
}

func budgetGuardAtHighWater(used, limit, permille int) bool {
	if limit <= 0 || permille <= 0 {
		return false
	}
	return int64(used)*1000 >= int64(limit)*int64(permille)
}

func budgetGuardExceedsLimit(used, delta, limit int) bool {
	if limit <= 0 || delta <= 0 {
		return false
	}
	if used >= limit {
		return true
	}
	return delta > limit-used
}
