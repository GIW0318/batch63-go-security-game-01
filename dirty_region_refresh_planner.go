package task

import (
	"encoding/json"
	"errors"
	"sort"
)

// Errors reported while setting the baseline frame, submitting frames and
// moving the planner through a snapshot.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBadSnapshot    = errors.New("malformed refresh snapshot")
	ErrFrameMismatch  = errors.New("frame does not match planner dimensions")
)

// RefreshConfig carries the block grid, stripe height, difference threshold and
// the per-frame refresh area budget.
type RefreshConfig struct {
	BlockSize     int
	StripeHeight  int
	DiffThreshold int
	AreaBudget    int
}

// FrameBuffer is one grayscale frame submitted for comparison.
type FrameBuffer struct {
	FrameID int
	Width   int
	Height  int
	Pixels  []uint8
}

// DirtyBlock is one block whose difference exceeded the threshold.
type DirtyBlock struct {
	BlockX int
	BlockY int
	Diff   int
}

// RefreshRect is one non-overlapping refresh rectangle in pixel units.
type RefreshRect struct {
	X      int
	Y      int
	Width  int
	Height int
	Area   int
	Change int
}

// RefreshResult reports which rectangles were refreshed and which were kept.
type RefreshResult struct {
	FrameID        int
	Refreshed      []RefreshRect
	Deferred       []RefreshRect
	DirtyRemaining int
}

// RefreshStats counts frames, dirty blocks, rectangles and refreshed pixels.
type RefreshStats struct {
	Frames          int
	DirtyBlocks     int
	RefreshedRects  int
	DeferredRects   int
	RefreshedPixels int
}

// DirtyRegionRefreshPlanner compares frames against a baseline, merges dirty
// blocks into rectangles and refreshes them under an area budget.
type DirtyRegionRefreshPlanner struct {
	cfg       RefreshConfig
	width     int
	height    int
	blockCols int
	blockRows int

	reference []uint8
	dirty     []bool
	dirtyDiff []int
	pending   []RefreshRect
	stats     RefreshStats
	last      RefreshResult
	hasLast   bool
}

// NewDirtyRegionRefreshPlanner builds a planner for a fixed frame grid.
func NewDirtyRegionRefreshPlanner(cfg RefreshConfig, width, height int) (*DirtyRegionRefreshPlanner, error) {
	if cfg.BlockSize <= 0 || cfg.StripeHeight <= 0 || cfg.DiffThreshold < 0 || cfg.AreaBudget < 0 {
		return nil, ErrInvalidRequest
	}
	if width <= 0 || height <= 0 || width%cfg.BlockSize != 0 || height%cfg.BlockSize != 0 {
		return nil, ErrInvalidRequest
	}

	blockCols := width / cfg.BlockSize
	blockRows := height / cfg.BlockSize
	if blockCols <= 0 || blockRows <= 0 {
		return nil, ErrInvalidRequest
	}

	return &DirtyRegionRefreshPlanner{
		cfg:       cfg,
		width:     width,
		height:    height,
		blockCols: blockCols,
		blockRows: blockRows,
		reference: make([]uint8, width*height),
		dirty:     make([]bool, blockCols*blockRows),
		dirtyDiff: make([]int, blockCols*blockRows),
	}, nil
}

// Config returns the bounds the planner was built with.
func (p *DirtyRegionRefreshPlanner) Config() RefreshConfig {
	return p.cfg
}

// SetReference replaces the baseline frame and clears dirty state.
func (p *DirtyRegionRefreshPlanner) SetReference(frame FrameBuffer) error {
	if err := p.validateFrame(frame); err != nil {
		return err
	}

	copy(p.reference, frame.Pixels)
	p.clearDirtyState()
	return nil
}

