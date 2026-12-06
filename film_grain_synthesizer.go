package task

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"sync"
)

var (
	ErrInvalidConfig  = errors.New("invalid film grain config")
	ErrInvalidRequest = errors.New("invalid grain request")
	ErrInvalidPixel   = errors.New("invalid grain pixel")
	ErrNoLens         = errors.New("lens not set")
	ErrInvalidCurve   = errors.New("invalid grain curve")
	ErrBadSnapshot    = errors.New("malformed film grain snapshot")
)

const (
	minOctaves = 1
	maxOctaves = 8

	snapshotMagic     = "GSB-FILM-GRAIN-SNAPSHOT-V1"
	snapshotHeaderLen = len(snapshotMagic) + 4
	snapshotVersion   = 1
)

const (
	grainSaltMono uint64 = 0x6a09e667f3bcc909
	grainSaltR    uint64 = 0xbb67ae8584caa73b
	grainSaltG    uint64 = 0x3c6ef372fe94f82b
	grainSaltB    uint64 = 0xa54ff53a5f1d36f1
)

type GrainConfig struct {
	MaxPixelsPerFrame int
	Octaves           int
	ColorIntensity    float64
}

type PixelColor struct {
	R float64
	G float64
	B float64
}

type PixelSample struct {
	X     int
	Y     int
	Color PixelColor
}

type GrainPixel struct {
	X         int
	Y         int
	R         float64
	G         float64
	B         float64
	Amplitude float64
	Processed bool
}

type CurvePoint struct {
	Luminance float64
	Amplitude float64
}

type GrainFrameInfo struct {
	LensID    string
	Frame     uint64
	Processed int
	Skipped   int
	Budget    int
}

type GrainStats struct {
	Frames        int
	Pixels        int
	Reused        int
	BudgetSkipped int
}

type grainSnapshot struct {
	Version   int          `json:"version"`
	Config    GrainConfig  `json:"config"`
	LensID    string       `json:"lens_id"`
	Frame     uint64       `json:"frame"`
	Curve     []CurvePoint `json:"curve"`
	Processed int          `json:"processed"`
	Skipped   int          `json:"skipped"`
	Stats     GrainStats   `json:"stats"`
	Pixels    []GrainPixel `json:"pixels"`
}

type FilmGrainSynthesizer struct {
	mu           sync.Mutex
	cfg          GrainConfig
	lensID       string
	frame        uint64
	curve        []CurvePoint
	processed    int
	frameSkipped int
	cache        map[[2]int]GrainPixel
	stats        GrainStats
}

func NewFilmGrainSynthesizer(cfg GrainConfig) *FilmGrainSynthesizer {
	return &FilmGrainSynthesizer{
		cfg:   cfg,
		curve: defaultGrainCurve(),
		cache: make(map[[2]int]GrainPixel),
	}
}

func ValidateGrainConfig(cfg GrainConfig) error {
	if cfg.MaxPixelsPerFrame <= 0 {
		return fmt.Errorf("%w: MaxPixelsPerFrame must be positive", ErrInvalidConfig)
	}
	if cfg.Octaves < minOctaves || cfg.Octaves > maxOctaves {
		return fmt.Errorf("%w: Octaves must be in [%d, %d]", ErrInvalidConfig, minOctaves, maxOctaves)
	}
	if !isFiniteFloat(cfg.ColorIntensity) || cfg.ColorIntensity < 0 || cfg.ColorIntensity > 1 {
		return fmt.Errorf("%w: ColorIntensity must be in [0, 1]", ErrInvalidConfig)
	}
	return nil
}

func (g *FilmGrainSynthesizer) Config() GrainConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

