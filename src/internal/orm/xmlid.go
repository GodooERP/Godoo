package orm

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// XMLIDModel is the external-identifier table shared by seeds (ir.model.data
// rows), import/export/sync helpers and module uninstall cleanup.
const XMLIDModel = "ir.model.data"

// XMLID is one external identifier row (Odoo's ir.model.data): the stable
// "module.name" handle for a record owned by a module. Seeds use it for
// ref= / eval ref() resolution, SetXMLID keeps it in sync, and module
// removal deletes the records it owns.
type XMLID struct {
	ID       int
	Module   string
	Name     string
	Model    string
	ResID    int
	NoUpdate bool
}

// Full returns the dotted external identifier ("module.name").
func (x XMLID) Full() string { return x.Module + "." + x.Name }

// SplitXMLID splits an external identifier at its first dot; the name part
// may itself contain dots, as in Odoo.
func SplitXMLID(xmlid string) (module, name string, ok bool) {
	module, name, ok = strings.Cut(xmlid, ".")
	if !ok || module == "" || name == "" {
		return "", "", false
	}
	return module, name, true
}

func completeXMLID(module, name string) string {
	if module == "" {
		return name
	}
	return module + "." + name
}

func (e *Env) xmlidIDsByModuleName(module, name string) []int {
	if e.Reg.Models[XMLIDModel] == nil {
		return nil
	}
	var out []int
	for _, id := range e.Store.Search(XMLIDModel, "module", module) {
		if rec, ok := e.Store.Get(XMLIDModel, id); ok {
			if n, _ := rec["name"].(string); n == name {
				out = append(out, id)
			}
		}
	}
	return out
}

func (e *Env) xmlidFromRecord(id int, rec Attrs) XMLID {
	module, _ := rec["module"].(string)
	name, _ := rec["name"].(string)
	model, _ := rec["model"].(string)
	resID, _ := ToInt(rec["res_id"])
	noupdate, _ := rec["noupdate"].(bool)
	return XMLID{ID: id, Module: module, Name: name, Model: model, ResID: resID, NoUpdate: noupdate}
}

// LookupXMLID resolves "module.name" through ir.model.data without
// checking that the target record still exists.
func (e *Env) LookupXMLID(xmlid string) (XMLID, bool) {
	module, name, ok := SplitXMLID(xmlid)
	if !ok {
		return XMLID{}, false
	}
	return e.lookupXMLID(module, name)
}

func (e *Env) lookupXMLID(module, name string) (XMLID, bool) {
	if e.Reg.Models[XMLIDModel] == nil {
		return XMLID{}, false
	}
	for _, id := range e.xmlidIDsByModuleName(module, name) {
		rec, ok := e.Store.Get(XMLIDModel, id)
		if !ok {
			continue
		}
		return e.xmlidFromRecord(id, rec), true
	}
	return XMLID{}, false
}

// XMLIDLookup resolves "module.name" to (model, res_id). Stale rows
// whose target record no longer exists are ignored.
func (e *Env) XMLIDLookup(xmlid string) (string, int, bool) {
	module, name, ok := SplitXMLID(xmlid)
	if !ok || e.Reg.Models[XMLIDModel] == nil {
		return "", 0, false
	}
	for _, id := range e.xmlidIDsByModuleName(module, name) {
		rec, ok := e.Store.Get(XMLIDModel, id)
		if !ok {
			continue
		}
		model, _ := rec["model"].(string)
		resID, ok := ToInt(rec["res_id"])
		if !ok || e.Reg.Models[model] == nil {
			continue
		}
		if _, exists := e.Store.Get(model, resID); exists {
			return model, resID, true
		}
	}
	return "", 0, false
}