// SubmitFrame compares one frame against the baseline, refreshes what fits the
// area budget and keeps the rest dirty.
func (p *DirtyRegionRefreshPlanner) SubmitFrame(frame FrameBuffer) (RefreshResult, error) {
	if err := p.validateFrame(frame); err != nil {
		return RefreshResult{}, err
	}

	p.compareFrame(frame)
	dirtyCount := p.countDirtyBlocks()
	candidates := p.mergeDirtyBlocks()
	sortRefreshRects(candidates)

	refreshed := make([]RefreshRect, 0, len(candidates))
	deferred := make([]RefreshRect, 0, len(candidates))
	remainingBudget := p.cfg.AreaBudget
	for _, rect := range candidates {
		if rect.Area <= remainingBudget {
			refreshed = append(refreshed, rect)
			remainingBudget -= rect.Area
			continue
		}
		deferred = append(deferred, rect)
	}

	for _, rect := range refreshed {
		p.refreshRect(frame, rect)
	}

	result := RefreshResult{
		FrameID:        frame.FrameID,
		Refreshed:      refreshed,
		Deferred:       deferred,
		DirtyRemaining: p.countDirtyBlocks(),
	}
	p.pending = cloneRectangles(deferred)
	p.stats.Frames++
	p.stats.DirtyBlocks += dirtyCount
	p.stats.RefreshedRects += len(refreshed)
	p.stats.DeferredRects += len(deferred)
	p.stats.RefreshedPixels += areaOf(refreshed)
	p.last = cloneResult(result)
	p.hasLast = true

	return result, nil
}

// DirtyBlocks returns the dirty blocks still waiting for a refresh.
func (p *DirtyRegionRefreshPlanner) DirtyBlocks() []DirtyBlock {
	blocks := make([]DirtyBlock, 0, p.countDirtyBlocks())
	for blockY := 0; blockY < p.blockRows; blockY++ {
		for blockX := 0; blockX < p.blockCols; blockX++ {
			index := blockY*p.blockCols + blockX
			if !p.dirty[index] {
				continue
			}
			blocks = append(blocks, DirtyBlock{
				BlockX: blockX,
				BlockY: blockY,
				Diff:   p.dirtyDiff[index],
			})
		}
	}
	return blocks
}

// PendingRects returns the rectangles deferred by the area budget.
func (p *DirtyRegionRefreshPlanner) PendingRects() []RefreshRect {
	return cloneRectangles(p.pending)
}

// ReferencePixel returns one baseline pixel and whether it is inside the frame.
func (p *DirtyRegionRefreshPlanner) ReferencePixel(x, y int) (uint8, bool) {
	if x < 0 || y < 0 || x >= p.width || y >= p.height {
		return 0, false
	}
	return p.reference[y*p.width+x], true
}

// LastResult returns the most recent frame result.
func (p *DirtyRegionRefreshPlanner) LastResult() (RefreshResult, bool) {
	if !p.hasLast {
		return RefreshResult{}, false
	}
	return cloneResult(p.last), true
}

// Stats reports frame, dirty block and refresh counters.
func (p *DirtyRegionRefreshPlanner) Stats() RefreshStats {
	return p.stats
}

// Reset clears dirty state and statistics while keeping the baseline frame.
func (p *DirtyRegionRefreshPlanner) Reset() {
	p.clearDirtyState()
	p.stats = RefreshStats{}
}

// Snapshot exports the baseline frame, dirty bitmap, pending rectangles and
// statistics.
func (p *DirtyRegionRefreshPlanner) Snapshot() ([]byte, error) {
	snapshot := refreshSnapshot{
		Magic:      refreshSnapshotMagic,
		Version:    refreshSnapshotVersion,
		Width:      p.width,
		Height:     p.height,
		Config:     p.cfg,
		Reference:  clonePixels(p.reference),
		Dirty:      cloneBools(p.dirty),
		DirtyDiff:  cloneInts(p.dirtyDiff),
		Pending:    cloneRectangles(p.pending),
		Stats:      p.stats,
		LastResult: cloneResult(p.last),
		HasLast:    p.hasLast,
	}
	return json.Marshal(snapshot)
}

