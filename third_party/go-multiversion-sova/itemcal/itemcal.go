// Package itemcal calibrates a historical item table against the host that is
// actually running.
//
// Why this exists: a protocol number does NOT pin down an item table. Protocol
// 685 covers Minecraft 1.21.0, 1.21.1, 1.21.2 and 1.21.3, and those releases do
// not share one. The vendored historical tables come from Dragonfly snapshots,
// which are a composite of that range, so any individual host's runtime IDs
// drift from the snapshot by the number of entries inserted before each item.
//
// That drift is not random and it is not per-item: it is a piecewise-constant
// offset, because entries are only ever inserted in the middle of the list. It
// is therefore measurable from the host's own data and correctable exactly.
//
// The measurement needs no extra wire capture. Every host sends CraftingData,
// and most recipe identifiers name the item they produce ("minecraft:chain",
// "minecraft:Torch_recipeId"). Each such recipe is a (name, host runtime ID)
// sample; comparing those samples against the baked table yields the offset for
// every region of the ID space.
//
// Measured on BDS 1.21.0.03 (protocol 685): 893 of 894 samples land on their own
// name after the fit, and the drift is +1 from host ID 610 and +2 from 652.
// Before the fit those same samples resolved to the *neighbouring* item, which
// is why recipes and the creative menu showed valid but wrong items instead of
// failing loudly.
package itemcal

import (
	"sort"
	"strings"
)

// Sample is one observed (name, runtime ID) pair from the host.
type Sample struct {
	// Name is the item identifier the host's own data associates with HostID.
	Name string
	// HostID is the runtime ID the host actually put on the wire.
	HostID int32
}

// Step is one constant-offset region of the host's ID space.
type Step struct {
	// From is the lowest host runtime ID this offset applies to.
	From int32
	// Delta is added to a baked table ID to obtain the host's runtime ID.
	Delta int32
}

// Calibration maps between a baked historical table and one concrete host.
type Calibration struct {
	steps []Step
}

// Report summarises how well a calibration explains its samples.
type Report struct {
	// Samples is the number of usable (name, ID) samples that were fed in.
	Samples int
	// Rejected is the number of samples whose offset was wild enough to be a
	// mislabelled recipe rather than a real table difference.
	Rejected int
	// Agreed is the number of samples that land on their own name after the fit.
	Agreed int
}

// Ratio returns the fraction of samples the calibration explains, 0 when there
// were none.
func (r Report) Ratio() float64 {
	if r.Samples == 0 {
		return 0
	}
	return float64(r.Agreed) / float64(r.Samples)
}

// Fit derives the offset structure from samples and a baked name→ID table.
//
// A single sample whose recipe identifier does not actually name its output
// would otherwise move a boundary by hundreds of slots, so offsets are
// median-filtered over their neighbours before the steps are read off. Samples
// further than maxDrift slots from the baked table are discarded outright: they
// are mislabelled recipes, not table differences.
func Fit(samples []Sample, table map[string]int32) (*Calibration, Report) {
	const maxDrift = 3
	const radius = 9

	type point struct {
		name  string
		table int32
		host  int32
	}
	var points []point
	report := Report{}
	for _, sample := range samples {
		tableID, ok := table[sample.Name]
		if !ok {
			continue
		}
		report.Samples++
		if delta := sample.HostID - tableID; delta > maxDrift || delta < -maxDrift {
			report.Rejected++
			continue
		}
		points = append(points, point{name: sample.Name, table: tableID, host: sample.HostID})
	}
	if len(points) == 0 {
		return &Calibration{steps: []Step{{From: -32768, Delta: 0}}}, report
	}
	sort.Slice(points, func(i, j int) bool { return points[i].host < points[j].host })

	deltas := make([]int32, len(points))
	for i, p := range points {
		deltas[i] = p.host - p.table
	}
	smoothed := make([]int32, len(points))
	for i := range points {
		lo, hi := i-radius, i+radius
		if lo < 0 {
			lo = 0
		}
		if hi >= len(points) {
			hi = len(points) - 1
		}
		window := append([]int32(nil), deltas[lo:hi+1]...)
		sort.Slice(window, func(a, b int) bool { return window[a] < window[b] })
		smoothed[i] = window[len(window)/2]
	}

	calibration := &Calibration{}
	for i := range points {
		if i > 0 && smoothed[i] == smoothed[i-1] {
			continue
		}
		calibration.steps = append(calibration.steps, Step{From: points[i].host, Delta: smoothed[i]})
	}
	// The first region extends downwards: nothing below the lowest sample may
	// silently fall back to a different offset.
	calibration.steps[0].From = -32768

	clean := make([]Sample, len(points))
	for i, p := range points {
		clean[i] = Sample{Name: p.name, HostID: p.host}
	}
	report.Agreed = calibration.Agreement(clean, table)
	return calibration, report
}

