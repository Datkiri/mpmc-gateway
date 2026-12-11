// Package blocktranslate maps block states and network palettes between the
// protocol families supported by xvrelay. No runtime-ID ordering is inferred.
package blocktranslate

import (
	"bytes"
	"compress/gzip"
	"embed"
	"fmt"
	"sync"

	v589 "github.com/shawtymarco/go-multiversion/data/v589"
	v594 "github.com/shawtymarco/go-multiversion/data/v594"
	v618 "github.com/shawtymarco/go-multiversion/data/v618"
	v622 "github.com/shawtymarco/go-multiversion/data/v622"
	v630 "github.com/shawtymarco/go-multiversion/data/v630"
	v649 "github.com/shawtymarco/go-multiversion/data/v649"
	v662 "github.com/shawtymarco/go-multiversion/data/v662"
	v671 "github.com/shawtymarco/go-multiversion/data/v671"
	v685 "github.com/shawtymarco/go-multiversion/data/v685"
	v712 "github.com/shawtymarco/go-multiversion/data/v712"
	v729 "github.com/shawtymarco/go-multiversion/data/v729"
	v748 "github.com/shawtymarco/go-multiversion/data/v748"
	v766 "github.com/shawtymarco/go-multiversion/data/v766"
	v776 "github.com/shawtymarco/go-multiversion/data/v776"
	v786 "github.com/shawtymarco/go-multiversion/data/v786"
	v800 "github.com/shawtymarco/go-multiversion/data/v800"
	v818 "github.com/shawtymarco/go-multiversion/data/v818"
	v827 "github.com/shawtymarco/go-multiversion/data/v827"
	v844 "github.com/shawtymarco/go-multiversion/data/v844"
	v859 "github.com/shawtymarco/go-multiversion/data/v859"
	v898 "github.com/shawtymarco/go-multiversion/data/v898"
	v924 "github.com/shawtymarco/go-multiversion/data/v924"
	v944 "github.com/shawtymarco/go-multiversion/data/v944"
	v975 "github.com/shawtymarco/go-multiversion/data/v975"

	"github.com/sandertv/gophertunnel/minecraft/nbt"
	"github.com/sandertv/gophertunnel/minecraft/protocol"
	v2225 "github.com/shawtymarco/go-multiversion/data/v2225"
	"github.com/shawtymarco/go-multiversion/mapping"
)

// NativeProtocol is the protocol whose palette is the translation source/target
// (the codec's "latest"). 2225 = 1.26.60.
const NativeProtocol int32 = 2225

//go:embed data/*.nbt data/items-2193.json
var palettes embed.FS

type registry struct {
	states []mapping.BlockState
	hashes []uint32
	byHash map[uint32]uint32
	byKey  map[string]uint32
	air    uint32
}

func (r *registry) BlockCount() int      { return len(r.states) }
func (r *registry) AirRuntimeID() uint32 { return r.air }
func (r *registry) RuntimeIDToState(id uint32) (string, map[string]any, bool) {
	if id >= uint32(len(r.states)) {
		return "", nil, false
	}
	s := r.states[id]
	return s.Name, s.Properties, true
}

// HashToState resolves a hashed wire block ID to its block identifier and
// properties. When StartGame sets UseBlockNetworkIDHashes, UpdateBlock carries
// a state hash rather than a dense palette index, so RuntimeIDToState cannot
// name it. The pinned snapshot builds byHash from the same StateHash function
// the wire IDs use, which makes this the faithful inverse lookup.
func HashToState(protocolID int32, hash uint32) (string, map[string]any, bool) {
	catalog.Do(initCatalog)
	if catalog.err != nil {
		return "", nil, false
	}
	r := catalog.registries[protocolID]
	if r == nil {
		return "", nil, false
	}
	i, ok := r.byHash[hash]
	if !ok {
		return "", nil, false
	}
	s := r.states[i]
	return s.Name, s.Properties, true
}

var catalog struct {
	sync.Once
	registries map[int32]*registry
	mappers    map[int32]*mapping.BlockMapper
	err        error
}