// Restore replaces planner state from a snapshot.
func (p *DirtyRegionRefreshPlanner) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot refreshSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != refreshSnapshotMagic || snapshot.Version != refreshSnapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Width != p.width || snapshot.Height != p.height || snapshot.Config != p.cfg {
		return ErrBadSnapshot
	}

	blockCount := p.blockCols * p.blockRows
	if len(snapshot.Reference) != p.width*p.height || len(snapshot.Dirty) != blockCount || len(snapshot.DirtyDiff) != blockCount {
		return ErrBadSnapshot
	}
	if !p.validPendingRects(snapshot.Pending, snapshot.Dirty) {
		return ErrBadSnapshot
	}

	p.reference = clonePixels(snapshot.Reference)
	p.dirty = cloneBools(snapshot.Dirty)
	p.dirtyDiff = cloneInts(snapshot.DirtyDiff)
	p.pending = cloneRectangles(snapshot.Pending)
	p.stats = snapshot.Stats
	p.last = cloneResult(snapshot.LastResult)
	p.hasLast = snapshot.HasLast
	return nil
}

const (
	refreshSnapshotMagic   = "gsb.batch63.dirty-region-refresh"
	refreshSnapshotVersion = 1
)

type refreshSnapshot struct {
	Magic      string        `json:"magic"`
	Version    int           `json:"version"`
	Width      int           `json:"width"`
	Height     int           `json:"height"`
	Config     RefreshConfig `json:"config"`
	Reference  []uint8       `json:"reference"`
	Dirty      []bool        `json:"dirty"`
	DirtyDiff  []int         `json:"dirtyDiff"`
	Pending    []RefreshRect `json:"pending"`
	Stats      RefreshStats  `json:"stats"`
	LastResult RefreshResult `json:"lastResult"`
	HasLast    bool          `json:"hasLast"`
}

func (p *DirtyRegionRefreshPlanner) validateFrame(frame FrameBuffer) error {
	if frame.Width != p.width || frame.Height != p.height || len(frame.Pixels) != p.width*p.height {
		return ErrFrameMismatch
	}
	return nil
}

func (p *DirtyRegionRefreshPlanner) clearDirtyState() {
	for index := range p.dirty {
		p.dirty[index] = false
		p.dirtyDiff[index] = 0
	}
	p.pending = nil
	p.last = RefreshResult{}
	p.hasLast = false
}

func (p *DirtyRegionRefreshPlanner) compareFrame(frame FrameBuffer) {
	blockSize := p.cfg.BlockSize
	for blockY := 0; blockY < p.blockRows; blockY++ {
		for blockX := 0; blockX < p.blockCols; blockX++ {
			diff := 0
			for y := blockY * blockSize; y < (blockY+1)*blockSize; y++ {
				row := y * p.width
				for x := blockX * blockSize; x < (blockX+1)*blockSize; x++ {
					current := int(frame.Pixels[row+x])
					reference := int(p.reference[row+x])
					if current > reference {
						diff += current - reference
					} else {
						diff += reference - current
					}
				}
			}

			index := blockY*p.blockCols + blockX
			if diff > p.cfg.DiffThreshold {
				p.dirty[index] = true
				p.dirtyDiff[index] = diff
				continue
			}
			if !p.dirty[index] {
				p.dirtyDiff[index] = 0
			}
		}
	}
}

type blockRunKey struct {
	start int
	end   int
}

func (p *DirtyRegionRefreshPlanner) mergeDirtyBlocks() []RefreshRect {
	blockSize := p.cfg.BlockSize
	rects := make([]RefreshRect, 0)
	for stripeStart := 0; stripeStart < p.blockRows; stripeStart += p.cfg.StripeHeight {
		stripeEnd := stripeStart + p.cfg.StripeHeight
		if stripeEnd > p.blockRows {
			stripeEnd = p.blockRows
		}

		active := make(map[blockRunKey]RefreshRect)
		for blockY := stripeStart; blockY < stripeEnd; blockY++ {
			next := make(map[blockRunKey]RefreshRect)
			for blockX := 0; blockX < p.blockCols; {
				index := blockY*p.blockCols + blockX
				if !p.dirty[index] {
					blockX++
					continue
				}

				start := blockX
				change := 0
				for blockX < p.blockCols {
					index = blockY*p.blockCols + blockX
					if !p.dirty[index] {
						break
					}
					change += p.dirtyDiff[index]
					blockX++
				}

				key := blockRunKey{start: start, end: blockX}
				if rect, ok := active[key]; ok {
					rect.Height += blockSize
					rect.Area = rect.Width * rect.Height
					rect.Change += change
					next[key] = rect
					continue
				}

				next[key] = RefreshRect{
					X:      start * blockSize,
					Y:      blockY * blockSize,
					Width:  (blockX - start) * blockSize,
					Height: blockSize,
					Area:   (blockX - start) * blockSize * blockSize,
					Change: change,
				}
			}

			for key, rect := range active {
				if _, ok := next[key]; !ok {
					rects = append(rects, rect)
				}
			}
			active = next
		}

		for _, rect := range active {
			rects = append(rects, rect)
		}
	}
	return rects
}

