package task

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while parsing templates, binding argument slots, sealing
// vectors and confirming executable identity.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrTemplateExists      = errors.New("template already loaded")
	ErrTemplateUnknown     = errors.New("template unknown")
	ErrInvalidTemplate     = errors.New("malformed command template")
	ErrShellInterpretation = errors.New("template requires shell interpretation")
	ErrSlotBudget          = errors.New("argument slot budget exhausted")
	ErrArgLength           = errors.New("single argument length budget exhausted")
	ErrVectorLength        = errors.New("argument vector length budget exhausted")
	ErrMissingSlot         = errors.New("declared argument slot has no value")
	ErrUnknownSlot         = errors.New("value supplied for an undeclared slot")
	ErrValueType           = errors.New("value does not match the declared slot type")
	ErrBindingUnknown      = errors.New("binding unknown")
	ErrAlreadySealed       = errors.New("binding already sealed")
	ErrNotSealed           = errors.New("binding is not sealed")
	ErrIdentityUnknown     = errors.New("executable identity is not registered")
	ErrIdentityChanged     = errors.New("executable identity changed after sealing")
	ErrBadSnapshot         = errors.New("malformed argv template snapshot")
)

// SealerConfig carries the bounds on argument slots, single argument length and
// vector length. Non-positive values mean no bound.
type SealerConfig struct {
	MaxSlots        int
	MaxArgLength    int
	MaxVectorLength int
}

// ArgType is the declared type of one argument slot.
type ArgType string

// Argument slot types.
const (
	ArgText   ArgType = "text"
	ArgNumber ArgType = "number"
	ArgPath   ArgType = "path"
	ArgToken  ArgType = "token"
)

// SlotSpec is one declared argument slot.
type SlotSpec struct {
	Name string
	Type ArgType
}

// TemplateInfo is one parsed command template.
type TemplateInfo struct {
	ID      string
	Program string
	Argv    []string
	Slots   []SlotSpec
}

// Binding is one bound argument vector before sealing.
type Binding struct {
	ID         uint64
	TemplateID string
	Program    string
	Argv       []string
	Sealed     bool
}

// SealedVector is one sealed argument vector together with the executable
// identity and argument digest recorded at seal time.
type SealedVector struct {
	BindingID uint64
	Program   string
	Argv      []string
	Digest    string
	Identity  string
	SlotCount int
}

// RunPlan is the executable and argument vector handed to the caller after the
// identity check.
type RunPlan struct {
	Program string
	Argv    []string
	Digest  string
}

// SealerStats reports template, binding, sealing and execution counters.
type SealerStats struct {
	Templates int
	Bindings  int
	Sealed    int
	Executed  uint64
	Rejected  uint64
}

// templateItem is one position of a parsed template parameter sequence.
type templateItem struct {
	raw    string
	slot   string
	isSlot bool
}

// templateRecord is the internal parsed template kept by the sealer.
type templateRecord struct {
	info   TemplateInfo
	source string
	items  []templateItem
	types  map[string]ArgType
}

// bindingRecord is the internal binding state. Once sealed its vector and
// digest are treated as immutable.
type bindingRecord struct {
	id         uint64
	templateID string
	program    string
	argv       []string
	sealed     bool
	digest     string
	identity   string
	slotCount  int
}

const (
	snapshotKind    = "argv_template_sealer_snapshot"
	snapshotVersion = 1
)

// snapshotFile is the on-disk/bytes representation of the whole sealer state.
type snapshotFile struct {
	Kind       string             `json:"kind"`
	Version    int                `json:"version"`
	Config     SealerConfig       `json:"config"`
	Stats      SealerStats        `json:"stats"`
	NextID     uint64             `json:"next_binding_id"`
	Templates  []templateSnapshot `json:"templates"`
	Identities map[string]string  `json:"identities"`
	Bindings   []bindingSnapshot  `json:"bindings"`
}

type templateSnapshot struct {
	ID     string       `json:"id"`
	Source string       `json:"source"`
	Info   TemplateInfo `json:"info"`
}

