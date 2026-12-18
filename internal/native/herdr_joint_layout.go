package native

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/SchweppesSoda/Ratel/internal/herdr"
)

// History uses old workspace and tab offsets. Pane numbers are stable keys,
// including zero, even when a preceding tab or workspace disappears.
type hbTabMap struct {
	index int
	panes map[uint64]bool
}
type hbWorkspaceMap struct {
	index int
	tabs  []hbTabMap
}
type hbLayout struct {
	before herdrShape
	after  string
	kept   []hbWorkspaceMap
}

// Only called on values validated by herdr.Fingerprint.
func hbNumber(v any) uint64 {
	n, _ := strconv.ParseUint(fmt.Sprint(v), 10, 64)
	return n
}

func hbSelection(old any, kept []int, nullable bool) any {
	if nullable && (old == nil || len(kept) == 0) {
		return nil
	}
	i := 0
	for i+1 < len(kept) && uint64(kept[i+1]) <= hbNumber(old) {
		i++
	}
	return i
}

func hbLeaves(layout doc, visit func(uint64)) {
	if id, ok := layout["Pane"]; ok {
		visit(hbNumber(id))
		return
	}
	split := hbObj(layout["Split"])
	hbLeaves(hbObj(split["first"]), visit)
	hbLeaves(hbObj(split["second"]), visit)
}

func hbPruneLayout(layout doc, keep map[uint64]bool) doc {
	if p, ok := layout["Pane"]; ok {
		if keep[hbNumber(p)] {
			return layout
		}
		return nil
	}
	split := hbObj(layout["Split"])
	left := hbPruneLayout(hbObj(split["first"]), keep)
	right := hbPruneLayout(hbObj(split["second"]), keep)
	if left == nil {
		return right
	}
	if right == nil {
		return left
	}
	split["first"], split["second"] = left, right
	return layout
}

func hbNumbers(w doc) (map[uint64]uint64, []uint64, uint64, uint64, error) {
	panes := map[uint64]uint64{}
	nextPane := max(uint64(1), hbNumber(w["next_public_pane_number"]))
	nextTab := max(uint64(1), hbNumber(w["next_public_tab_number"]))
	overflow := false
	advance := func(n uint64) uint64 {
		if n == math.MaxUint64 {
			overflow = true
		}
		return n + 1
	}
	for k, v := range hbObj(w["public_pane_numbers"]) {
		id, _ := paneID(k)
		panes[id] = hbNumber(v)
		nextPane = max(nextPane, advance(panes[id]))
	}
	saved := hbArray(w["public_tab_numbers"])
	for _, v := range saved {
		nextTab = max(nextTab, advance(hbNumber(v)))
	}
	tabs := make([]uint64, len(hbArray(w["tabs"])))
	for i, raw := range hbArray(w["tabs"]) {
		tabs[i] = uint64(i) + 1
		if i < len(saved) {
			tabs[i] = hbNumber(saved[i])
		}
		nextTab = max(nextTab, advance(tabs[i]))
		hbLeaves(hbObj(hbObj(raw)["layout"]), func(id uint64) {
			if _, ok := panes[id]; !ok {
				panes[id] = nextPane
				nextPane = advance(nextPane)
			}
		})
	}
	if overflow {
		return nil, nil, 0, 0, hbErr("public_number_overflow")
	}
	return panes, tabs, nextPane, nextTab, nil
}