func sortRefreshRects(rects []RefreshRect) {
	sort.Slice(rects, func(i, j int) bool {
		left := rects[i]
		right := rects[j]
		if left.Change != right.Change {
			return left.Change > right.Change
		}
		if left.Area != right.Area {
			return left.Area > right.Area
		}
		if left.Y != right.Y {
			return left.Y < right.Y
		}
		return left.X < right.X
	})
}

func (p *DirtyRegionRefreshPlanner) refreshRect(frame FrameBuffer, rect RefreshRect) {
	for y := rect.Y; y < rect.Y+rect.Height; y++ {
		start := y*p.width + rect.X
		copy(p.reference[start:start+rect.Width], frame.Pixels[start:start+rect.Width])
	}

	blockSize := p.cfg.BlockSize
	for blockY := rect.Y / blockSize; blockY < (rect.Y+rect.Height)/blockSize; blockY++ {
		for blockX := rect.X / blockSize; blockX < (rect.X+rect.Width)/blockSize; blockX++ {
			index := blockY*p.blockCols + blockX
			p.dirty[index] = false
			p.dirtyDiff[index] = 0
		}
	}
}

func (p *DirtyRegionRefreshPlanner) countDirtyBlocks() int {
	count := 0
	for _, dirty := range p.dirty {
		if dirty {
			count++
		}
	}
	return count
}

func (p *DirtyRegionRefreshPlanner) validPendingRects(rects []RefreshRect, dirty []bool) bool {
	blockSize := p.cfg.BlockSize
	covered := make([]bool, len(dirty))
	for _, rect := range rects {
		if rect.X < 0 || rect.Y < 0 || rect.Width <= 0 || rect.Height <= 0 {
			return false
		}
		if rect.X%blockSize != 0 || rect.Y%blockSize != 0 || rect.Width%blockSize != 0 || rect.Height%blockSize != 0 {
			return false
		}
		if rect.X+rect.Width > p.width || rect.Y+rect.Height > p.height {
			return false
		}
		if rect.Area != rect.Width*rect.Height {
			return false
		}

		for blockY := rect.Y / blockSize; blockY < (rect.Y+rect.Height)/blockSize; blockY++ {
			for blockX := rect.X / blockSize; blockX < (rect.X+rect.Width)/blockSize; blockX++ {
				index := blockY*p.blockCols + blockX
				if covered[index] || !dirty[index] {
					return false
				}
				covered[index] = true
			}
		}
	}

	for index, isDirty := range dirty {
		if isDirty && !covered[index] {
			return false
		}
	}
	return true
}

func clonePixels(pixels []uint8) []uint8 {
	if pixels == nil {
		return nil
	}
	cloned := make([]uint8, len(pixels))
	copy(cloned, pixels)
	return cloned
}

func cloneBools(values []bool) []bool {
	if values == nil {
		return nil
	}
	cloned := make([]bool, len(values))
	copy(cloned, values)
	return cloned
}

func cloneInts(values []int) []int {
	if values == nil {
		return nil
	}
	cloned := make([]int, len(values))
	copy(cloned, values)
	return cloned
}

func cloneRectangles(rects []RefreshRect) []RefreshRect {
	if rects == nil {
		return nil
	}
	cloned := make([]RefreshRect, len(rects))
	copy(cloned, rects)
	return cloned
}

func cloneResult(result RefreshResult) RefreshResult {
	result.Refreshed = cloneRectangles(result.Refreshed)
	result.Deferred = cloneRectangles(result.Deferred)
	return result
}

func areaOf(rects []RefreshRect) int {
	area := 0
	for _, rect := range rects {
		area += rect.Area
	}
	return area
}