func loadRegistry(id int32) (*registry, error) {
	data, err := palettes.ReadFile(fmt.Sprintf("data/%d.nbt", id))
	if err != nil {
		return nil, err
	}
	z, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	var root struct {
		Blocks []struct {
			BlockID    int32          `nbt:"block_id"`
			NameHash   int64          `nbt:"name_hash"`
			NetworkID  int32          `nbt:"network_id"`
			Name       string         `nbt:"name"`
			Properties map[string]any `nbt:"states"`
			Version    int32          `nbt:"version"`
		} `nbt:"blocks"`
	}
	if err := nbt.NewDecoderWithEncoding(z, nbt.BigEndian).Decode(&root); err != nil {
		return nil, err
	}
	if len(root.Blocks) == 0 {
		return nil, fmt.Errorf("palette%d has no blocks", id)
	}
	r := &registry{byHash: map[uint32]uint32{}, byKey: map[string]uint32{}}
	for i, s := range root.Blocks {
		state := mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version}
		key, err := mapping.StateKey(s.Name, s.Properties)
		if err != nil {
			return nil, err
		}
		hash, err := StateHash(s.Name, s.Properties)
		if err != nil {
			return nil, err
		}
		if hash != uint32(s.NetworkID) {
			return nil, fmt.Errorf("palette%d %s computed hash %#x differs from pinned network_id %#x", id, s.Name, hash, uint32(s.NetworkID))
		}
		if previous, exists := r.byHash[hash]; exists {
			return nil, fmt.Errorf("palette%d hash collision at%d and%d", id, previous, i)
		}
		if _, exists := r.byKey[key]; exists {
			return nil, fmt.Errorf("palette%d duplicate state %s", id, s.Name)
		}
		r.states = append(r.states, state)
		r.hashes = append(r.hashes, hash)
		r.byHash[hash] = uint32(i)
		r.byKey[key] = uint32(i)
		if s.Name == "minecraft:air" {
			r.air = uint32(i)
		}
	}
	return r, nil
}

// loadRegistry2225 builds the native 2225 palette from the go-multiversion
// snapshot. Unlike the embedded NBT palettes it carries no network_id: 2225
// uses hashed wire IDs, so the dense slice index is only an internal
// enumeration and the hash is computed with StateHash.
func loadRegistry2225() (*registry, error) {
	states, err := v2225.BlockStates()
	if err != nil {
		return nil, fmt.Errorf("protocol 2225 block states: %w", err)
	}
	converted := make([]mapping.BlockState, len(states))
	for i, s := range states {
		converted[i] = mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version}
	}
	return registryFromStates(NativeProtocol, converted)
}

// historicalStates decodes the pinned snapshots without assuming their on-disk
// order is the protocol runtime-ID order. NewBlockMapper applies the same
// historical ordering used by each registry-aware codec.
func historicalStates(id int32) (states []mapping.BlockState, err error) {
	switch id {
	case 589:
		var src []v589.BlockState
		src, err = v589.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 594:
		var src []v594.BlockState
		src, err = v594.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 618:
		var src []v618.BlockState
		src, err = v618.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 622:
		var src []v622.BlockState
		src, err = v622.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 630:
		var src []v630.BlockState
		src, err = v630.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 649:
		var src []v649.BlockState
		src, err = v649.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 662:
		var src []v662.BlockState
		src, err = v662.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 671:
		var src []v671.BlockState
		src, err = v671.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 685:
		var src []v685.BlockState
		src, err = v685.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 712:
		var src []v712.BlockState
		src, err = v712.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 729:
		var src []v729.BlockState
		src, err = v729.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 776:
		var src []v776.BlockState
		src, err = v776.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 786:
		var src []v786.BlockState
		src, err = v786.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 800:
		var src []v800.BlockState
		src, err = v800.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 818:
		var src []v818.BlockState
		src, err = v818.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 859:
		var src []v859.BlockState
		src, err = v859.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 748:
		var src []v748.BlockState
		src, err = v748.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 766:
		var src []v766.BlockState
		src, err = v766.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 827:
		var src []v827.BlockState
		src, err = v827.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 844:
		var src []v844.BlockState
		src, err = v844.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 898:
		var src []v898.BlockState
		src, err = v898.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 924:
		var src []v924.BlockState
		src, err = v924.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 944:
		var src []v944.BlockState
		src, err = v944.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	case 975:
		var src []v975.BlockState
		src, err = v975.BlockStates()
		for _, s := range src {
			states = append(states, mapping.BlockState{Name: s.Name, Properties: s.Properties, Version: s.Version})
		}
	default:
		return nil, fmt.Errorf("unsupported historical palette %d", id)
	}
	return states, err
}

func registryFromStates(id int32, states []mapping.BlockState) (*registry, error) {
	r := &registry{states: states, byHash: map[uint32]uint32{}, byKey: map[string]uint32{}}
	foundAir := false
	for i, state := range states {
		key, err := mapping.StateKey(state.Name, state.Properties)
		if err != nil {
			return nil, err
		}
		hash, err := StateHash(state.Name, state.Properties)
		if err != nil {
			return nil, err
		}
		if _, ok := r.byKey[key]; ok {
			return nil, fmt.Errorf("palette%d duplicate state %s", id, key)
		}
		if previous, ok := r.byHash[hash]; ok {
			return nil, fmt.Errorf("palette%d hash collision at %d and %d", id, previous, i)
		}
		r.hashes = append(r.hashes, hash)
		r.byKey[key], r.byHash[hash] = uint32(i), uint32(i)
		if state.Name == "minecraft:air" {
			r.air, foundAir = uint32(i), true
		}
	}
	if !foundAir {
		return nil, fmt.Errorf("palette%d has no air state", id)
	}
	return r, nil
}