func (g *FilmGrainSynthesizer) SetLens(lensID string) error {
	if lensID == "" {
		return fmt.Errorf("%w: lens identifier must not be empty", ErrInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if g.lensID != lensID {
		g.lensID = lensID
		g.cache = make(map[[2]int]GrainPixel)
		g.processed = 0
		g.frameSkipped = 0
	}
	return nil
}

func (g *FilmGrainSynthesizer) LensID() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lensID
}

func (g *FilmGrainSynthesizer) AdvanceFrame() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.frame++
	g.stats.Frames++
	g.processed = 0
	g.frameSkipped = 0
	g.cache = make(map[[2]int]GrainPixel)
	return g.frame
}

func (g *FilmGrainSynthesizer) CurrentFrame() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.frame
}

func (g *FilmGrainSynthesizer) SetColorIntensity(intensity float64) error {
	if !isFiniteFloat(intensity) || intensity < 0 || intensity > 1 {
		return fmt.Errorf("%w: ColorIntensity must be in [0, 1]", ErrInvalidConfig)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.ColorIntensity = intensity
	return nil
}

func (g *FilmGrainSynthesizer) SetMaxPixelsPerFrame(n int) error {
	if n <= 0 {
		return fmt.Errorf("%w: MaxPixelsPerFrame must be positive", ErrInvalidConfig)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg.MaxPixelsPerFrame = n
	return nil
}

func (g *FilmGrainSynthesizer) SetCurve(curve []CurvePoint) error {
	if err := validateCurve(curve); err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.curve = cloneCurve(curve)
	return nil
}

func (g *FilmGrainSynthesizer) Curve() []CurvePoint {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneCurve(g.curve)
}

func (g *FilmGrainSynthesizer) ApplyPixel(x, y int, color PixelColor) (GrainPixel, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.lensID == "" {
		return GrainPixel{}, ErrNoLens
	}
	if err := ValidateGrainConfig(g.cfg); err != nil {
		return GrainPixel{}, err
	}
	if !validPixelColor(color) {
		return GrainPixel{}, ErrInvalidPixel
	}

	return g.applyLocked(x, y, color), nil
}

func (g *FilmGrainSynthesizer) ApplyPixels(pixels []PixelSample) ([]GrainPixel, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.lensID == "" {
		return nil, ErrNoLens
	}
	if err := ValidateGrainConfig(g.cfg); err != nil {
		return nil, err
	}
	for _, sample := range pixels {
		if !validPixelColor(sample.Color) {
			return nil, ErrInvalidPixel
		}
	}

	results := make([]GrainPixel, len(pixels))
	for i, sample := range pixels {
		results[i] = g.applyLocked(sample.X, sample.Y, sample.Color)
	}
	return results, nil
}

func (g *FilmGrainSynthesizer) FrameInfo() (GrainFrameInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.lensID == "" {
		return GrainFrameInfo{}, false
	}
	return GrainFrameInfo{
		LensID:    g.lensID,
		Frame:     g.frame,
		Processed: g.processed,
		Skipped:   g.frameSkipped,
		Budget:    g.cfg.MaxPixelsPerFrame,
	}, true
}

func (g *FilmGrainSynthesizer) Stats() GrainStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

func (g *FilmGrainSynthesizer) Reset() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.lensID = ""
	g.frame = 0
	g.curve = nil
	g.processed = 0
	g.frameSkipped = 0
	g.cache = nil
	g.stats = GrainStats{}
	return nil
}

func (g *FilmGrainSynthesizer) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	pixels := make([]GrainPixel, 0, len(g.cache))
	for _, pixel := range g.cache {
		pixels = append(pixels, pixel)
	}
	sort.Slice(pixels, func(i, j int) bool {
		if pixels[i].X != pixels[j].X {
			return pixels[i].X < pixels[j].X
		}
		return pixels[i].Y < pixels[j].Y
	})

	snapshot := grainSnapshot{
		Version:   snapshotVersion,
		Config:    g.cfg,
		LensID:    g.lensID,
		Frame:     g.frame,
		Curve:     cloneCurve(g.curve),
		Processed: g.processed,
		Skipped:   g.frameSkipped,
		Stats:     g.stats,
		Pixels:    pixels,
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	checksum := fnv.New32a()
	_, _ = checksum.Write(payload)
	output := make([]byte, 0, snapshotHeaderLen+len(payload))
	output = append(output, snapshotMagic...)
	output = binary.BigEndian.AppendUint32(output, checksum.Sum32())
	output = append(output, payload...)
	return output, nil
}

func (g *FilmGrainSynthesizer) Restore(data []byte) error {
	snapshot, err := decodeGrainSnapshot(data)
	if err != nil {
		return err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.cfg = snapshot.Config
	g.lensID = snapshot.LensID
	g.frame = snapshot.Frame
	g.curve = cloneCurve(snapshot.Curve)
	g.processed = snapshot.Processed
	g.frameSkipped = snapshot.Skipped
	g.stats = snapshot.Stats

	g.cache = make(map[[2]int]GrainPixel, len(snapshot.Pixels))
	for _, pixel := range snapshot.Pixels {
		g.cache[[2]int{pixel.X, pixel.Y}] = pixel
	}
	return nil
}

func (g *FilmGrainSynthesizer) applyLocked(x, y int, color PixelColor) GrainPixel {
	key := [2]int{x, y}
	if cached, ok := g.cache[key]; ok {
		g.stats.Reused++
		return cached
	}

	if g.processed >= g.cfg.MaxPixelsPerFrame {
		g.frameSkipped++
		g.stats.BudgetSkipped++
		return GrainPixel{
			X:         x,
			Y:         y,
			R:         color.R,
			G:         color.G,
			B:         color.B,
			Amplitude: 0,
			Processed: false,
		}
	}

	pixel := synthesizeGrain(g.lensID, g.frame, g.cfg, g.curve, x, y, color)
	g.cache[key] = pixel
	g.processed++
	g.stats.Pixels++
	return pixel
}

func synthesizeGrain(lensID string, frame uint64, cfg GrainConfig, curve []CurvePoint, x, y int, color PixelColor) GrainPixel {
	seed := deriveFrameSeed(lensID, frame)
	luminance := pixelLuminance(color)
	amplitude := curveAmplitude(curve, luminance)
	intensity := cfg.ColorIntensity

	mono := layeredNoise(seed, grainSaltMono, x, y, cfg.Octaves)
	redNoise := layeredNoise(seed, grainSaltR, x, y, cfg.Octaves)
	greenNoise := layeredNoise(seed, grainSaltG, x, y, cfg.Octaves)
	blueNoise := layeredNoise(seed, grainSaltB, x, y, cfg.Octaves)

	redSignal := (1-intensity)*mono + intensity*redNoise
	greenSignal := (1-intensity)*mono + intensity*greenNoise
	blueSignal := (1-intensity)*mono + intensity*blueNoise

	return GrainPixel{
		X:         x,
		Y:         y,
		R:         clampUnit(color.R + amplitude*redSignal),
		G:         clampUnit(color.G + amplitude*greenSignal),
		B:         clampUnit(color.B + amplitude*blueSignal),
		Amplitude: amplitude,
		Processed: true,
	}
}

func defaultGrainCurve() []CurvePoint {
	return []CurvePoint{
		{Luminance: 0, Amplitude: 0},
		{Luminance: 0.125, Amplitude: 0.045},
		{Luminance: 0.25, Amplitude: 0.08},
		{Luminance: 0.375, Amplitude: 0.115},
		{Luminance: 0.5, Amplitude: 0.14},
		{Luminance: 0.625, Amplitude: 0.115},
		{Luminance: 0.75, Amplitude: 0.08},
		{Luminance: 0.875, Amplitude: 0.045},
		{Luminance: 1, Amplitude: 0},
	}
}

func validateCurve(curve []CurvePoint) error {
	if len(curve) < 2 {
		return fmt.Errorf("%w: at least two curve points are required", ErrInvalidCurve)
	}

	previousLuminance := math.Inf(-1)
	for index, point := range curve {
		if !isFiniteFloat(point.Luminance) || point.Luminance < 0 || point.Luminance > 1 {
			return fmt.Errorf("%w: luminance at point %d must be in [0, 1]", ErrInvalidCurve, index)
		}
		if !isFiniteFloat(point.Amplitude) || point.Amplitude < 0 {
			return fmt.Errorf("%w: amplitude at point %d must be finite and non-negative", ErrInvalidCurve, index)
		}
		if index > 0 && point.Luminance <= previousLuminance {
			return fmt.Errorf("%w: luminance must be strictly ascending", ErrInvalidCurve)
		}
		previousLuminance = point.Luminance
	}
	return nil
}

func curveAmplitude(curve []CurvePoint, luminance float64) float64 {
	if !isFiniteFloat(luminance) || luminance <= 0 || luminance >= 1 {
		return 0
	}
	if len(curve) == 0 {
		curve = defaultGrainCurve()
	}
	if luminance < curve[0].Luminance || luminance > curve[len(curve)-1].Luminance {
		return 0
	}

	for index := 1; index < len(curve); index++ {
		right := curve[index]
		if luminance > right.Luminance {
			continue
		}
		left := curve[index-1]
		if luminance == left.Luminance {
			return left.Amplitude
		}
		ratio := (luminance - left.Luminance) / (right.Luminance - left.Luminance)
		return left.Amplitude + (right.Amplitude-left.Amplitude)*ratio
	}
	return curve[len(curve)-1].Amplitude
}

func pixelLuminance(color PixelColor) float64 {
	return 0.2126*color.R + 0.7152*color.G + 0.0722*color.B
}

func validPixelColor(color PixelColor) bool {
	return isFiniteFloat(color.R) && isFiniteFloat(color.G) && isFiniteFloat(color.B)
}

func isFiniteFloat(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func clampUnit(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}

func cloneCurve(curve []CurvePoint) []CurvePoint {
	if curve == nil {
		return nil
	}
	result := make([]CurvePoint, len(curve))
	copy(result, curve)
	return result
}

func deriveFrameSeed(lensID string, frame uint64) uint64 {
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte("gsb-film-grain-synthesizer-v1"))

	var lengthBytes [8]byte
	binary.LittleEndian.PutUint64(lengthBytes[:], uint64(len(lensID)))
	_, _ = hasher.Write(lengthBytes[:])
	_, _ = hasher.Write([]byte(lensID))

	var frameBytes [8]byte
	binary.LittleEndian.PutUint64(frameBytes[:], frame)
	_, _ = hasher.Write(frameBytes[:])
	return hasher.Sum64()
}

func layeredNoise(seed uint64, salt uint64, x, y, octaves int) float64 {
	total := 0.0
	weight := 1.0
	weightSum := 0.0

	for octave := 0; octave < octaves; octave++ {
		octaveSalt := salt ^ uint64(octave+1)*0x9e3779b97f4a7c15
		noise := valueNoise2D(seed, octaveSalt, x, y, octave)
		total += noise * weight
		weightSum += weight
		weight *= 0.5
	}
	return total / weightSum
}

func valueNoise2D(seed, salt uint64, x, y, octave int) float64 {
	frequency := float64(uint64(1) << uint(octave))
	floatingX := float64(x) * frequency
	floatingY := float64(y) * frequency

	x0 := math.Floor(floatingX)
	y0 := math.Floor(floatingY)
	fracX := smoothStep(floatingX - x0)
	fracY := smoothStep(floatingY - y0)

	ix0 := int64(x0)
	iy0 := int64(y0)
	n00 := hashUnit(seed, salt, ix0, iy0)
	n10 := hashUnit(seed, salt, ix0+1, iy0)
	n01 := hashUnit(seed, salt, ix0, iy0+1)
	n11 := hashUnit(seed, salt, ix0+1, iy0+1)

	top := n00*(1-fracX) + n10*fracX
	bottom := n01*(1-fracX) + n11*fracX
	value := top*(1-fracY) + bottom*fracY
	return value*2 - 1
}

func smoothStep(value float64) float64 {
	return value * value * (3 - 2*value)
}

func hashUnit(seed, salt uint64, x, y int64) float64 {
	hash := splitMix64(seed ^ salt)
	hash = splitMix64(hash ^ uint64(x))
	hash = splitMix64(hash ^ uint64(y))
	return float64(hash>>11) / float64(uint64(1)<<53)
}

func splitMix64(value uint64) uint64 {
	value += 0x9e3779b97f4a7c15
	value = (value ^ (value >> 30)) * 0xbf58476d1ce4e5b9
	value = (value ^ (value >> 27)) * 0x94d049bb133111eb
	return value ^ (value >> 31)
}

func decodeGrainSnapshot(data []byte) (grainSnapshot, error) {
	var snapshot grainSnapshot

	if len(data) < snapshotHeaderLen || string(data[:len(snapshotMagic)]) != snapshotMagic {
		return snapshot, fmt.Errorf("%w: invalid snapshot header", ErrBadSnapshot)
	}

	expectedChecksum := binary.BigEndian.Uint32(data[len(snapshotMagic):snapshotHeaderLen])
	payload := data[snapshotHeaderLen:]
	checksum := fnv.New32a()
	_, _ = checksum.Write(payload)
	if checksum.Sum32() != expectedChecksum {
		return snapshot, fmt.Errorf("%w: checksum mismatch", ErrBadSnapshot)
	}

	if err := json.Unmarshal(payload, &snapshot); err != nil {
		return snapshot, fmt.Errorf("%w: invalid JSON: %v", ErrBadSnapshot, err)
	}
	if snapshot.Version != snapshotVersion {
		return snapshot, fmt.Errorf("%w: unsupported version", ErrBadSnapshot)
	}
	if err := ValidateGrainConfig(snapshot.Config); err != nil {
		return snapshot, fmt.Errorf("%w: invalid config: %v", ErrBadSnapshot, err)
	}
	if len(snapshot.Curve) > 0 {
		if err := validateCurve(snapshot.Curve); err != nil {
			return snapshot, fmt.Errorf("%w: invalid curve: %v", ErrBadSnapshot, err)
		}
	}
	if snapshot.Processed < 0 || snapshot.Skipped < 0 || snapshot.Stats.Frames < 0 || snapshot.Stats.Pixels < 0 || snapshot.Stats.Reused < 0 || snapshot.Stats.BudgetSkipped < 0 {
		return snapshot, fmt.Errorf("%w: negative counter", ErrBadSnapshot)
	}
	if len(snapshot.Pixels) != snapshot.Processed {
		return snapshot, fmt.Errorf("%w: cache count does not match processed count", ErrBadSnapshot)
	}

	seen := make(map[[2]int]struct{}, len(snapshot.Pixels))
	for _, pixel := range snapshot.Pixels {
		key := [2]int{pixel.X, pixel.Y}
		if _, exists := seen[key]; exists {
			return snapshot, fmt.Errorf("%w: duplicate cached pixel", ErrBadSnapshot)
		}
		seen[key] = struct{}{}
		if !pixel.Processed || !validPixelColor(PixelColor{R: pixel.R, G: pixel.G, B: pixel.B}) {
			return snapshot, fmt.Errorf("%w: invalid cached pixel", ErrBadSnapshot)
		}
		if pixel.R < 0 || pixel.R > 1 || pixel.G < 0 || pixel.G > 1 || pixel.B < 0 || pixel.B > 1 || !isFiniteFloat(pixel.Amplitude) || pixel.Amplitude < 0 {
			return snapshot, fmt.Errorf("%w: cached pixel out of range", ErrBadSnapshot)
		}
	}
	return snapshot, nil
}