type bindingSnapshot struct {
	ID         uint64   `json:"id"`
	TemplateID string   `json:"template_id"`
	Program    string   `json:"program"`
	Argv       []string `json:"argv"`
	Sealed     bool     `json:"sealed"`
	Digest     string   `json:"digest"`
	Identity   string   `json:"identity"`
	SlotCount  int      `json:"slot_count"`
}

// ArgvTemplateSealer owns parsed templates, bindings, sealed vectors and the
// executable identity registry.
type ArgvTemplateSealer struct {
	cfg        SealerConfig
	mu         sync.Mutex
	templates  map[string]*templateRecord
	bindings   map[uint64]*bindingRecord
	identities map[string]string
	nextID     uint64
	stats      SealerStats
}

// NewArgvTemplateSealer builds an empty sealer with the given bounds.
func NewArgvTemplateSealer(cfg SealerConfig) *ArgvTemplateSealer {
	return &ArgvTemplateSealer{
		cfg:        cfg,
		templates:  make(map[string]*templateRecord),
		bindings:   make(map[uint64]*bindingRecord),
		identities: make(map[string]string),
	}
}

// Config returns the bounds the sealer was built with.
func (s *ArgvTemplateSealer) Config() SealerConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// LoadTemplate parses and registers one command template.
func (s *ArgvTemplateSealer) LoadTemplate(templateID, source string) (TemplateInfo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(templateID) == "" || strings.TrimSpace(source) == "" {
		s.stats.Rejected++
		return TemplateInfo{}, ErrInvalidRequest
	}
	if _, exists := s.templates[templateID]; exists {
		s.stats.Rejected++
		return TemplateInfo{}, ErrTemplateExists
	}

	record, info, err := parseTemplate(templateID, source, s.cfg)
	if err != nil {
		s.stats.Rejected++
		return TemplateInfo{}, err
	}

	s.templates[templateID] = record
	s.stats.Templates++
	return cloneTemplateInfo(info), nil
}

// Template returns one registered template.
func (s *ArgvTemplateSealer) Template(templateID string) (TemplateInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.templates[templateID]
	if !ok {
		return TemplateInfo{}, false
	}
	return cloneTemplateInfo(record.info), true
}

// Templates returns the registered templates in ascending identifier order.
func (s *ArgvTemplateSealer) Templates() []TemplateInfo {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.templates))
	for id := range s.templates {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	result := make([]TemplateInfo, 0, len(ids))
	for _, id := range ids {
		result = append(result, cloneTemplateInfo(s.templates[id].info))
	}
	return result
}

// Bind fills every declared slot of one template and builds an argument vector.
func (s *ArgvTemplateSealer) Bind(templateID string, values map[string]string) (Binding, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	template, ok := s.templates[templateID]
	if !ok {
		s.stats.Rejected++
		return Binding{}, ErrTemplateUnknown
	}

	declared := make(map[string]struct{}, len(template.info.Slots))
	for _, slot := range template.info.Slots {
		declared[slot.Name] = struct{}{}
	}
	for key := range values {
		if _, known := declared[key]; !known {
			s.stats.Rejected++
			return Binding{}, ErrUnknownSlot
		}
	}

	for _, slot := range template.info.Slots {
		value, provided := values[slot.Name]
		if !provided {
			s.stats.Rejected++
			return Binding{}, ErrMissingSlot
		}
		if err := validateSlotValue(slot.Type, value); err != nil {
			s.stats.Rejected++
			return Binding{}, err
		}
	}

	argv := make([]string, 0, len(template.items))
	for _, item := range template.items {
		if item.isSlot {
			argv = append(argv, values[item.slot])
		} else {
			argv = append(argv, item.raw)
		}
	}

	vector := make([]string, 0, len(argv)+1)
	vector = append(vector, template.info.Program)
	vector = append(vector, argv...)
	if err := checkBudgets(s.cfg, len(template.info.Slots), vector); err != nil {
		s.stats.Rejected++
		return Binding{}, err
	}

	s.nextID++
	bindingID := s.nextID
	record := &bindingRecord{
		id:         bindingID,
		templateID: templateID,
		program:    template.info.Program,
		argv:       cloneStrings(argv),
		sealed:     false,
	}
	s.bindings[bindingID] = record
	s.stats.Bindings++

	return Binding{
		ID:         bindingID,
		TemplateID: templateID,
		Program:    template.info.Program,
		Argv:       cloneStrings(record.argv),
		Sealed:     false,
	}, nil
}