// Ref resolves an external identifier to its target model and record id,
// the equivalent of Odoo's env.ref(xmlid). The target record must exist.
func (e *Env) Ref(xmlid string) (string, int, error) {
	row, ok := e.LookupXMLID(xmlid)
	if !ok {
		return "", 0, fmt.Errorf("external ID %q not found", xmlid)
	}
	if _, exists := e.Store.Get(row.Model, row.ResID); !exists {
		return "", 0, fmt.Errorf("external ID %q points to missing %s#%d", xmlid, row.Model, row.ResID)
	}
	return row.Model, row.ResID, nil
}

// XMLIDFor returns the external identifier of a record (reverse lookup,
// Odoo's ir.model.data._get_xmlid). When several identifiers point at the
// same record the lexicographically smallest wins, for determinism.
func (e *Env) XMLIDFor(model string, id int) (XMLID, bool) {
	if e.Reg.Models[XMLIDModel] == nil {
		return XMLID{}, false
	}
	var best XMLID
	found := false
	for _, rowID := range sortedRecordIDs(e.Store.All(XMLIDModel)) {
		rec, ok := e.Store.Get(XMLIDModel, rowID)
		if !ok {
			continue
		}
		row := e.xmlidFromRecord(rowID, rec)
		if row.Model != model || row.ResID != id {
			continue
		}
		if !found || row.Full() < best.Full() {
			best, found = row, true
		}
	}
	return best, found
}

// SetXMLID binds "module.name" to (model, resID), creating the
// ir.model.data row or re-pointing an existing one (idempotent). The target
// record must exist. noupdate marks seed data whose fields survive reloads.
func (e *Env) SetXMLID(module, name, model string, resID int, noupdate bool) error {
	if module == "" || name == "" || model == "" {
		return fmt.Errorf("set xmlid: module, name and model are required")
	}
	if e.Reg.Models[XMLIDModel] == nil {
		return fmt.Errorf("set xmlid %s.%s: model %q is not loaded", module, name, XMLIDModel)
	}
	if _, ok := e.Store.Get(model, resID); !ok {
		return fmt.Errorf("set xmlid %s.%s: target %s#%d does not exist", module, name, model, resID)
	}
	if row, ok := e.lookupXMLID(module, name); ok {
		if row.Model == model && row.ResID == resID && row.NoUpdate == noupdate {
			return nil
		}
		return e.Write(XMLIDModel, []int{row.ID}, Attrs{
			"model": model, "res_id": resID, "noupdate": noupdate,
			"complete_name": completeXMLID(module, name),
		})
	}
	_, err := e.Create(XMLIDModel, Attrs{
		"module": module, "name": name, "model": model,
		"res_id": resID, "noupdate": noupdate,
		"complete_name": completeXMLID(module, name),
	})
	return err
}

// RegisterXMLID upserts the (module, name) -> (model, res_id) mapping.
func (e *Env) RegisterXMLID(module, name, model string, resID int) error {
	if e.Reg.Models[XMLIDModel] == nil {
		return fmt.Errorf("model %q is not registered", XMLIDModel)
	}
	vals := Attrs{
		"module":        module,
		"name":          name,
		"model":         model,
		"res_id":        resID,
		"complete_name": completeXMLID(module, name),
	}
	if ids := e.xmlidIDsByModuleName(module, name); len(ids) > 0 {
		return e.Write(XMLIDModel, []int{ids[0]}, vals)
	}
	_, err := e.Create(XMLIDModel, vals)
	return err
}

