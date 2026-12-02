package v1_21_0

import (
	"log/slog"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
	"github.com/shawtymarco/go-multiversion/itemcal"
	"github.com/shawtymarco/go-multiversion/mapping"
)

// ItemCalibrationSteps returns the offsets currently applied to the historical
// item table, so a caller can persist them and start the next session already
// aligned.
//
// Persistence matters for more than speed: recipe INGREDIENTS are turned into
// names by the wire reader, which runs BEFORE ConvertToLatest and therefore
// before a fit can happen. A session that starts uncalibrated names its
// ingredients with the vendored table — one item off in the drifted regions —
// while its recipe RESULTS are already correct. Loading the steps up front makes
// both halves right from the first packet.
func (p Protocol) ItemCalibrationSteps() []itemcal.Step {
	if p.runtime == nil {
		return nil
	}
	p.runtime.itemsMu.RLock()
	defer p.runtime.itemsMu.RUnlock()
	return append([]itemcal.Step(nil), p.runtime.calibration...)
}

// ApplyItemCalibration installs previously measured offsets.
func (p Protocol) ApplyItemCalibration(steps []itemcal.Step) error {
	if p.runtime == nil {
		return nil
	}
	calibration := itemcal.NewCalibration(steps)
	if calibration.IsIdentity() {
		return nil
	}
	if err := p.runtime.recalibrate(calibration.Shifted(p.runtime.itemTable())); err != nil {
		return err
	}
	p.runtime.setCalibration(calibration.Steps())
	slog.Info("xvrelay: historical item table calibrated from disk",
		"protocol", ID, "steps", calibration.Steps())
	return nil
}

// SetItemCalibrationObserver registers a callback invoked once, right after a
// successful fit, so the caller can store the result.
func (p Protocol) SetItemCalibrationObserver(fn func([]itemcal.Step)) {
	if p.runtime == nil {
		return
	}
	p.runtime.itemsMu.Lock()
	p.runtime.onCalibrated = fn
	p.runtime.itemsMu.Unlock()
}

// adoptHostItems takes the item table the host declared in its own StartGame.
//
// ★ This is the exact answer and it costs nothing. StartGame at 685 carries a
// (name, runtimeID, componentBased) triple per item (packets_start_game.go:97),
// i.e. the running host's real numbering, so no fitting and no drift modelling
// is needed. The reader used to drop that list on the floor, which is what left
// the vendored composite table in charge.
//
// The list is only trusted when it covers most of the vendored table: a partial
// list would silently delete items, which is worse than the drift it fixes. When
// it is not dense enough we fall through to the recipe fit in
// calibrateFromCraftingData.
func (data *runtimeData) adoptHostItems(items []protocol.ItemEntry) {
	if data == nil || len(items) == 0 {
		return
	}
	data.itemsMu.RLock()
	done := data.calibration != nil
	data.itemsMu.RUnlock()
	if done {
		return
	}

	table := data.itemTable()
	adopted := make(map[string]int32, len(items))
	unknown, agree, differ := 0, 0, 0
	for _, item := range items {
		if item.Name == "" {
			continue
		}
		vendored, known := table[item.Name]
		if !known {
			unknown++
			continue
		}
		if vendored == int32(item.RuntimeID) {
			agree++
		} else {
			differ++
		}
		adopted[item.Name] = int32(item.RuntimeID)
	}
	if len(adopted) == 0 {
		return
	}
	// A table that agrees with the vendored one everywhere is not worth adopting:
	// it would only risk a rebuild for no gain.
	if differ == 0 {
		slog.Info("xvrelay: host StartGame item table matches the vendored one",
			"protocol", ID, "hostItems", len(items), "matched", agree)
		data.setCalibration([]itemcal.Step{})
		return
	}
	if len(adopted)*10 < len(table)*9 {
		slog.Warn("xvrelay: host StartGame item table is too sparse to adopt",
			"protocol", ID, "hostItems", len(items), "matched", len(adopted), "vendored", len(table))
		return
	}

	targetItems := make(map[string]mapping.TargetItem, len(adopted))
	for name, runtimeID := range adopted {
		targetItems[name] = mapping.TargetItem{RuntimeID: runtimeID}
	}
	data.itemsMu.Lock()
	data.targetItems = targetItems
	// Force a rebuild from the adopted table; the mapper is created lazily on the
	// first conversion, which is always after StartGame has been read.
	if len(data.nativeItems) != 0 {
		if created, err := mapping.NewItemMapperAllowingTargetOnly(data.nativeItems, targetItems, resolveTargetItemName); err == nil {
			data.items = created
		} else {
			slog.Warn("xvrelay: host item table could not be applied", "protocol", ID, "error", err)
			data.items = nil
		}
	} else {
		data.items = nil
	}
	data.calibration = []itemcal.Step{}
	data.itemsMu.Unlock()

	slog.Info("xvrelay: ★ adopted the host's StartGame item table",
		"protocol", ID, "hostItems", len(items), "matched", len(adopted),
		"differ", differ, "unknown", unknown, "dropped", len(table)-len(adopted))
}