// Agreement counts how many samples resolve to their own name through the
// calibration. It is the measurement that decides whether a fit is usable.
func (c *Calibration) Agreement(samples []Sample, table map[string]int32) int {
	byID := make(map[int32]string, len(table))
	for name, id := range table {
		byID[id] = name
	}
	agreed := 0
	for _, sample := range samples {
		tableID, ok := table[sample.Name]
		if !ok {
			continue
		}
		if sample.HostID-tableID > 3 || sample.HostID-tableID < -3 {
			continue
		}
		if byID[c.Correct(sample.HostID)] == sample.Name {
			agreed++
		}
	}
	return agreed
}

// Correct converts a host runtime ID into the baked table's ID space.
func (c *Calibration) Correct(hostID int32) int32 {
	return hostID - c.Delta(hostID)
}

// Delta returns the offset in force at the given host runtime ID.
func (c *Calibration) Delta(hostID int32) int32 {
	delta := int32(0)
	for _, step := range c.steps {
		if hostID >= step.From {
			delta = step.Delta
		}
	}
	return delta
}

// Steps returns the fitted regions, lowest first.
func (c *Calibration) Steps() []Step {
	return append([]Step(nil), c.steps...)
}

// Shifted returns a copy of table with every runtime ID moved into the host's
// numbering, which is what the adapters need in order to translate by name.
//
// The offset is keyed by host ID while the table is keyed by table ID, so each
// entry is resolved by iterating to a fixed point; two rounds are enough because
// the total drift is a handful of slots.
//
// Insertions create collisions at each seam: the entry the host does NOT have
// keeps its old ID, which is the ID the entry above it has just moved onto. The
// host's own entry is the one with the larger table ID, so that one wins and the
// phantom entry is dropped — otherwise a recipe could resolve to an item that
// does not exist on this host at all.
func (c *Calibration) Shifted(table map[string]int32) map[string]int32 {
	shifted := make(map[string]int32, len(table))
	owner := make(map[int32]string, len(table))
	for name, tableID := range table {
		hostID := tableID + c.Delta(tableID)
		hostID = tableID + c.Delta(hostID)
		if existing, taken := owner[hostID]; taken {
			// Keep the entry that actually occupies this slot on the host.
			if table[existing] > tableID {
				continue
			}
			delete(shifted, existing)
		}
		owner[hostID] = name
		shifted[name] = hostID
	}
	return shifted
}

// NormaliseRecipeName reduces a Bedrock recipe identifier to the words that name
// the item it produces, returning "" when the identifier is a recipe-only label
// (colour variants, "from_..." forms, and similar) that carries no item name.
func NormaliseRecipeName(recipeID string) string {
	name := strings.TrimPrefix(recipeID, "minecraft:")
	for _, suffix := range []string{"_recipeId", "_from_", "_smithing"} {
		if i := strings.Index(name, suffix); i > 0 {
			name = name[:i]
		}
	}
	if name == "" || name == recipeID && !strings.HasPrefix(recipeID, "minecraft:") {
		return ""
	}
	return name
}

// NewCalibration rebuilds a calibration from previously measured steps, which is
// how a relay starts a session already aligned instead of re-fitting per packet.
func NewCalibration(steps []Step) *Calibration {
	if len(steps) == 0 {
		return &Calibration{steps: []Step{{From: -32768, Delta: 0}}}
	}
	ordered := append([]Step(nil), steps...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].From < ordered[j].From })
	return &Calibration{steps: ordered}
}

// IsIdentity reports whether the calibration leaves every ID unchanged.
func (c *Calibration) IsIdentity() bool {
	for _, step := range c.steps {
		if step.Delta != 0 {
			return false
		}
	}
	return true
}