// LookupBinding returns one binding by identifier.
func (s *ArgvTemplateSealer) LookupBinding(bindingID uint64) (Binding, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.bindings[bindingID]
	if !ok {
		return Binding{}, false
	}
	return Binding{
		ID:         record.id,
		TemplateID: record.templateID,
		Program:    record.program,
		Argv:       cloneStrings(record.argv),
		Sealed:     record.sealed,
	}, true
}

// Seal records the executable identity and argument digest of one binding.
func (s *ArgvTemplateSealer) Seal(bindingID uint64) (SealedVector, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.bindings[bindingID]
	if !ok {
		s.stats.Rejected++
		return SealedVector{}, ErrBindingUnknown
	}
	if record.sealed {
		s.stats.Rejected++
		return SealedVector{}, ErrAlreadySealed
	}

	slotCount := record.slotCount
	if template, exists := s.templates[record.templateID]; exists {
		slotCount = len(template.info.Slots)
	}

	vector := make([]string, 0, len(record.argv)+1)
	vector = append(vector, record.program)
	vector = append(vector, record.argv...)
	// Budget and slot checks run in the same critical step as the seal, so a
	// failed seal never leaves a half-sealed binding behind.
	if err := checkBudgets(s.cfg, slotCount, vector); err != nil {
		s.stats.Rejected++
		return SealedVector{}, err
	}

	identity := ""
	if current, registered := s.identities[record.program]; registered {
		identity = current
	}
	digest := digestArgumentVector(record.argv)

	record.sealed = true
	record.digest = digest
	record.identity = identity
	record.slotCount = slotCount
	s.stats.Sealed++

	return SealedVector{
		BindingID: record.id,
		Program:   record.program,
		Argv:      cloneStrings(record.argv),
		Digest:    digest,
		Identity:  identity,
		SlotCount: slotCount,
	}, nil
}

// Verify checks that the executable identity still matches the sealed record.
func (s *ArgvTemplateSealer) Verify(bindingID uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.bindings[bindingID]
	if !ok {
		s.stats.Rejected++
		return ErrBindingUnknown
	}
	if !record.sealed {
		s.stats.Rejected++
		return ErrNotSealed
	}
	if err := s.checkIdentityLocked(record); err != nil {
		s.stats.Rejected++
		return err
	}
	return nil
}

// Execute returns the run plan of one sealed binding after the identity check.
func (s *ArgvTemplateSealer) Execute(bindingID uint64) (RunPlan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.bindings[bindingID]
	if !ok {
		s.stats.Rejected++
		return RunPlan{}, ErrBindingUnknown
	}
	if !record.sealed {
		s.stats.Rejected++
		return RunPlan{}, ErrNotSealed
	}
	if err := s.checkIdentityLocked(record); err != nil {
		s.stats.Rejected++
		return RunPlan{}, err
	}

	s.stats.Executed++
	return RunPlan{
		Program: record.program,
		Argv:    cloneStrings(record.argv),
		Digest:  record.digest,
	}, nil
}

// SetExecutableIdentity registers or replaces the current identity of one
// executable program.
func (s *ArgvTemplateSealer) SetExecutableIdentity(program, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(program) == "" || strings.TrimSpace(digest) == "" {
		s.stats.Rejected++
		return ErrInvalidRequest
	}
	s.identities[program] = digest
	return nil
}

// Stats reports template, binding, sealing and execution counters.
func (s *ArgvTemplateSealer) Stats() SealerStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stats
}