// EnsureXMLID returns the record's existing xmlid, creating a
// __export__ one when missing (Python __ensure_xml_id__). A registered
// non-__export__ xmlid wins over a synthetic one. ok=false when the
// ir.model.data model is not in the registry.
func (e *Env) EnsureXMLID(model string, resID int) (string, bool) {
	if e.Reg.Models[XMLIDModel] == nil {
		return "", false
	}
	type candidate struct{ module, name string }
	var cands []candidate
	for _, id := range e.Store.Search(XMLIDModel, "model", model) {
		rec, ok := e.Store.Get(XMLIDModel, id)
		if !ok {
			continue
		}
		if rid, ok := ToInt(rec["res_id"]); ok && rid == resID {
			mod, _ := rec["module"].(string)
			nm, _ := rec["name"].(string)
			cands = append(cands, candidate{mod, nm})
		}
	}
	if len(cands) > 0 {
		sort.Slice(cands, func(i, j int) bool {
			ei, ej := cands[i].module == "__export__", cands[j].module == "__export__"
			if ei != ej {
				return !ei
			}
			if cands[i].module != cands[j].module {
				return cands[i].module < cands[j].module
			}
			return cands[i].name < cands[j].name
		})
		return completeXMLID(cands[0].module, cands[0].name), true
	}

	table := strings.ReplaceAll(model, ".", "_")
	for attempt := 0; attempt < 4; attempt++ {
		var rnd [4]byte
		if _, err := rand.Read(rnd[:]); err != nil {
			return "", false
		}
		name := fmt.Sprintf("%s_%d_%s", table, resID, hex.EncodeToString(rnd[:]))
		if len(e.xmlidIDsByModuleName("__export__", name)) > 0 {
			continue
		}
		if err := e.RegisterXMLID("__export__", name, model, resID); err != nil {
			return "", false
		}
		return completeXMLID("__export__", name), true
	}
	return "", false
}

// cleanupModuleXMLIDs removes the external identifiers owned by module and
// the records they point at, unless another external identifier (from a
// different module) still references the same record. It is the data half
// of disabling a module at boot. env must be composed with every model that
// may be a removal target (ResolveEnablement builds a cleanup registry that
// includes the modules being removed), so records are unlinked through the
// ORM: delegate records and pending recomputes are handled like any other
// unlink instead of deleting raw store rows.
func cleanupModuleXMLIDs(env *Env, module string) (int, error) {
	if env.Reg.Models[XMLIDModel] == nil {
		return 0, nil
	}
	type target struct {
		model string
		id    int
	}
	all := env.Store.All(XMLIDModel)
	rowIDs := sortedRecordIDs(all)
	var ownedRows []int
	var targets []target
	seenTarget := map[target]bool{}
	shared := map[target]bool{}
	for _, rowID := range rowIDs {
		rec, ok := env.Store.Get(XMLIDModel, rowID)
		if !ok {
			continue
		}
		row := env.xmlidFromRecord(rowID, rec)
		if row.Model == "" || row.ResID == 0 {
			continue
		}
		t := target{row.Model, row.ResID}
		if row.Module == module {
			ownedRows = append(ownedRows, rowID)
			if !seenTarget[t] {
				seenTarget[t] = true
				targets = append(targets, t)
			}
		} else {
			shared[t] = true
		}
	}
	byModel := map[string][]int{}
	var models []string
	removed := 0
	for _, t := range targets {
		if shared[t] {
			continue
		}
		if _, ok := env.Store.Get(t.model, t.id); !ok {
			continue
		}
		if _, seen := byModel[t.model]; !seen {
			models = append(models, t.model)
		}
		byModel[t.model] = append(byModel[t.model], t.id)
		removed++
	}
	for _, model := range models {
		ids := byModel[model]
		sort.Ints(ids)
		if env.Reg.Models[model] == nil {
			// Target model is not part of this or any compiled module (a
			// stale xmlid); fall back to a raw store delete.
			for _, id := range ids {
				if err := env.Store.Delete(model, id); err != nil {
					return removed, fmt.Errorf("remove %s#%d owned by module %s: %w", model, id, module, err)
				}
			}
			continue
		}
		if err := env.Unlink(model, ids); err != nil {
			return removed, fmt.Errorf("remove %s owned by module %s: %w", model, module, err)
		}
	}
	if len(ownedRows) > 0 {
		sort.Ints(ownedRows)
		if err := env.Unlink(XMLIDModel, ownedRows); err != nil {
			return removed, fmt.Errorf("remove xmlid rows of module %s: %w", module, err)
		}
	}
	return removed, nil
}