// Prune the original object rather than the typed fingerprint projection,
// which intentionally omits unknown application fields and terminal data.
func hbPruneSnapshot(v doc, selected map[string]bool, fingerprint string) (hbLayout, []byte, error) {
	before, e := shape(v)
	if e != nil {
		return hbLayout{}, nil, e
	}
	out := hbLayout{before: before, after: fingerprint}
	if len(selected) == 0 {
		return out, nil, nil
	}
	workspaces := []any{}
	kept := []int{}
	removed := 0
	for wi, x := range hbArray(v["workspaces"]) {
		w := hbObj(x)
		view := hbWorkspaceMap{index: wi}
		var tabOffsets []int
		tabs := []any{}
		changed := false
		var paneNums map[uint64]uint64
		var tabNums []uint64
		var nextPane, nextTab uint64
		for ti, y := range hbArray(w["tabs"]) {
			t := hbObj(y)
			panes := hbObj(t["panes"])
			ids := map[uint64]bool{}
			pruned := false
			for key := range panes {
				id, _ := paneID(key)
				if selected[fmt.Sprintf("workspaces/%d/tabs/%d/panes/%s", wi, ti, key)] {
					if !changed {
						paneNums, tabNums, nextPane, nextTab, e = hbNumbers(w)
						if e != nil {
							return out, nil, e
						}
					}
					delete(panes, key)
					removed++
					changed, pruned = true, true
				} else {
					ids[id] = true
				}
			}
			if pruned {
				if len(panes) == 0 {
					continue
				}
				layout := hbPruneLayout(hbObj(t["layout"]), ids)
				if layout == nil {
					return out, nil, hbErr("off_layout_survivor_unverified")
				}
				t["layout"] = layout
				var visible []uint64
				hbLeaves(layout, func(id uint64) { visible = append(visible, id) })
				for _, k := range []string{"focused", "root_pane"} {
					if t[k] == nil || !slices.Contains(visible, hbNumber(t[k])) {
						t[k] = visible[0]
					}
				}
			}
			tabs = append(tabs, t)
			tabOffsets = append(tabOffsets, ti)
			view.tabs = append(view.tabs, hbTabMap{ti, ids})
		}
		if changed {
			if len(tabs) == 0 {
				continue
			}
			numbers := map[string]uint64{}
			active := []uint64{}
			for _, t := range view.tabs {
				active = append(active, tabNums[t.index])
				for id := range t.panes {
					if n, ok := paneNums[id]; ok {
						numbers[strconv.FormatUint(id, 10)] = n
					}
				}
			}
			w["public_pane_numbers"], w["public_tab_numbers"] = numbers, active
			w["next_public_pane_number"], w["next_public_tab_number"] = nextPane, nextTab
			w["tabs"], w["active_tab"] = tabs, hbSelection(w["active_tab"], tabOffsets, false)
		}
		kept = append(kept, wi)
		workspaces = append(workspaces, w)
		out.kept = append(out.kept, view)
	}
	if removed != len(selected) {
		return out, nil, hbErr("pane_coordinates_changed")
	}
	v["workspaces"] = workspaces
	v["active"], v["selected"] = hbSelection(v["active"], kept, true), hbSelection(v["selected"], kept, false)
	raw, e := json.Marshal(v)
	if e != nil {
		return out, nil, e
	}
	raw = append(raw, '\n')
	out.after, e = herdr.Fingerprint(raw)
	return out, raw, e
}

func hbPruneHistory(v doc, layout hbLayout) ([]byte, error) {
	if !historyMatches(v, layout.before) {
		return nil, hbErr("history_provenance_unverified")
	}
	if v["layout_fingerprint"] == layout.after {
		return nil, nil
	}
	workspaces := []any{}
	for _, keep := range layout.kept {
		w := hbObj(hbArray(v["workspaces"])[keep.index])
		tabs := []any{}
		for _, t := range keep.tabs {
			tab := hbObj(hbArray(w["tabs"])[t.index])
			panes := hbObj(tab["panes"])
			for key := range panes {
				id, _ := paneID(key)
				if !t.panes[id] {
					delete(panes, key)
				}
			}
			tabs = append(tabs, tab)
		}
		w["tabs"] = tabs
		workspaces = append(workspaces, w)
	}
	v["workspaces"], v["layout_fingerprint"] = workspaces, layout.after
	raw, e := json.Marshal(v)
	if e != nil || len(raw) >= 16<<20 {
		return nil, hbErr("history_encoding_unverified")
	}
	return append(raw, '\n'), nil
}