// calibrateFromCraftingData aligns the historical item table with the host that
// is actually running, using the host's own recipes as samples.
//
// ★ Why this exists (measured 2026-11-26 against BDS 1.21.0.03, protocol 685):
// a protocol number does NOT pin down an item table. Protocol 685 covers 1.21.0,
// 1.21.1, 1.21.2 and 1.21.3, and the vendored Dragonfly snapshot is a composite
// of that range. On this host the snapshot is one entry too high from runtime ID
// 610 and two too high from 652, so every recipe result and every creative entry
// above those points resolved to a VALID BUT WRONG item — "stick" showed as
// "golden_pickaxe", "chain" as "warped_fungus_on_a_stick". Nothing failed loudly,
// which is why it survived so long.
//
// The drift is piecewise constant because entries are only ever inserted in the
// middle of the list, so it is measurable from the host's own data and correctable
// exactly. Measured fit: 893 of 894 samples land on their own name afterwards.
//
// No per-version constants and no extra wire capture are involved, which is what
// lets this work for other host versions without another investigation.
func (data *runtimeData) calibrateFromCraftingData(pk *packet.CraftingData) {
	if data == nil || pk == nil {
		return
	}
	data.itemsMu.RLock()
	calibrated := data.calibration != nil
	current := data.items
	data.itemsMu.RUnlock()
	if current == nil || calibrated {
		return
	}

	table := data.itemTable()
	samples := make([]itemcal.Sample, 0, len(pk.ShapedRecipes)+len(pk.ShapelessRecipes))
	collect := func(recipeID string, out []protocol.ItemStack) {
		if len(out) != 1 {
			return
		}
		name := itemcal.NormaliseRecipeName(recipeID)
		if name == "" {
			return
		}
		key := "minecraft:" + name
		if _, ok := table[key]; !ok {
			return
		}
		samples = append(samples, itemcal.Sample{Name: key, HostID: out[0].NetworkID})
	}
	for _, recipe := range pk.ShapedRecipes {
		collect(recipe.RecipeID, recipe.Output)
	}
	for _, recipe := range pk.ShapelessRecipes {
		collect(recipe.RecipeID, recipe.Output)
	}

	calibration, report := itemcal.Fit(samples, table)
	if calibration.IsIdentity() {
		slog.Info("xvrelay: historical item table already matches the host",
			"protocol", ID, "samples", report.Samples, "agreement", report.Ratio())
		data.setCalibration(calibration.Steps())
		return
	}
	// A fit that cannot explain its own samples is a fit that would corrupt the
	// table; keep the vendored one in that case and say so.
	if report.Ratio() < 0.5 {
		slog.Warn("xvrelay: item-table calibration rejected, keeping the vendored table",
			"protocol", ID, "samples", report.Samples, "agreement", report.Ratio())
		return
	}

	if err := data.recalibrate(calibration.Shifted(table)); err != nil {
		slog.Warn("xvrelay: item-table calibration failed to apply", "protocol", ID, "error", err)
		return
	}
	steps := calibration.Steps()
	slog.Info("xvrelay: ★ historical item table calibrated to the host",
		"protocol", ID, "samples", report.Samples, "agreement", report.Ratio(), "steps", steps)
	data.setCalibration(steps)
}

// itemTable rebuilds the name→runtimeID table currently in force.
func (data *runtimeData) itemTable() map[string]int32 {
	data.itemsMu.RLock()
	defer data.itemsMu.RUnlock()
	table := make(map[string]int32, len(data.targetItems))
	for name, item := range data.targetItems {
		table[name] = item.RuntimeID
	}
	return table
}

// setCalibration records the applied steps and notifies the observer once.
//
// A nil slice means "nothing has been decided yet"; an empty non-nil slice means
// "a decision was taken and it needs no offsets" (the table already matches).
// The distinction gates calibrateFromCraftingData, so it must survive the copy.
func (data *runtimeData) setCalibration(steps []itemcal.Step) {
	var stored []itemcal.Step
	if steps != nil {
		stored = append(make([]itemcal.Step, 0, len(steps)), steps...)
	}
	data.itemsMu.Lock()
	data.calibration = stored
	observer := data.onCalibrated
	data.onCalibrated = nil
	data.itemsMu.Unlock()
	if observer != nil && stored != nil {
		observer(stored)
	}
}

// recalibrate rebuilds the item mapper from a name→runtimeID table expressed in
// the host's own numbering.
func (data *runtimeData) recalibrate(shifted map[string]int32) error {
	targetItems := make(map[string]mapping.TargetItem, len(shifted))
	for name, runtimeID := range shifted {
		targetItems[name] = mapping.TargetItem{RuntimeID: runtimeID}
	}
	created, err := mapping.NewItemMapperAllowingTargetOnly(data.nativeItems, targetItems, resolveTargetItemName)
	if err != nil {
		return err
	}
	data.itemsMu.Lock()
	data.items = created
	data.targetItems = targetItems
	data.itemsMu.Unlock()
	return nil
}