// Snapshot exports templates, bindings, sealed vectors, identities and
// counters.
func (s *ArgvTemplateSealer) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	envelope := snapshotFile{
		Kind:       snapshotKind,
		Version:    snapshotVersion,
		Config:     s.cfg,
		Stats:      s.stats,
		NextID:     s.nextID,
		Identities: make(map[string]string, len(s.identities)),
	}
	for program, identity := range s.identities {
		envelope.Identities[program] = identity
	}

	templateIDs := make([]string, 0, len(s.templates))
	for id := range s.templates {
		templateIDs = append(templateIDs, id)
	}
	sort.Strings(templateIDs)
	for _, id := range templateIDs {
		record := s.templates[id]
		envelope.Templates = append(envelope.Templates, templateSnapshot{
			ID:     id,
			Source: record.source,
			Info:   cloneTemplateInfo(record.info),
		})
	}

	bindingIDs := make([]uint64, 0, len(s.bindings))
	for id := range s.bindings {
		bindingIDs = append(bindingIDs, id)
	}
	sort.Slice(bindingIDs, func(i, j int) bool { return bindingIDs[i] < bindingIDs[j] })
	for _, id := range bindingIDs {
		record := s.bindings[id]
		envelope.Bindings = append(envelope.Bindings, bindingSnapshot{
			ID:         record.id,
			TemplateID: record.templateID,
			Program:    record.program,
			Argv:       cloneStrings(record.argv),
			Sealed:     record.sealed,
			Digest:     record.digest,
			Identity:   record.identity,
			SlotCount:  record.slotCount,
		})
	}

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole sealer state from a snapshot. A malformed or
// unrecognized payload leaves the existing state untouched.
func (s *ArgvTemplateSealer) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotFile
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Kind != snapshotKind || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	templates := make(map[string]*templateRecord, len(envelope.Templates))
	for _, item := range envelope.Templates {
		if item.ID == "" || item.Source == "" {
			return ErrBadSnapshot
		}
		record, _, err := parseTemplate(item.ID, item.Source, envelope.Config)
		if err != nil {
			return ErrBadSnapshot
		}
		templates[item.ID] = record
	}

	bindings := make(map[uint64]*bindingRecord, len(envelope.Bindings))
	var maxBindingID uint64
	for _, item := range envelope.Bindings {
		if item.ID == 0 {
			return ErrBadSnapshot
		}
		argv := cloneStrings(item.Argv)
		if argv == nil {
			argv = []string{}
		}
		bindings[item.ID] = &bindingRecord{
			id:         item.ID,
			templateID: item.TemplateID,
			program:    item.Program,
			argv:       argv,
			sealed:     item.Sealed,
			digest:     item.Digest,
			identity:   item.Identity,
			slotCount:  item.SlotCount,
		}
		if item.ID > maxBindingID {
			maxBindingID = item.ID
		}
	}

	identities := make(map[string]string, len(envelope.Identities))
	for program, identity := range envelope.Identities {
		identities[program] = identity
	}

	nextID := envelope.NextID
	if nextID < maxBindingID {
		nextID = maxBindingID
	}

	s.mu.Lock()
	s.cfg = envelope.Config
	s.templates = templates
	s.bindings = bindings
	s.identities = identities
	s.nextID = nextID
	s.stats = envelope.Stats
	s.mu.Unlock()
	return nil
}

// checkIdentityLocked compares the currently registered executable identity
// with the identity recorded when the binding was sealed. The caller holds
// s.mu.
func (s *ArgvTemplateSealer) checkIdentityLocked(record *bindingRecord) error {
	current, registered := s.identities[record.program]
	if !registered {
		return ErrIdentityUnknown
	}
	if current != record.identity {
		return ErrIdentityChanged
	}
	return nil
}