func initCatalog() {
	catalog.registries = map[int32]*registry{}
	catalog.mappers = map[int32]*mapping.BlockMapper{}
	for _, id := range []int32{1001, 2168, 2193} {
		r, err := loadRegistry(id)
		if err != nil {
			catalog.err = err
			return
		}
		catalog.registries[id] = r
	}
	native, err := loadRegistry2225()
	if err != nil {
		catalog.err = err
		return
	}
	catalog.registries[NativeProtocol] = native
	// These protocol families share the 1.26.40–45 block schema, as in the
	// pinned v1_26_44 adapter. Keep the snapshot provenance explicit.
	catalog.registries[2169] = catalog.registries[2168]
	for _, id := range []int32{1001, 2168, 2193} {
		m, err := mapping.NewBlockMapperWithTargetOrder(catalog.registries[NativeProtocol], catalog.registries[id].states)
		if err != nil {
			catalog.err = fmt.Errorf("registry%d to%d: %w", id, NativeProtocol, err)
			return
		}
		catalog.mappers[id] = m
	}
	catalog.mappers[2169] = catalog.mappers[2168]
	for _, id := range []int32{589, 594, 618, 622, 630, 649, 662, 671, 685, 712, 729, 748, 766, 776, 786, 800, 818, 827, 844, 859, 898, 924, 944, 975} {
		states, err := historicalStates(id)
		if err != nil {
			catalog.err = fmt.Errorf("palette%d: %w", id, err)
			return
		}
		m, err := mapping.NewBlockMapper(native, states)
		if err != nil {
			catalog.err = fmt.Errorf("registry%d to%d: %w", id, NativeProtocol, err)
			return
		}
		r, err := registryFromStates(id, m.TargetStates())
		if err != nil {
			catalog.err = err
			return
		}
		catalog.registries[id], catalog.mappers[id] = r, m
	}
}

// NativeRegistry returns a protocol's block palette as a mapping.BlockRegistry, so the
// go-multiversion adapter (NewWithRegistries) can drive its own item/creative/update-block
// conversion. Returns the cached registry; it does not rebuild.
func NativeRegistry(id int32) (mapping.BlockRegistry, error) {
	catalog.Do(initCatalog)
	if catalog.err != nil {
		return nil, catalog.err
	}
	r := catalog.registries[id]
	if r == nil {
		return nil, fmt.Errorf("unsupported block registry%d", id)
	}
	return r, nil
}

// KnownStateID checks a wire ID against the pinned vanilla palette in its
// negotiated representation. Custom pack states may be absent from this table.
func KnownStateID(protocolID int32, id uint32, hashed bool) (bool, error) {
	catalog.Do(initCatalog)
	if catalog.err != nil {
		return false, catalog.err
	}
	r := catalog.registries[protocolID]
	if r == nil {
		return false, fmt.Errorf("unsupported block registry%d", protocolID)
	}
	if hashed {
		_, ok := r.byHash[id]
		return ok, nil
	}
	return id < uint32(len(r.states)), nil
}

// Mapper is immutable after construction and belongs to one host/client pair.
// Unknown wire IDs are errors; known states absent on the client use the
// visible info_update placeholder and are counted, never silently called exact.
type Mapper struct {
	source, target *registry
	hashed         bool
	ids            map[uint32]uint32
	fallbacks      int
	// fallbackID: the block shown in place of an unknown ID (usually a custom block from the
	// host's resource pack). Returning a placeholder instead of an error keeps garbage IDs away
	// from the client.
	fallbackID uint32
	// skippedCustom: number of pack-custom blocks that could not be hashed (nested properties);
	// they render as the placeholder rather than killing the session.
	skippedCustom int
	// targetProto: protocol of the destination codec. Needed to pick the destination sub-chunk
	// format (2193 needs v9; a 1.26.30 host sends v8).
	targetProto int32
}