// parseTemplate validates and parses one template source into an internal
// record. The vector passed to budget checks is the full whitespace split
// sequence, whose first element is the executable.
func parseTemplate(templateID, source string, cfg SealerConfig) (*templateRecord, TemplateInfo, error) {
	fields := strings.Fields(source)
	if len(fields) == 0 {
		return nil, TemplateInfo{}, ErrInvalidTemplate
	}
	if err := rejectShellInterpretation(source, fields); err != nil {
		return nil, TemplateInfo{}, err
	}

	programToken := fields[0]
	if _, _, isSlot, err := parsePlaceholderToken(programToken); err != nil {
		return nil, TemplateInfo{}, ErrInvalidTemplate
	} else if isSlot {
		return nil, TemplateInfo{}, ErrInvalidTemplate
	}

	if isShellProgram(programToken) && hasInterpreterSwitch(fields[1:]) {
		return nil, TemplateInfo{}, ErrShellInterpretation
	}

	argumentTokens := fields[1:]
	items := make([]templateItem, 0, len(argumentTokens))
	slots := make([]SlotSpec, 0)
	slotTypes := make(map[string]ArgType)

	for _, token := range argumentTokens {
		name, argType, isSlot, err := parsePlaceholderToken(token)
		if err != nil {
			return nil, TemplateInfo{}, ErrInvalidTemplate
		}
		if isSlot {
			if _, duplicated := slotTypes[name]; duplicated {
				return nil, TemplateInfo{}, ErrInvalidTemplate
			}
			slotTypes[name] = argType
			slots = append(slots, SlotSpec{Name: name, Type: argType})
			items = append(items, templateItem{raw: token, slot: name, isSlot: true})
		} else {
			items = append(items, templateItem{raw: token})
		}
	}

	if err := checkBudgets(cfg, len(slots), fields); err != nil {
		return nil, TemplateInfo{}, err
	}

	info := TemplateInfo{
		ID:      templateID,
		Program: programToken,
		Argv:    cloneStrings(argumentTokens),
		Slots:   cloneSlotSpecs(slots),
	}
	record := &templateRecord{
		info:   info,
		source: source,
		items:  items,
		types:  slotTypes,
	}
	return record, cloneTemplateInfo(info), nil
}

// parsePlaceholderToken classifies one whitespace-delimited parameter token.
// A token containing brace characters must be exactly one whole-parameter
// placeholder; plain tokens without braces are fixed arguments.
func parsePlaceholderToken(token string) (name string, argType ArgType, isSlot bool, err error) {
	if !strings.ContainsAny(token, "{}") {
		return "", "", false, nil
	}
	if len(token) < 2 || token[0] != '{' || token[len(token)-1] != '}' {
		return "", "", false, ErrInvalidTemplate
	}

	content := token[1 : len(token)-1]
	namePart, typePart, hasType := strings.Cut(content, ":")
	if namePart == "" || !validSlotName(namePart) {
		return "", "", false, ErrInvalidTemplate
	}

	argType = ArgText
	if hasType {
		switch ArgType(typePart) {
		case ArgText, ArgNumber, ArgPath, ArgToken:
			argType = ArgType(typePart)
		default:
			return "", "", false, ErrInvalidTemplate
		}
	}
	return namePart, argType, true, nil
}

// validSlotName reports whether name consists only of ASCII letters, digits
// and underscores.
func validSlotName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '_' ||
			(c >= '0' && c <= '9') ||
			(c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') {
			continue
		}
		return false
	}
	return true
}

// validateSlotValue checks a bound value against its declared slot type.
func validateSlotValue(argType ArgType, value string) error {
	switch argType {
	case ArgNumber:
		if value == "" {
			return ErrValueType
		}
		for i := 0; i < len(value); i++ {
			if value[i] < '0' || value[i] > '9' {
				return ErrValueType
			}
		}
	case ArgPath:
		for _, segment := range strings.Split(value, "/") {
			if segment == ".." {
				return ErrValueType
			}
		}
	case ArgToken:
		for i := 0; i < len(value); i++ {
			c := value[i]
			if c == '-' || c == '_' || c == '.' ||
				(c >= '0' && c <= '9') ||
				(c >= 'a' && c <= 'z') ||
				(c >= 'A' && c <= 'Z') {
				continue
			}
			return ErrValueType
		}
	case ArgText:
	default:
		return ErrValueType
	}
	return nil
}