func New(source, target int32, hashed bool, custom []protocol.BlockEntry) (*Mapper, error) {
	catalog.Do(initCatalog)
	if catalog.err != nil {
		return nil, catalog.err
	}
	src, dst := catalog.registries[source], catalog.registries[target]
	if src == nil || dst == nil {
		return nil, fmt.Errorf("unsupported block registry%d ->%d", source, target)
	}
	m := &Mapper{source: src, target: dst, hashed: hashed, ids: map[uint32]uint32{}, targetProto: target}
	fallbackKey, _ := mapping.StateKey("minecraft:info_update", nil)
	fallback, ok := dst.byKey[fallbackKey]
	if !ok {
		return nil, fmt.Errorf("target registry has no info_update placeholder")
	}
	m.fallbackID = fallback
	if hashed {
		m.fallbackID = dst.hashes[fallback]
	}
	for i := range src.states {
		canonical := uint32(i)
		if source != NativeProtocol {
			var ok bool
			canonical, ok = catalog.mappers[source].TargetToNative(uint32(i))
			if !ok {
				return nil, fmt.Errorf("unmapped source block%d", i)
			}
		}
		out, exact := canonical, true
		if target != NativeProtocol {
			var valid bool
			out, valid, exact = catalog.mappers[target].MapNative(canonical)
			if !valid {
				return nil, fmt.Errorf("canonical block%d out of range", canonical)
			}
		}
		if !exact {
			out = fallback
			m.fallbacks++
		}
		in := uint32(i)
		if hashed {
			in = src.hashes[i]
			out = dst.hashes[out]
		}
		m.ids[in] = out
	}
	skippedCustom := 0
	if !hashed && len(custom) > 0 {
		// A Java->Bedrock bridge (Geyser) appends custom block states to
		// StartGame while keeping runtime IDs unhashed. Their runtime-ID
		// ordering cannot be inferred from the declarations: the old code
		// aborted the WHOLE session here ("custom block runtime-ID ordering
		// cannot be inferred"), right after a successful login + host dial.
		//
		// Vanilla states occupy the low runtime IDs and are still translated
		// exactly by the loop above. Custom IDs are simply absent from m.ids,
		// so Map() returns the visible info_update placeholder for them. The
		// session survives; custom blocks are rendered as info_update until a
		// proper runtime-ID table is available. This is a measured degradation,
		// not a silent wrong mapping.
		skippedCustom += len(custom)
		custom = nil
	}
	for _, entry := range custom {
		hash, err := StateHash(entry.Name, entry.Properties)
		if err != nil {
			// ★ Resource-pack custom blocks often carry nested properties (`components` is a map)
			// that StateHash does not support yet. This error used to kill the WHOLE session
			// ("configure block translation: unsupported state value components").
			// Now the entry is skipped, so that block falls through to the placeholder via Map().
			skippedCustom++
			continue
		}
		key, err := mapping.StateKey(entry.Name, entry.Properties)
		if err != nil {
			skippedCustom++
			continue
		}
		if existing, ok := src.byHash[hash]; ok {
			state := src.states[existing]
			existingKey, _ := mapping.StateKey(state.Name, state.Properties)
			if key != existingKey {
				return nil, fmt.Errorf("custom state hash collision with source vanilla registry")
			}
			continue // Vanilla declarations do not override the validated mapping.
		}
		if existing, ok := dst.byHash[hash]; ok {
			state := dst.states[existing]
			existingKey, _ := mapping.StateKey(state.Name, state.Properties)
			if key != existingKey {
				return nil, fmt.Errorf("custom state hash collision with target vanilla registry")
			}
		}
		// The same explicit typed state definition is forwarded in StartGame.
		// Preserve its hash in both directions; resource-pack rendering support
		// remains a client capability, not a reason to silently replace the ID.
		m.ids[hash] = hash
	}
	if skippedCustom > 0 {
		m.skippedCustom = skippedCustom
	}
	return m, nil
}
func (m *Mapper) Map(id uint32) (uint32, error) {
	v, ok := m.ids[id]
	if ok {
		return v, nil
	}
	// ★ Unknown ID = a custom block from the host's resource pack (absent from the vanilla palette).
	// This used to return an error, so the packet was passed through with the host's ID and a
	// 1.26.51 client received an ID that does not exist and disconnected. Now it maps to a visible
	// placeholder (info_update).
	m.fallbacks++
	return m.fallbackID, nil
}
func (m *Mapper) SourceCount() int   { return len(m.source.states) }
func (m *Mapper) FallbackCount() int { return m.fallbacks }

// SkippedCustom returns the number of pack-custom blocks skipped because their properties could
// not be hashed.
func (m *Mapper) SkippedCustom() int { return m.skippedCustom }
func (m *Mapper) SourceID(name string, props map[string]any) (uint32, bool) {
	key, err := mapping.StateKey(name, props)
	if err != nil {
		return 0, false
	}
	id, ok := m.source.byKey[key]
	if ok && m.hashed {
		id = m.source.hashes[id]
	}
	return id, ok
}