// checkBudgets enforces the slot count, single-argument length and total
// vector length caps. Non-positive limits mean unbounded.
func checkBudgets(cfg SealerConfig, slotCount int, vector []string) error {
	if cfg.MaxSlots > 0 && slotCount > cfg.MaxSlots {
		return ErrSlotBudget
	}
	if cfg.MaxArgLength > 0 {
		for _, argument := range vector {
			if len(argument) > cfg.MaxArgLength {
				return ErrArgLength
			}
		}
	}
	if cfg.MaxVectorLength > 0 {
		total := 0
		for _, argument := range vector {
			total += len(argument)
		}
		if total > cfg.MaxVectorLength {
			return ErrVectorLength
		}
	}
	return nil
}

// rejectShellInterpretation rejects shell metacharacters and line breaks that
// appear outside placeholder spans, plus command substitution starters.
func rejectShellInterpretation(source string, tokens []string) error {
	if strings.ContainsAny(source, "\n\r") {
		return ErrShellInterpretation
	}
	for _, token := range tokens {
		if tokenContainsShellMetaOutsideSlots(token) {
			return ErrShellInterpretation
		}
	}
	return nil
}

// tokenContainsShellMetaOutsideSlots scans one parameter token while ignoring
// characters inside a balanced placeholder brace span.
func tokenContainsShellMetaOutsideSlots(token string) bool {
	braceDepth := 0
	for i := 0; i < len(token); i++ {
		c := token[i]
		switch c {
		case '{':
			braceDepth++
			continue
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
			continue
		}
		if braceDepth != 0 {
			continue
		}
		switch c {
		case ';', '|', '&', '`':
			return true
		case '$':
			if i+1 < len(token) && token[i+1] == '(' {
				return true
			}
		}
	}
	return false
}

// shellProgramBases lists executable base names that are shells.
var shellProgramBases = map[string]struct{}{
	"sh":      {},
	"bash":    {},
	"dash":    {},
	"zsh":     {},
	"ksh":     {},
	"mksh":    {},
	"ash":     {},
	"lksh":    {},
	"yash":    {},
	"csh":     {},
	"tcsh":    {},
	"fish":    {},
	"busybox": {},
}

// isShellProgram reports whether the executable token names a shell.
func isShellProgram(program string) bool {
	base := program
	if slash := strings.LastIndexByte(program, '/'); slash >= 0 {
		base = program[slash+1:]
	}
	_, ok := shellProgramBases[base]
	return ok
}

// hasInterpreterSwitch reports whether a fixed parameter carries the shell
// command switch (-c).
func hasInterpreterSwitch(arguments []string) bool {
	for _, argument := range arguments {
		if argument == "-c" {
			return true
		}
	}
	return false
}

// digestArgumentVector returns the deterministic 64-character lowercase
// hexadecimal SHA-256 digest of an argument vector. Length framing keeps the
// encoding unambiguous for arbitrary element contents.
func digestArgumentVector(argv []string) string {
	hasher := sha256.New()
	var lengthPrefix [8]byte
	for _, argument := range argv {
		binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(argument)))
		hasher.Write(lengthPrefix[:])
		hasher.Write([]byte(argument))
	}
	binary.BigEndian.PutUint64(lengthPrefix[:], uint64(len(argv)))
	hasher.Write(lengthPrefix[:])
	return hex.EncodeToString(hasher.Sum(nil))
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	cloned := make([]string, len(values))
	copy(cloned, values)
	return cloned
}

func cloneSlotSpecs(slots []SlotSpec) []SlotSpec {
	if slots == nil {
		return nil
	}
	cloned := make([]SlotSpec, len(slots))
	copy(cloned, slots)
	return cloned
}

func cloneTemplateInfo(info TemplateInfo) TemplateInfo {
	info.Argv = cloneStrings(info.Argv)
	info.Slots = cloneSlotSpecs(info.Slots)
	return info
}
